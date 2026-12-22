import {
	focusManager,
	QueryClient,
	QueryClientProvider,
} from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { StrictMode } from "react";
import { Link, MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
	user: null,
	toast: { success: vi.fn(), error: vi.fn() },
	confirm: vi.fn(),
	copy: vi.fn(),
	userChanged: vi.fn(),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: mocks.user,
		hasPermission: (p) => p === "can_use_support",
		tenant: { host: "acme.cloud.example.invalid" },
		userChanged: mocks.userChanged,
	}),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({
		settings: {
			admin_mode: true,
			client_portal_url: "https://portal.example.invalid",
		},
	}),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false, reduceMotion: true }),
}));
vi.mock("../../contexts/ToastContext", () => ({ useToast: () => mocks.toast }));
vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => mocks.confirm,
}));
vi.mock("../../utils/clipboard", () => ({ copyText: mocks.copy }));
vi.mock("../../utils/api", async (orig) => ({
	...(await orig()),
	licenseAPI: {
		getEntitlements: vi.fn(() =>
			Promise.resolve({
				data: { state: "active", cloud: true, plan: "cloud_free" },
			}),
		),
		getStatus: vi.fn(() => Promise.resolve({ data: {} })),
		getSupport: vi.fn(() => Promise.resolve({ data: {} })),
	},
	communityAPI: { getLinks: vi.fn(() => Promise.reject(new Error("offline"))) },
	accountLinkAPI: { getStatus: vi.fn(), cloudStart: vi.fn() },
	fetchProfile: vi.fn(),
	supportTicketsAPI: {
		getCover: vi.fn(),
		list: vi.fn(),
		get: vi.fn(),
		create: vi.fn(),
	},
	supportEnrolmentAPI: { start: vi.fn(), resend: vi.fn(), confirm: vi.fn() },
}));

import SettingsSupport from "../../pages/settings/SettingsSupport";
import {
	accountLinkAPI,
	fetchProfile,
	supportEnrolmentAPI,
	supportTicketsAPI,
} from "../../utils/api";
import {
	clearTicketDrafts,
	readDraft,
	stopSends,
	writeDraft,
} from "../../utils/ticketDrafts";
import coverAnswer from "../fixtures/account-link/tickets.response.json";
import createAnswer from "../fixtures/account-link/tickets-create.response.json";
import linkedAnswer from "../fixtures/first-ticket/confirm-linked.json";
import waitingAnswer from "../fixtures/first-ticket/confirm-waiting.json";
import declined from "../fixtures/first-ticket/error-declined.json";
import emailUnusable from "../fixtures/first-ticket/error-email-unusable.json";
import expired from "../fixtures/first-ticket/error-expired.json";
import joinsClosed from "../fixtures/first-ticket/error-joins-closed.json";
import rateLimited from "../fixtures/first-ticket/error-rate-limited.json";
import used from "../fixtures/first-ticket/error-used.json";
import userChanged from "../fixtures/first-ticket/error-user-changed.json";
import wrongCode from "../fixtures/first-ticket/error-wrong-code.json";
import startAnswer from "../fixtures/first-ticket/start.json";
import awaitingOwner from "../fixtures/first-ticket/status-awaiting-owner.json";
import enrolling from "../fixtures/first-ticket/status-enrolling.json";
import linked from "../fixtures/first-ticket/status-linked.json";
import newBrowser from "../fixtures/first-ticket/status-new-browser.json";
import none from "../fixtures/first-ticket/status-none.json";

const LATER = new Date(Date.now() + 15 * 60 * 1000).toISOString();
const open = (status) => ({
	...status,
	me: {
		...status.me,
		enrolment: status.me.enrolment && {
			...status.me.enrolment,
			expires_at: LATER,
		},
	},
});
const SEND = "Email me a code";
const AGAIN = "Send me a new code";
const refusal = (status, data) =>
	Object.assign(new Error(String(status)), {
		response: { status, data, headers: {} },
	});
const statusIs = (status) =>
	accountLinkAPI.getStatus.mockResolvedValue({ data: status });
const cover = (over) =>
	supportTicketsAPI.getCover.mockResolvedValue({
		data: {
			unknown: false,
			...coverAnswer.support,
			joins_open: true,
			stale: false,
			...over,
		},
		headers: {},
	});

const NOT_SENT = "Your ticket has not been sent yet. Press Send ticket.";
const Place = () => <output data-testid="place">{useLocation().search}</output>;
const Support = () => {
	const { pathname } = useLocation();
	return (
		<>
			{pathname === "/settings/support" && mocks.user && <SettingsSupport />}
			<Link to="/elsewhere">Elsewhere</Link>
			<Link to="/settings/support?new=1">Back</Link>
			<Link to="/settings/support">Leave the form</Link>
		</>
	);
};
let client;
const renderPage = (search = "") => {
	client = new QueryClient();
	const page = () => (
		<StrictMode>
			<QueryClientProvider client={client}>
				<MemoryRouter initialEntries={[`/settings/support${search}`]}>
					<Support />
					<Place />
				</MemoryRouter>
			</QueryClientProvider>
		</StrictMode>
	);
	const view = render(page());
	return () => view.rerender(page());
};
const button = (name) => screen.findByRole("button", { name });
const press = async (name) => fireEvent.click(await button(name));
const heading = (name) => screen.findByRole("heading", { name });
const field = () => screen.findByLabelText("Code from the email");
const typeCode = async (code) =>
	fireEvent.change(await field(), { target: { value: code } });
const file = new File(["log"], "a.log");
const write = async () => {
	fireEvent.change(await screen.findByLabelText("Subject"), {
		target: { value: "Agent stops" },
	});
	fireEvent.change(screen.getByLabelText("Description"), {
		target: { value: "At night" },
	});
	fireEvent.change(screen.getByTestId("ticket-files"), {
		target: { files: [file] },
	});
};

beforeEach(() => {
	vi.clearAllMocks();
	clearTicketDrafts();
	mocks.user = { id: "u1", email: "sam@example.com" };
	fetchProfile.mockResolvedValue({ id: "u1" });
	localStorage.getItem.mockReturnValue(JSON.stringify({ id: "u1" }));
	statusIs(none);
	cover();
	supportTicketsAPI.list.mockResolvedValue({
		data: { tickets: [], page: 1, per_page: 20, total: 0 },
		headers: {},
	});
	supportTicketsAPI.get.mockReturnValue(new Promise(() => {}));
	supportTicketsAPI.create.mockResolvedValue({ data: createAnswer });
	supportEnrolmentAPI.start.mockImplementation(async () => {
		statusIs(open(enrolling));
		return { data: { ...startAnswer, expires_at: LATER } };
	});
	supportEnrolmentAPI.resend.mockImplementation(supportEnrolmentAPI.start);
	supportEnrolmentAPI.confirm.mockImplementation(async () => {
		statusIs(linked);
		return { data: linkedAnswer };
	});
});
afterEach(() => {
	clearTicketDrafts();
	localStorage.getItem.mockReset();
	focusManager.setFocused(undefined);
});

describe("when codes are not offered", () => {
	const without = (me) => {
		const { can_enrol, ...rest } = none.me;
		return { ...none, me: { ...rest, ...me } };
	};

	it.each([
		["the switch is off", () => statusIs(without())],
		["it says no", () => statusIs(without({ can_enrol: false }))],
		["the company closed joining", () => cover({ joins_open: false })],
	])("the page is as before when %s", async (_name, prepare) => {
		prepare();
		renderPage();
		expect(await button("Connect")).toBeInTheDocument();
		expect(await heading("Raise tickets here")).toBeInTheDocument();
		await screen.findByText(/2 of 6 tickets used/);
		expect(
			screen.getByText("Tickets are raised in the PatchMon portal."),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: SEND })).toBeNull();
		expect(screen.queryByRole("link", { name: "New ticket" })).toBeNull();
	});
});

describe("the offer", () => {
	it.each([
		["nobody is linked", none, "Raise tickets here"],
		["the browser is new", newBrowser, "Show that it's you"],
	])("is one card with both ways when %s", async (_name, status, title) => {
		statusIs(status);
		renderPage();
		expect(await heading(title)).toBeInTheDocument();
		expect(
			screen.getByText(/We email a code to sam@example\.com\./),
		).toBeInTheDocument();
		expect(await button(SEND)).toHaveClass("btn-primary");
		expect(await button("Continue to the portal")).toHaveClass("btn-outline");
		expect(screen.queryByRole("button", { name: "Connect" })).toBeNull();
		expect(supportEnrolmentAPI.start).not.toHaveBeenCalled();
	});

	it("names no address that PatchMon made up", async () => {
		mocks.user = { id: "u1", email: "sam@discord.local" };
		renderPage();
		expect(
			await screen.findByText(
				/a code to the email address of your PatchMon account/,
			),
		).toBeInTheDocument();
		supportEnrolmentAPI.start.mockRejectedValue(refusal(422, emailUnusable));
		await press(SEND);
		expect(
			await screen.findByRole("link", { name: "Open your profile" }),
		).toHaveAttribute("href", "/settings/profile");
	});

	it("sends one code, however often it is pressed", async () => {
		renderPage();
		const send = await button(SEND);
		fireEvent.click(send);
		fireEvent.click(send);
		expect(await heading("Enter your code")).toBeInTheDocument();
		expect(supportEnrolmentAPI.start).toHaveBeenCalledTimes(1);
		expect(supportEnrolmentAPI.start).toHaveBeenCalledWith("u1");
		expect(
			screen.getByText(/We sent a 6-digit code to s\*\*\*@example\.com/),
		).toBeInTheDocument();
		expect(await field()).toHaveFocus();
		expect(await field()).toHaveAttribute("autocomplete", "one-time-code");
	});
});

describe("the code", () => {
	it("goes on after a reload, without sending another", async () => {
		statusIs(open(enrolling));
		renderPage();
		expect(await heading("Enter your code")).toBeInTheDocument();
		expect(supportEnrolmentAPI.start).not.toHaveBeenCalled();
		await press(AGAIN);
		await waitFor(() =>
			expect(supportEnrolmentAPI.resend).toHaveBeenCalledTimes(1),
		);
	});

	it("is checked for length before it is sent", async () => {
		statusIs(open(enrolling));
		renderPage();
		await typeCode("123");
		await press("Confirm");
		expect(screen.getByRole("alert")).toHaveTextContent("Enter the 6 digits");
		expect(supportEnrolmentAPI.confirm).not.toHaveBeenCalled();
	});

	it("opens the tickets, and is kept nowhere", async () => {
		statusIs(open(enrolling));
		renderPage();
		await typeCode("123 456");
		await press("Confirm");
		expect(await heading("Your tickets")).toBeInTheDocument();
		expect(supportEnrolmentAPI.confirm).toHaveBeenCalledWith("123456", "u1");
		const caches = JSON.stringify([
			client
				.getQueryCache()
				.getAll()
				.map((q) => q.state),
			client
				.getMutationCache()
				.getAll()
				.map((m) => m.state),
			sessionStorage,
			localStorage.setItem.mock.calls,
		]);
		expect(caches + document.body.innerHTML).not.toContain("123456");
		expect(supportTicketsAPI.create).not.toHaveBeenCalled();
	});

	it("is emptied when it was wrong", async () => {
		statusIs(open(enrolling));
		supportEnrolmentAPI.confirm.mockRejectedValue(refusal(410, wrongCode));
		renderPage();
		await typeCode("111111");
		await press("Confirm");
		expect(await screen.findByRole("alert")).toHaveTextContent("not right");
		await waitFor(async () => expect(await field()).toHaveValue(""));
		expect(await field()).toHaveFocus();
	});

	it("makes way for a new one when it is over", async () => {
		statusIs(open(enrolling));
		supportEnrolmentAPI.confirm.mockRejectedValue(refusal(410, expired));
		renderPage();
		await typeCode("111111");
		await press("Confirm");
		expect(await screen.findByText(/This code has expired/)).toBeVisible();
		expect(screen.queryByLabelText("Code from the email")).toBeNull();
		await press(AGAIN);
		expect(await field()).toHaveValue("");
	});

	const after = (error, status) =>
		supportEnrolmentAPI.confirm.mockImplementation(() => {
			statusIs(status);
			return Promise.reject(error);
		});

	it("starts afresh when a used code leaves nothing open", async () => {
		statusIs(open(enrolling));
		after(refusal(410, used), none);
		renderPage();
		await typeCode("123456");
		await press("Confirm");
		expect(await heading("Raise tickets here")).toBeInTheDocument();
		expect(screen.getByRole("alert")).toHaveTextContent(
			"This code can no longer be used. Ask for a new one below.",
		);
		expect(screen.queryByLabelText("Code from the email")).toBeNull();
		await press(SEND);
		expect(await field()).toHaveValue("");
		expect(supportEnrolmentAPI.start).toHaveBeenCalledTimes(1);
		expect(supportEnrolmentAPI.resend).not.toHaveBeenCalled();
	});

	it.each([
		["a used code", refusal(410, used)],
		["a lost answer", new Error("Network Error")],
	])("shows the wait, and nothing against it, after %s", async (_n, error) => {
		statusIs(open(enrolling));
		after(error, awaitingOwner);
		renderPage();
		await typeCode("123456");
		await press("Confirm");
		expect(
			await heading("Waiting for your company's main contact"),
		).toHaveFocus();
		expect(screen.queryByRole("alert")).toBeNull();
		expect(screen.queryByLabelText("Code from the email")).toBeNull();
		expect(await button(AGAIN)).toBeEnabled();
	});

	it("stays in the field through a short wait", async () => {
		statusIs(open(enrolling));
		supportEnrolmentAPI.confirm.mockRejectedValue(
			refusal(429, {
				...rateLimited,
				retry_after: 120,
				code_expires_at: LATER,
			}),
		);
		renderPage();
		await typeCode("123456");
		await press("Confirm");
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"Try again in 2 minutes. Your code still works.",
		);
		expect(await field()).toHaveValue("123456");
		expect(await button("Confirm")).toBeDisabled();
	});

	it.each([
		["a wait that ends before the code", 120, /in 2 minutes/],
		["a wait that outlasts the code", 7200, /after /],
	])(
		"still works after a new one is refused, with %s",
		async (_n, retry_after, when) => {
			statusIs(open(enrolling));
			supportEnrolmentAPI.resend.mockRejectedValue(
				refusal(429, { ...rateLimited, retry_after, code_expires_at: LATER }),
			);
			renderPage();
			await typeCode("123456");
			await press(AGAIN);
			const alert = await screen.findByRole("alert");
			expect(alert).toHaveTextContent(
				/^No new code can be sent at the moment\./,
			);
			expect(alert).toHaveTextContent(when);
			expect(alert).toHaveTextContent("The code you have still works");
			expect(alert).not.toHaveTextContent("join");
			expect(await button(AGAIN)).toBeDisabled();
			expect(await field()).toHaveValue("123456");
			await press("Confirm");
			expect(await heading("Your tickets")).toBeInTheDocument();
		},
	);

	it("offers no other code after a refusal by the main contact", async () => {
		statusIs(open(enrolling));
		supportEnrolmentAPI.confirm.mockImplementation(() => {
			statusIs(none);
			return Promise.reject(refusal(403, declined));
		});
		renderPage();
		await typeCode("123456");
		await press("Confirm");
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"Your main contact declined this request.",
		);
		await act(() => new Promise((r) => setTimeout(r, 50)));
		expect(screen.queryByRole("button", { name: /code/i })).toBeNull();
	});

	it("sees that another tab has finished", async () => {
		statusIs(open(enrolling));
		renderPage();
		await field();
		statusIs(linked);
		act(() => {
			focusManager.setFocused(false);
			focusManager.setFocused(true);
		});
		expect(await heading("Your tickets")).toBeInTheDocument();
	});
});

describe("waiting for the main contact", () => {
	it("says who was asked and what to do, and asks nothing by itself", async () => {
		statusIs(open(enrolling));
		supportEnrolmentAPI.confirm.mockImplementation(async () => {
			statusIs(awaitingOwner);
			return { data: waitingAnswer };
		});
		renderPage();
		await typeCode("123456");
		await press("Confirm");
		const title = await heading("Waiting for your company's main contact");
		expect(title).toHaveFocus();
		expect(screen.getByText(/has been asked by email/)).toBeInTheDocument();
		expect(
			screen.getByText(/ask for a new code: that one lets you in/),
		).toBeInTheDocument();
		expect(screen.queryByRole("link", { name: "New ticket" })).toBeNull();
		await act(() => new Promise((r) => setTimeout(r, 50)));
		const reads = accountLinkAPI.getStatus.mock.calls.length;
		await act(() => new Promise((r) => setTimeout(r, 200)));
		expect(accountLinkAPI.getStatus).toHaveBeenCalledTimes(reads);
		await press(AGAIN);
		expect(await heading("Enter your code")).toBeInTheDocument();
	});
});

describe("a ticket that is being written", () => {
	const toCode = async () => {
		await write();
		await press("Continue");
		await press(SEND);
		await typeCode("123456");
	};

	it("is checked first, then sent once with its files when the code is right", async () => {
		renderPage();
		fireEvent.click(await screen.findByRole("link", { name: "New ticket" }));
		await press("Continue");
		expect(await screen.findByText("Enter a subject.")).toBeInTheDocument();
		await toCode();
		expect(supportTicketsAPI.create).not.toHaveBeenCalled();
		await press("Confirm and send ticket");
		await waitFor(() =>
			expect(mocks.toast.success).toHaveBeenCalledWith(
				"Ticket T-2652-0007 sent",
			),
		);
		expect(supportTicketsAPI.create).toHaveBeenCalledTimes(1);
		const [form, options] = supportTicketsAPI.create.mock.calls[0];
		expect(form.get("subject")).toBe("Agent stops");
		expect(form.get("description")).toBe("At night");
		expect(form.getAll("files[]")[0].name).toBe("a.log");
		expect(options.expectedUser).toBe("u1");
		await waitFor(() =>
			expect(screen.getByTestId("place")).toHaveTextContent(
				"?ticket=T-2652-0007",
			),
		);
	});

	it("can be changed before the code is sent", async () => {
		renderPage("?new=1");
		await toCode();
		await press("Change the ticket");
		expect(await screen.findByLabelText("Subject")).toHaveValue("Agent stops");
		expect(screen.getByText("a.log")).toBeInTheDocument();
	});

	it("is kept, and can be copied, while the main contact decides", async () => {
		supportEnrolmentAPI.confirm.mockImplementation(async () => {
			statusIs(awaitingOwner);
			return { data: waitingAnswer };
		});
		mocks.copy.mockResolvedValue(true);
		renderPage("?new=1");
		await toCode();
		await press("Confirm and send ticket");
		const box = await screen.findByRole("region", { name: "Your ticket" });
		expect(box).toHaveTextContent(
			"PatchMon keeps the text in this browser tab only. Copy it before you close the tab.",
		);
		fireEvent.click(within(box).getByRole("button", { name: "Copy text" }));
		await waitFor(() =>
			expect(mocks.copy).toHaveBeenCalledWith("Agent stops\n\nAt night"),
		);
		expect(supportTicketsAPI.create).not.toHaveBeenCalled();
	});

	it("waits in the form, unsent, when another tab finished the step", async () => {
		renderPage("?new=1");
		await write();
		statusIs(linked);
		act(() => {
			focusManager.setFocused(false);
			focusManager.setFocused(true);
		});
		expect(await button("Send ticket")).toBeInTheDocument();
		expect(screen.getByText(NOT_SENT)).toBeInTheDocument();
		expect(screen.getByLabelText("Subject")).toHaveValue("Agent stops");
		expect(supportTicketsAPI.create).not.toHaveBeenCalled();
	});

	describe("when the page is left during a slow confirm", () => {
		let answer;
		const start = async () => {
			supportEnrolmentAPI.confirm.mockImplementation(
				() =>
					new Promise((resolve) => {
						answer = () => {
							statusIs(linked);
							resolve({ data: linkedAnswer });
						};
					}),
			);
			mocks.confirm.mockResolvedValue(true);
			const rerender = renderPage("?new=1");
			await toCode();
			await press("Confirm and send ticket");
			await waitFor(() => expect(answer).toBeTruthy());
			return rerender;
		};
		const pause = () => act(() => new Promise((r) => setTimeout(r, 80)));
		beforeEach(() => {
			answer = null;
		});

		it.each(["before", "after"])(
			"sends nothing by itself when the answer comes %s the return",
			async (when) => {
				await start();
				fireEvent.click(screen.getByRole("link", { name: "Elsewhere" }));
				await waitFor(() =>
					expect(screen.queryByText("Support tickets")).toBeNull(),
				);
				if (when === "before") await act(async () => answer());
				fireEvent.click(screen.getByRole("link", { name: "Back" }));
				if (when === "after") {
					await field();
					await act(async () => answer());
					await act(() =>
						client.refetchQueries({ queryKey: ["license", "account-link"] }),
					);
				}
				expect(await screen.findByText(NOT_SENT)).toBeInTheDocument();
				await pause();
				expect(supportTicketsAPI.create).not.toHaveBeenCalled();
				expect(screen.getByLabelText("Subject")).toHaveValue("Agent stops");
			},
		);

		it("sends nothing when the list was opened meanwhile", async () => {
			await start();
			fireEvent.click(screen.getByRole("link", { name: "Leave the form" }));
			await act(async () => answer());
			expect(await heading("Your tickets")).toBeInTheDocument();
			await pause();
			expect(supportTicketsAPI.create).not.toHaveBeenCalled();
			fireEvent.click(await screen.findByRole("link", { name: "New ticket" }));
			expect(await screen.findByText(NOT_SENT)).toBeInTheDocument();
			await pause();
			expect(supportTicketsAPI.create).not.toHaveBeenCalled();
		});

		it("sends nothing after sign-out, not even for the same user", async () => {
			const rerender = await start();
			mocks.user = null;
			act(() => clearTicketDrafts());
			rerender();
			await act(async () => answer());
			mocks.user = { id: "u1", email: "sam@example.com" };
			rerender();
			await screen.findByLabelText("Subject");
			await pause();
			expect(supportTicketsAPI.create).not.toHaveBeenCalled();
			expect(document.body.innerHTML).not.toContain("Agent stops");
		});

		it("sends nothing when another user signs in", async () => {
			const rerender = await start();
			mocks.user = { id: "u2", email: "ben@example.com" };
			act(() => clearTicketDrafts());
			rerender();
			await act(async () => answer());
			await pause();
			expect(supportTicketsAPI.create).not.toHaveBeenCalled();
			expect(document.body.innerHTML).not.toContain("Agent stops");
		});
	});

	it("can be confirmed again after the session was renewed, with the same code", async () => {
		supportEnrolmentAPI.confirm.mockRejectedValueOnce(refusal(401, {}));
		renderPage("?new=1");
		await toCode();
		await press("Confirm and send ticket");
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"PatchMon could not confirm your session. Try again.",
		);
		expect(await field()).toHaveValue("123456");
		expect(supportTicketsAPI.create).not.toHaveBeenCalled();
		await press("Confirm and send ticket");
		await waitFor(() =>
			expect(supportTicketsAPI.create).toHaveBeenCalledTimes(1),
		);
	});

	it.each([
		["asking for a code", "start"],
		["confirming one", "confirm"],
	])("gives way when %s finds somebody else signed in", async (_n, step) => {
		supportEnrolmentAPI[step].mockRejectedValue(refusal(409, userChanged));
		mocks.userChanged.mockImplementation(() => clearTicketDrafts());
		renderPage("?new=1");
		if (step === "confirm") {
			await toCode();
			await press("Confirm and send ticket");
		} else {
			await write();
			await press("Continue");
			await press(SEND);
		}
		await waitFor(() => expect(mocks.userChanged).toHaveBeenCalledTimes(1));
		await act(() => new Promise((r) => setTimeout(r, 50)));
		expect(document.body.innerHTML).not.toContain("Agent stops");
		expect(screen.queryByDisplayValue("123456")).toBeNull();
		expect(supportTicketsAPI.create).not.toHaveBeenCalled();
	});

	it("loses the wish to go out by itself when the session ends, but not its text", () => {
		writeDraft("d", { content: { subject: "Agent stops" }, sendNow: true });
		stopSends();
		expect(readDraft("d")).toMatchObject({
			content: { subject: "Agent stops" },
			sendNow: false,
		});
	});

	it("says that it is not sent when the answer to the code was lost", async () => {
		supportEnrolmentAPI.confirm.mockImplementation(() => {
			statusIs(linked);
			return Promise.reject(new Error("Network Error"));
		});
		renderPage("?new=1");
		await toCode();
		await press("Confirm and send ticket");
		expect(await screen.findByText(NOT_SENT)).toBeInTheDocument();
		expect(supportTicketsAPI.create).not.toHaveBeenCalled();
		await press("Send ticket");
		await waitFor(() =>
			expect(supportTicketsAPI.create).toHaveBeenCalledTimes(1),
		);
	});

	it.each([
		["start", SEND],
		["confirm", "Confirm and send ticket"],
	])(
		"stays out of a form that cannot send it when joining closes at %s",
		async (step, name) => {
			supportEnrolmentAPI[step].mockImplementation(() => {
				cover({ joins_open: false });
				return Promise.reject(refusal(403, joinsClosed));
			});
			renderPage("?new=1");
			if (step === "confirm") {
				await toCode();
			} else {
				await write();
				await press("Continue");
			}
			await press(name);
			await act(() => new Promise((r) => setTimeout(r, 80)));
			expect(supportTicketsAPI.getCover.mock.calls.length).toBeGreaterThan(1);
			expect(
				screen.getByText(/Your company doesn't let people join from PatchMon/),
			).toBeInTheDocument();
			expect(screen.queryByLabelText("Subject")).toBeNull();
			expect(
				screen.getByRole("region", { name: "Your ticket" }),
			).toBeInTheDocument();
		},
	);

	it("is only offered for copying once codes are switched off", async () => {
		renderPage("?new=1");
		await write();
		statusIs({ ...none, me: { ...none.me, can_enrol: false } });
		await act(() => client.refetchQueries({ queryKey: ["license"] }));
		expect(await button("Connect")).toBeInTheDocument();
		expect(screen.queryByLabelText("Subject")).toBeNull();
		expect(await button("Copy text")).toBeInTheDocument();
	});

	it("is not sent for, or shown to, another user", async () => {
		const rerender = renderPage("?new=1");
		await toCode();
		mocks.user = { id: "u2", email: "ben@example.com" };
		statusIs({ ...linked, me: { ...linked.me, as: "ben@example.com" } });
		rerender();
		await act(() => new Promise((r) => setTimeout(r, 100)));
		expect(document.body.innerHTML).not.toMatch(/Agent stops|At night|a\.log/);
		expect(screen.queryByDisplayValue("Agent stops")).toBeNull();
		expect(screen.queryByDisplayValue("123456")).toBeNull();
		expect(supportTicketsAPI.create).not.toHaveBeenCalled();
	});

	it("is not sent when the browser now holds somebody else", async () => {
		renderPage("?new=1");
		await toCode();
		localStorage.getItem.mockReturnValue(JSON.stringify({ id: "u2" }));
		await press("Confirm and send ticket");
		await act(() => new Promise((r) => setTimeout(r, 100)));
		expect(supportTicketsAPI.create).not.toHaveBeenCalled();
	});
});

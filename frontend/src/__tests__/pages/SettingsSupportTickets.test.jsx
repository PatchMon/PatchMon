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
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const auth = vi.hoisted(() => ({ permissions: [], user: null }));
const settings = vi.hoisted(() => ({ value: {} }));
const mocks = vi.hoisted(() => ({
	toast: { success: vi.fn(), error: vi.fn() },
	confirm: vi.fn(),
	save: vi.fn(),
	copy: vi.fn(),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: auth.user,
		hasPermission: (p) => auth.permissions.includes(p),
		tenant: { host: "acme.cloud.example.invalid" },
	}),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: settings.value }),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false, reduceMotion: true }),
}));
vi.mock("../../contexts/ToastContext", () => ({ useToast: () => mocks.toast }));
vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => mocks.confirm,
}));
vi.mock("../../utils/clipboard", () => ({ copyText: mocks.copy }));
vi.mock("../../utils/saveBlob", () => ({ saveBlob: mocks.save }));
vi.mock("../../utils/api", async (orig) => ({
	...(await orig()),
	licenseAPI: {
		getEntitlements: vi.fn(),
		getStatus: vi.fn(),
		getSupport: vi.fn(),
	},
	communityAPI: { getLinks: vi.fn(() => Promise.reject(new Error("offline"))) },
	accountLinkAPI: { getStatus: vi.fn(), cloudStart: vi.fn() },
	fetchProfile: vi.fn(),
	supportTicketsAPI: {
		getCover: vi.fn(),
		list: vi.fn(),
		get: vi.fn(),
		create: vi.fn(),
		reply: vi.fn(),
		download: vi.fn(),
	},
}));

import SettingsSupport from "../../pages/settings/SettingsSupport";
import { formatBillingDate } from "../../utils/accountLink";
import {
	accountLinkAPI,
	fetchProfile,
	formatDate,
	licenseAPI,
	supportTicketsAPI,
} from "../../utils/api";
import { clearTicketDrafts } from "../../utils/ticketDrafts";
import replyAnswer from "../fixtures/account-link/reply.response.json";
import unlimitedAnswer from "../fixtures/account-link/server-support-unlimited.response.json";
import ticketAnswer from "../fixtures/account-link/ticket.response.json";
import listAnswer from "../fixtures/account-link/tickets.response.json";
import createAnswer from "../fixtures/account-link/tickets-create.response.json";

const PORTAL = "https://portal.example.invalid";
const NOW = "2026-12-22T14:05:00Z";
const shown = (text) => text.replace(/\s+/g, " ");

const status = ({ me, server, ...rest } = {}) => ({
	available: true,
	reason: null,
	deployment: "cloud",
	server: { status: "active", company: null, ...server },
	me: {
		status: "linked",
		browser: "known",
		available: ["billing", "tickets"],
		as: "ana@example.com",
		scopes: ["plan", "tickets"],
		can_connect: false,
		missing: [],
		...me,
	},
	can_disconnect: false,
	portal_url: PORTAL,
	...rest,
});
const cover = (over = {}) => ({
	unknown: false,
	...listAnswer.support,
	as_of: NOW,
	stale: false,
	...over,
});
const ticket = (over = {}) => ({
	...ticketAnswer.ticket,
	subject: "Agent stops",
	...over,
});
const message = (over = {}) => ({
	...ticketAnswer.messages[0],
	attachments: [],
	...over,
});
const list = (over = {}) => ({
	tickets: [ticket()],
	page: 1,
	per_page: 20,
	total: 1,
	as_of: NOW,
	stale: false,
	...over,
});
const ok = (data, date = NOW) => ({ data, headers: { date } });
const httpError = (status, code, extra = {}, headers = {}) =>
	Object.assign(new Error(String(status)), {
		response: { status, data: code ? { code, ...extra } : extra, headers },
	});

const Place = () => {
	const { pathname, search } = useLocation();
	return <output data-testid="place">{pathname + search}</output>;
};
const place = () => screen.getByTestId("place").textContent;

const renderPage = (search = "", plan = "cloud_free", cloud = true) => {
	licenseAPI.getEntitlements.mockResolvedValue({
		data: { state: "active", cloud, plan },
	});
	const client = new QueryClient();
	render(
		<QueryClientProvider client={client}>
			<MemoryRouter initialEntries={[`/settings/support${search}`]}>
				<SettingsSupport />
				<Place />
				<a href="/hosts">Hosts</a>
			</MemoryRouter>
		</QueryClientProvider>,
	);
	return client;
};

const expectToday = async () => {
	expect(
		await screen.findByRole("link", { name: /^Raise a request/ }),
	).toHaveAttribute(
		"href",
		`${PORTAL}/patchmon/go/raise-request?workspace=acme.cloud.example.invalid`,
	);
	expect(
		screen.getByText("Tickets are raised in the PatchMon portal."),
	).toBeInTheDocument();
	expect(screen.queryByRole("link", { name: "New ticket" })).toBeNull();
	expect(screen.queryByText("Your tickets")).toBeNull();
};
const expectHelp = () => {
	expect(
		screen.getByRole("link", { name: /^Documentation/ }),
	).toBeInTheDocument();
	expect(screen.getByRole("link", { name: /^Discord/ })).toBeInTheDocument();
};
const settle = () => act(() => new Promise((r) => setTimeout(r, 30)));

beforeEach(() => {
	vi.clearAllMocks();
	clearTicketDrafts();
	auth.permissions = ["can_use_support"];
	auth.user = { id: "u1" };
	fetchProfile.mockResolvedValue({ id: "u1" });
	localStorage.getItem.mockReturnValue(JSON.stringify({ id: "u1" }));
	settings.value = { admin_mode: true, client_portal_url: PORTAL };
	licenseAPI.getStatus.mockResolvedValue({ data: {} });
	licenseAPI.getSupport.mockResolvedValue({
		data: { support_tier: "community" },
	});
	accountLinkAPI.getStatus.mockResolvedValue({ data: status() });
	supportTicketsAPI.getCover.mockResolvedValue(ok(cover()));
	supportTicketsAPI.list.mockResolvedValue(ok(list()));
	supportTicketsAPI.get.mockResolvedValue(
		ok({ ticket: ticket(), messages: [message()] }),
	);
});
afterEach(() => {
	clearTicketDrafts();
	localStorage.getItem.mockReset();
});

describe("the portal's own example answers", () => {
	const wrap = { as_of: NOW, stale: false };
	const support = { unknown: false, ...listAnswer.support, stale: false };

	it("shows the list, the ticket and a reply", async () => {
		supportTicketsAPI.list.mockResolvedValue(
			ok({ ...listAnswer, support, ...wrap }),
		);
		supportTicketsAPI.get.mockResolvedValue(ok(ticketAnswer));
		supportTicketsAPI.reply.mockResolvedValue({ data: replyAnswer });
		renderPage();
		const rows = within(await screen.findByRole("table"));
		fireEvent.click(rows.getByRole("link", { name: "Agent offline" }));
		expect(
			await screen.findByText("The agent on web01 is offline."),
		).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Download log.txt" }),
		).toHaveTextContent("log.txt (2 KB)");
		fireEvent.change(screen.getByRole("textbox", { name: "Reply" }), {
			target: { value: "It is back online." },
		});
		fireEvent.click(screen.getByRole("button", { name: "Send reply" }));
		await waitFor(() =>
			expect(mocks.toast.success).toHaveBeenCalledWith("Reply sent"),
		);
	});

	it("accepts a new ticket", async () => {
		supportTicketsAPI.create.mockResolvedValue({
			data: { ...createAnswer, support },
		});
		renderPage("?new=1");
		fireEvent.change(await screen.findByLabelText("Subject"), {
			target: { value: "Agent offline" },
		});
		fireEvent.change(screen.getByLabelText("Description"), {
			target: { value: "The agent on web01 is offline." },
		});
		fireEvent.click(screen.getByRole("button", { name: "Send ticket" }));
		await waitFor(() =>
			expect(mocks.toast.success).toHaveBeenCalledWith(
				"Ticket T-2652-0007 sent",
			),
		);
	});

	it("shows an unlimited cover", async () => {
		supportTicketsAPI.getCover.mockResolvedValue(
			ok({ unknown: false, ...unlimitedAnswer.support, ...wrap }),
		);
		renderPage("", "cloud_paid");
		expect(
			await screen.findByText("2 raised this licence year."),
		).toBeInTheDocument();
	});
});

describe("today's page", () => {
	it.each(["switched_off", "portal_off", "no_licence", "weak_key"])(
		"is unchanged for %s, even for a linked user",
		async (reason) => {
			accountLinkAPI.getStatus.mockResolvedValue({
				data: status({ available: false, reason, me: { can_connect: true } }),
			});
			renderPage();
			await expectToday();
			await settle();
			await expectToday();
			expect(
				screen.getByText("6 support tickets a year, best effort"),
			).toBeInTheDocument();
			expect(screen.queryByText(/used|licence year/i)).toBeNull();
			expect(supportTicketsAPI.getCover).not.toHaveBeenCalled();
			expect(supportTicketsAPI.list).not.toHaveBeenCalled();
			expectHelp();
		},
	);

	it("stays when the status cannot be read", async () => {
		accountLinkAPI.getStatus.mockRejectedValue(new Error("Network Error"));
		renderPage("?new=1");
		await settle();
		await expectToday();
		expect(screen.queryByRole("textbox")).toBeNull();
		expectHelp();
	});

	it("asks nothing on self-hosted", async () => {
		settings.value = { admin_mode: false, client_portal_url: PORTAL };
		licenseAPI.getSupport.mockResolvedValue({
			data: { support_tier: "standard" },
		});
		renderPage("?new=1", "pro", false);
		expect(
			await screen.findByRole("link", { name: /^Raise a request/ }),
		).toBeInTheDocument();
		await settle();
		expect(accountLinkAPI.getStatus).not.toHaveBeenCalled();
		expect(supportTicketsAPI.getCover).not.toHaveBeenCalled();
		expect(screen.queryByRole("textbox")).toBeNull();
	});
});

describe("not linked", () => {
	it("shows the cover, the portal button and no Connect when it cannot connect", async () => {
		accountLinkAPI.getStatus.mockResolvedValue({
			data: status({ me: { status: "none", as: null, scopes: [] } }),
		});
		renderPage();
		expect(await screen.findByText(/2 of 6 tickets used/)).toBeInTheDocument();
		await expectToday();
		expect(screen.queryByRole("button", { name: "Connect" })).toBeNull();
		expect(supportTicketsAPI.list).not.toHaveBeenCalled();
	});

	it.each([
		[
			"not linked",
			{ status: "none", as: null, scopes: [] },
			"Raise tickets here",
		],
		[
			"linked without tickets",
			{ scopes: ["plan", "billing"] },
			"Add your tickets",
		],
		["ended", { status: "reconnect", scopes: [] }, "Connect again"],
	])("offers Connect when %s", async (_name, me, title) => {
		accountLinkAPI.getStatus.mockResolvedValue({
			data: status({ me: { ...me, can_connect: true, missing: ["tickets"] } }),
		});
		accountLinkAPI.cloudStart.mockRejectedValue(httpError(409, "copied"));
		renderPage();
		expect(await screen.findByText(title)).toBeInTheDocument();
		await expectToday();
		fireEvent.click(screen.getByRole("button", { name: "Connect" }));
		await waitFor(() =>
			expect(accountLinkAPI.cloudStart).toHaveBeenCalledWith(
				"/settings/support",
				null,
			),
		);
	});

	it.each(["reconnect", "not_linked", "insufficient_scope"])(
		"reads the status again when the list answers %s",
		async (code) => {
			supportTicketsAPI.list.mockRejectedValue(httpError(409, code));
			accountLinkAPI.getStatus
				.mockResolvedValueOnce({ data: status() })
				.mockResolvedValue({
					data: status({
						me: {
							status: "reconnect",
							scopes: [],
							can_connect: true,
							missing: ["tickets"],
						},
					}),
				});
			renderPage();
			expect(
				await screen.findByRole("button", { name: "Connect" }),
			).toBeInTheDocument();
			await expectToday();
		},
	);

	it("says in one sentence that connecting again adds tickets, and keeps the portal button", async () => {
		accountLinkAPI.getStatus.mockResolvedValue({
			data: status({
				me: {
					scopes: ["plan", "billing"],
					can_connect: true,
					missing: ["tickets"],
				},
			}),
		});
		renderPage();
		expect(
			await screen.findByText(
				"Connect again to add your support tickets to this page: the PatchMon portal opens, then brings you back here.",
			),
		).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Connect" })).toBeEnabled();
		await expectToday();
		expect(supportTicketsAPI.list).not.toHaveBeenCalled();
	});

	it.each([
		[
			"linked, only billing missing",
			{ scopes: ["plan"], missing: ["billing"] },
		],
		["linked, no field yet", { scopes: ["plan"], missing: undefined }],
		[
			"not linked, only billing missing",
			{ status: "none", as: null, scopes: [], missing: ["billing"] },
		],
		[
			"ended, only billing missing",
			{ status: "reconnect", scopes: [], missing: ["billing"] },
		],
	])("offers no Connect when it cannot add tickets: %s", async (_name, me) => {
		accountLinkAPI.getStatus.mockResolvedValue({
			data: status({ me: { can_connect: true, ...me } }),
		});
		renderPage();
		await screen.findByText(/2 of 6 tickets used/);
		await expectToday();
		expect(screen.queryByRole("button", { name: "Connect" })).toBeNull();
	});

	it("explains a copied server", async () => {
		accountLinkAPI.getStatus.mockResolvedValue({
			data: status({ server: { status: "copied" }, me: { status: "none" } }),
		});
		renderPage();
		expect(
			await screen.findByText(/copy of another PatchMon server/),
		).toBeInTheDocument();
		await expectToday();
	});

	it("locks the form when the plan has no support", async () => {
		supportTicketsAPI.list.mockRejectedValue(
			httpError(403, "support_not_included"),
		);
		renderPage();
		expect(await screen.findByTestId("support-locked")).toBeInTheDocument();
	});
});

describe("cover", () => {
	it("locks the form when it includes no support, and an unknown cover does not open it", async () => {
		supportTicketsAPI.getCover.mockResolvedValue(
			ok(cover({ plan: "community", included: false })),
		);
		const client = renderPage();
		expect(await screen.findByTestId("support-locked")).toBeInTheDocument();
		expect(screen.queryByRole("link", { name: "New ticket" })).toBeNull();
		expectHelp();

		supportTicketsAPI.getCover.mockResolvedValue(
			ok({ unknown: true, as_of: NOW, stale: false }),
		);
		await act(() => client.refetchQueries({ queryKey: ["license"] }));
		expect(screen.getByTestId("support-locked")).toBeInTheDocument();

		supportTicketsAPI.getCover.mockResolvedValue(ok(cover()));
		await act(() => client.refetchQueries({ queryKey: ["license"] }));
		expect(
			await screen.findByRole("link", { name: "New ticket" }),
		).toBeInTheDocument();
	});

	it("shows the count and the licence year", async () => {
		renderPage();
		expect(
			await screen.findByText("2 of 6 tickets used this licence year."),
		).toBeInTheDocument();
		expect(
			screen.getByText(
				shown(
					`Licence year: ${formatBillingDate("2026-03-14")} to ${formatBillingDate("2027-03-13")}.`,
				),
			),
		).toBeInTheDocument();
	});

	it("uses the portal's allowance, not a number of its own", async () => {
		supportTicketsAPI.getCover.mockResolvedValue(
			ok(cover({ allowed: 9, best_effort: false })),
		);
		renderPage();
		expect(
			await screen.findByText("9 support tickets a year"),
		).toBeInTheDocument();
		expect(screen.queryByText(/6 support tickets/)).toBeNull();
	});

	it("says unlimited with the real count", async () => {
		supportTicketsAPI.getCover.mockResolvedValue(
			ok(
				cover({
					plan: "cloud_paid",
					unlimited: true,
					allowed: null,
					over: null,
					used: 14,
				}),
			),
		);
		renderPage("", "cloud_paid");
		expect(
			await screen.findByText("14 raised this licence year."),
		).toBeInTheDocument();
		expect(screen.getByText("Unlimited support tickets")).toBeInTheDocument();
		expect(screen.queryByText(/ of /)).toBeNull();
	});

	it.each([
		[
			"unknown",
			() => Promise.resolve(ok({ unknown: true, as_of: NOW, stale: false })),
		],
		["failing", () => Promise.reject(httpError(503, "cover_unknown"))],
		["without a count", () => Promise.resolve(ok(cover({ used: null })))],
		["without a limit", () => Promise.resolve(ok(cover({ allowed: null })))],
		[
			"more than a day old",
			() => Promise.resolve(ok(cover({ as_of: "2026-12-21T13:00:00Z" }))),
		],
	])("never guesses when the cover is %s", async (_name, answer) => {
		supportTicketsAPI.getCover.mockImplementation(answer);
		renderPage();
		expect(
			await screen.findByText(
				"The number of tickets used cannot be shown at the moment.",
			),
		).toBeInTheDocument();
		expect(screen.queryByText(/unlimited|null|NaN|\d+ of/i)).toBeNull();
		expect(screen.getByRole("link", { name: "New ticket" })).toBeVisible();
	});

	it.each([
		["unknown", { unknown: true }],
		["without a count", cover({ unlimited: true, allowed: null, used: null })],
	])(
		"says nothing about the number on an unlimited plan when the cover is %s",
		async (_name, answer) => {
			supportTicketsAPI.getCover.mockResolvedValue(
				ok({ as_of: NOW, stale: false, ...answer }),
			);
			renderPage("", "cloud_paid");
			expect(
				await screen.findByText("Unlimited support tickets"),
			).toBeInTheDocument();
			await waitFor(() =>
				expect(supportTicketsAPI.getCover).toHaveBeenCalled(),
			);
			await settle();
			expect(
				screen.queryByText(/cannot be shown|raised this|Licence year/),
			).toBeNull();
			expect(screen.getByRole("link", { name: "New ticket" })).toBeVisible();
		},
	);

	it("dates an old cover", async () => {
		supportTicketsAPI.getCover.mockResolvedValue(
			ok(cover({ stale: true, as_of: "2026-12-22T11:05:00Z" })),
		);
		renderPage();
		expect(
			await screen.findByText(
				shown(`As of ${formatDate("2026-12-22T11:05:00Z")}.`),
			),
		).toBeInTheDocument();
	});

	it.each([
		[6, 0],
		[7, 1],
	])("never blocks a ticket at %i of 6", async (used, over) => {
		supportTicketsAPI.getCover.mockResolvedValue(ok(cover({ used, over })));
		auth.permissions = ["can_use_support", "can_manage_billing"];
		renderPage("?new=1");
		expect(
			await screen.findByText(
				new RegExp(
					`You've used ${used} of 6 tickets this year. You can still send this one.`,
				),
			),
		).toBeInTheDocument();
		expect(
			screen.getAllByRole("link", { name: /See support plans/ })[0],
		).toHaveAttribute(
			"href",
			`${PORTAL}/patchmon/go/support-plans?workspace=acme.cloud.example.invalid`,
		);
		expect(screen.getByRole("button", { name: "Send ticket" })).toBeEnabled();
	});

	const noSupport = () =>
		supportTicketsAPI.getCover.mockResolvedValue(
			ok(
				cover({
					included: false,
					best_effort: false,
					allowed: 0,
					used: 3,
					over: 3,
					period_start: null,
					period_end: null,
				}),
			),
		);

	it("locks only new tickets on a plan without support, and keeps the earlier ones", async () => {
		noSupport();
		auth.permissions = ["can_use_support", "can_manage_billing"];
		renderPage("?new=1");
		const locked = await screen.findByTestId("support-locked");
		expect(locked).toHaveTextContent(
			"Your plan does not include support tickets.",
		);
		expect(
			within(locked).getByRole("link", { name: /support/i }),
		).toHaveAttribute(
			"href",
			`${PORTAL}/patchmon/go/support-plans?workspace=acme.cloud.example.invalid`,
		);
		expect(screen.queryByLabelText("Subject")).toBeNull();
		expect(document.body.textContent).not.toMatch(
			/of 0|used|null|Licence year/,
		);
		const rows = within(await screen.findByRole("table"));
		fireEvent.click(rows.getByRole("link", { name: "Agent stops" }));
		expect(await screen.findByRole("textbox", { name: "Reply" })).toBeEnabled();
		expect(screen.getByRole("button", { name: "Send reply" })).toBeEnabled();
	});

	it("does not suggest a new ticket on a closed one when the plan has no support", async () => {
		noSupport();
		supportTicketsAPI.get.mockResolvedValue(
			ok({ ticket: ticket({ status: "closed", can_reply: false }) }),
		);
		renderPage("?ticket=T-2652-0007");
		expect(
			await screen.findByText("This ticket is closed."),
		).toBeInTheDocument();
	});

	it("keeps what is being written when the plan loses support", async () => {
		renderPage("?new=1");
		fireEvent.change(await screen.findByLabelText("Subject"), {
			target: { value: "Help" },
		});
		fireEvent.change(screen.getByLabelText("Description"), {
			target: { value: "Please" },
		});
		noSupport();
		supportTicketsAPI.create.mockRejectedValue(
			httpError(403, "support_not_included"),
		);
		fireEvent.click(screen.getByRole("button", { name: "Send ticket" }));
		expect(await screen.findByTestId("support-locked")).toBeInTheDocument();
		expect(screen.getByLabelText("Subject")).toHaveValue("Help");
	});

	it("offers no plans link to somebody who cannot buy", async () => {
		supportTicketsAPI.getCover.mockResolvedValue(
			ok(cover({ used: 7, over: 1 })),
		);
		renderPage("?new=1");
		await screen.findByText(/You can still send this one/);
		expect(screen.queryByRole("link", { name: /support plans/ })).toBeNull();
	});
});

describe("list", () => {
	const table = async () => within(await screen.findByRole("table"));

	it("shows open tickets, then all, with paging", async () => {
		supportTicketsAPI.list.mockResolvedValue(ok(list({ total: 45 })));
		renderPage();
		const rows = await table();
		expect(rows.getByRole("link", { name: "Agent stops" })).toHaveAttribute(
			"href",
			"/settings/support?ticket=T-2652-0007",
		);
		expect(rows.getByText("Open")).toHaveClass("badge-primary");
		expect(supportTicketsAPI.list).toHaveBeenLastCalledWith({
			state: "open",
			page: 1,
		});
		fireEvent.click(screen.getByRole("radio", { name: "All" }));
		await waitFor(() =>
			expect(supportTicketsAPI.list).toHaveBeenLastCalledWith({
				state: "all",
				page: 1,
			}),
		);
		fireEvent.click(await screen.findByRole("button", { name: "Next" }));
		await waitFor(() =>
			expect(supportTicketsAPI.list).toHaveBeenLastCalledWith({
				state: "all",
				page: 2,
			}),
		);
		expect(place()).toBe("/settings/support?state=all&page=2");
		expect(await screen.findByText("Page 2 of 3")).toBeInTheDocument();
	});

	it("words every status", async () => {
		const states = [
			["open", "Open"],
			["waiting_on_you", "Waiting on you"],
			["resolved", "Resolved"],
			["closed", "Closed"],
			["merged", "Closed"],
			["surprise", "Unknown"],
		];
		supportTicketsAPI.list.mockResolvedValue(
			ok(
				list({
					tickets: states.map(([s], i) =>
						ticket({ status: s, reference: `T-2652-000${i}` }),
					),
				}),
			),
		);
		renderPage();
		const rows = await table();
		for (const [, label] of states) {
			expect(rows.getAllByText(label).length).toBeGreaterThan(0);
		}
	});

	it("makes no link from a reference it does not recognise", async () => {
		supportTicketsAPI.list.mockResolvedValue(
			ok(list({ tickets: [ticket({ reference: "../../auth/logout" })] })),
		);
		renderPage();
		const rows = await table();
		expect(rows.queryByRole("link")).toBeNull();
	});

	it("says when there are none", async () => {
		supportTicketsAPI.list.mockResolvedValue(
			ok(list({ tickets: null, total: 0 })),
		);
		renderPage();
		expect(
			await screen.findByText("You have no open tickets for this workspace."),
		).toBeInTheDocument();
	});

	it("dates an old list and drops one more than an hour old", async () => {
		supportTicketsAPI.list.mockResolvedValue(
			ok(list({ stale: true, as_of: "2026-12-22T13:35:00Z" })),
		);
		const client = renderPage();
		expect(await screen.findByText(/^As of/)).toHaveTextContent(
			"The latest tickets cannot be loaded",
		);
		supportTicketsAPI.list.mockResolvedValue(
			ok(list({ stale: true, as_of: "2026-12-22T13:00:00Z" })),
		);
		await act(() => client.refetchQueries({ queryKey: ["license"] }));
		expect(
			await screen.findByText("Your tickets could not be loaded"),
		).toBeInTheDocument();
		expect(screen.queryByText("Agent stops")).toBeNull();
	});

	it("reads the status again when the list is not there any more", async () => {
		supportTicketsAPI.list.mockRejectedValue(httpError(404, "not_found"));
		accountLinkAPI.getStatus
			.mockResolvedValueOnce({ data: status() })
			.mockResolvedValue({
				data: status({ available: false, reason: "switched_off" }),
			});
		renderPage();
		await expectToday();
	});

	it("says tickets, not this ticket, when the list answers 404", async () => {
		supportTicketsAPI.list.mockRejectedValue(httpError(404, "not_found"));
		renderPage();
		expect(
			await screen.findByText(/Tickets are not available in PatchMon/),
		).toBeInTheDocument();
	});

	it("keeps the form and the portal in reach when the portal is down", async () => {
		supportTicketsAPI.list.mockRejectedValue(
			httpError(503, "temporarily_unavailable", { retry_after: 120 }),
		);
		renderPage();
		expect(await screen.findByText(/Try again in 2 minutes/)).toBeVisible();
		expect(screen.getByRole("button", { name: "Try again" })).toBeDisabled();
		expect(screen.getByRole("link", { name: "New ticket" })).toBeVisible();
		expect(screen.getByRole("link", { name: /^Open portal/ })).toBeVisible();
		expectHelp();
	});
});

describe("one ticket", () => {
	const OPEN = "?ticket=T-2652-0007";

	it("shows messages as plain text with their line breaks", async () => {
		const text = "Line one\n<b>x</b> <img src=x> https://evil.example\n[a](b)";
		supportTicketsAPI.get.mockResolvedValue(
			ok({
				ticket: ticket(),
				messages: [
					message(),
					message({ id: "992", from: "support", author: "Sam", text }),
					message({ id: "993", from: "colleague", author: "Lee" }),
				],
			}),
		);
		renderPage(OPEN);
		const messages = await screen.findByRole("list", { name: "Messages" });
		const items = within(messages).getAllByRole("listitem");
		expect(items).toHaveLength(3);
		expect(items[0]).toHaveTextContent("You");
		expect(items[1]).toHaveTextContent("SamSupport");
		expect(items[2]).toHaveTextContent("Lee");
		const body = items[1].querySelector("p");
		expect(body.textContent).toBe(text);
		expect(body).toHaveClass("whitespace-pre-wrap");
		expect(messages.querySelector("a, img, b")).toBeNull();
		expect(supportTicketsAPI.list).not.toHaveBeenCalled();
	});

	it("does not treat messages left out after a merge as an error", async () => {
		supportTicketsAPI.get.mockResolvedValue(
			ok({
				ticket: ticket(),
				messages: [message({ id: "1" }), message({ id: "9", from: "support" })],
			}),
		);
		renderPage(OPEN);
		const messages = await screen.findByRole("list", { name: "Messages" });
		expect(within(messages).getAllByRole("listitem")).toHaveLength(2);
		expect(
			screen.queryByText(/could not|missing|not be up to date/),
		).toBeNull();
		expect(screen.getByRole("textbox", { name: "Reply" })).toBeEnabled();
	});

	it.each(["../auth/logout", "T-1", "T-2652-0007/../x", ""])(
		"never asks for the reference %j",
		async (bad) => {
			renderPage(`?ticket=${encodeURIComponent(bad)}`);
			expect(await screen.findByText("Your tickets")).toBeInTheDocument();
			expect(supportTicketsAPI.get).not.toHaveBeenCalled();
		},
	);

	it.each([
		["merged", "Support joined this to another ticket."],
		["closed", /This ticket is closed/],
	])("offers no reply on a %s ticket", async (state, text) => {
		supportTicketsAPI.get.mockResolvedValue(
			ok({
				ticket: ticket({ status: state, can_reply: false }),
				messages: [],
			}),
		);
		renderPage(OPEN);
		expect(await screen.findByText(text)).toBeInTheDocument();
		if (state === "merged") {
			expect(screen.getByText("Closed")).toHaveClass("badge-secondary");
			expect(
				screen.queryByRole("link", { name: /^Open in portal/ }),
			).toBeNull();
		}
		expect(screen.queryByRole("textbox")).toBeNull();
	});

	it("says when a ticket is not available any more, and leads back", async () => {
		supportTicketsAPI.get.mockRejectedValue(httpError(404, "not_found"));
		renderPage(OPEN);
		expect(
			await screen.findByText("This ticket is not available here any more."),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
		fireEvent.click(screen.getByRole("link", { name: "All tickets" }));
		expect(await screen.findByText("Your tickets")).toBeInTheDocument();
	});

	it("sends a reply and shows it", async () => {
		supportTicketsAPI.reply.mockResolvedValue({
			data: { message: message({ id: "995", text: "It works now." }) },
		});
		renderPage(OPEN);
		const box = await screen.findByRole("textbox", { name: "Reply" });
		fireEvent.click(screen.getByRole("button", { name: "Send reply" }));
		expect(await screen.findByText("Enter a reply.")).toBeInTheDocument();
		fireEvent.change(box, { target: { value: "It works now." } });
		fireEvent.click(screen.getByRole("button", { name: "Send reply" }));
		await waitFor(() =>
			expect(mocks.toast.success).toHaveBeenCalledWith("Reply sent"),
		);
		const [reference, form, options] = supportTicketsAPI.reply.mock.calls[0];
		expect(reference).toBe("T-2652-0007");
		expect(form.get("body")).toBe("It works now.");
		expect(options.idempotencyKey).toMatch(/^[0-9a-f-]{36}$/);
		expect(options.expectedUser).toBe("u1");
		await waitFor(() => expect(box).toHaveValue(""));
	});

	it("keeps the reply when the ticket was closed meanwhile", async () => {
		supportTicketsAPI.reply.mockRejectedValue(httpError(409, "ticket_closed"));
		const client = renderPage(OPEN);
		const box = await screen.findByRole("textbox", { name: "Reply" });
		fireEvent.change(box, { target: { value: "One more thing" } });
		fireEvent.click(screen.getByRole("button", { name: "Send reply" }));
		expect(
			await screen.findByText(/was not sent, because this ticket/),
		).toBeVisible();
		supportTicketsAPI.get.mockResolvedValue(
			ok({ ticket: ticket({ status: "closed", can_reply: false }) }),
		);
		await act(() => client.refetchQueries({ queryKey: ["license"] }));
		expect(screen.getByRole("textbox", { name: "Reply" })).toHaveValue(
			"One more thing",
		);
		expect(mocks.toast.success).not.toHaveBeenCalled();
	});

	let client;
	const writeReply = async (text) => {
		client = renderPage(OPEN);
		const box = await screen.findByRole("textbox", { name: "Reply" });
		fireEvent.change(box, { target: { value: text } });
		fireEvent.click(screen.getByRole("button", { name: "Send reply" }));
	};

	it("talks about the reply when support is not included", async () => {
		supportTicketsAPI.reply.mockRejectedValue(
			httpError(403, "support_not_included"),
		);
		await writeReply("Hello");
		expect(
			await screen.findByText(
				"Your reply was not sent, because your plan does not include support tickets.",
			),
		).toBeInTheDocument();
	});

	it("after a conflict on a reply reads the messages again and offers a new reply", async () => {
		supportTicketsAPI.reply
			.mockRejectedValueOnce(new Error("Network Error"))
			.mockRejectedValueOnce(httpError(409, "idempotency_conflict"));
		await writeReply("First");
		await screen.findByText(/could not confirm that your reply was sent/);
		supportTicketsAPI.get.mockResolvedValue(
			ok({
				ticket: ticket(),
				messages: [message(), message({ id: "992", text: "First" })],
			}),
		);
		fireEvent.click(screen.getByRole("button", { name: "Try again" }));
		expect(
			await screen.findByRole("button", { name: "Send as a new reply" }),
		).toBeInTheDocument();
		expect(screen.getByRole("list", { name: "Messages" })).toHaveTextContent(
			"First",
		);
		const used = supportTicketsAPI.reply.mock.calls.map(
			([, , o]) => o.idempotencyKey,
		);
		expect(used[1]).toBe(used[0]);
	});

	it("goes on sending a reply when the user opens the list", async () => {
		let finish;
		supportTicketsAPI.reply.mockReturnValue(
			new Promise((resolve) => {
				finish = resolve;
			}),
		);
		await writeReply("Later");
		await waitFor(() => expect(finish).toBeTruthy());
		await waitFor(() => expect(supportTicketsAPI.reply).toHaveBeenCalled());
		fireEvent.click(screen.getByRole("link", { name: "All tickets" }));
		fireEvent.click(
			await screen.findAllByText("Agent stops").then((l) => l[0]),
		);
		expect(
			await screen.findByRole("button", { name: "Send reply" }),
		).toBeDisabled();
		fireEvent.click(screen.getByRole("link", { name: "All tickets" }));
		await act(async () => finish({ data: { message: message({ id: "5" }) } }));
		expect(mocks.toast.success).toHaveBeenCalledWith("Reply sent");
		expect(supportTicketsAPI.reply).toHaveBeenCalledTimes(1);
	});

	const failAway = async (error) => {
		let reject;
		supportTicketsAPI.reply.mockReturnValue(
			new Promise((_resolve, fail) => {
				reject = fail;
			}),
		);
		await writeReply("Stranded text");
		await waitFor(() => expect(supportTicketsAPI.reply).toHaveBeenCalled());
		supportTicketsAPI.list.mockResolvedValue(ok(list({ tickets: [] })));
		fireEvent.click(screen.getByRole("link", { name: "All tickets" }));
		await act(async () => reject(error));
	};
	const replyNotice = () =>
		screen.findByRole("region", { name: "Your reply to ticket T-2652-0007" });

	it("leads from the list to a reply that failed elsewhere, although its ticket is not listed", async () => {
		await failAway(new Error("Network Error"));
		expect(mocks.toast.error).toHaveBeenCalledWith(
			"PatchMon could not confirm that your reply to ticket T-2652-0007 was sent. The text is kept on the Support page.",
		);
		const box = await replyNotice();
		expect(box).toHaveTextContent("It may have been sent already.");
		expect(box).not.toHaveTextContent("Stranded");
		fireEvent.click(
			within(box).getByRole("link", { name: "Open ticket T-2652-0007" }),
		);
		expect(await screen.findByRole("textbox", { name: "Reply" })).toHaveValue(
			"Stranded text",
		);
		await waitFor(() =>
			expect(screen.queryByRole("region", { name: /^Your reply/ })).toBeNull(),
		);
	});

	it("takes the reference out of the page while the user is checked again", async () => {
		await failAway(new Error("Network Error"));
		const box = await replyNotice();
		const link = within(box).getByRole("link");
		link.focus();
		let answer;
		fetchProfile.mockReturnValue(
			new Promise((resolve) => {
				answer = resolve;
			}),
		);
		act(() => {
			client.refetchQueries({
				predicate: (q) => q.queryKey.includes("profile"),
			});
		});
		await waitFor(() => expect(link).toHaveAttribute("aria-disabled", "true"));
		expect(link).toHaveFocus();
		expect(document.body.innerHTML).not.toMatch(/T-2652-0007|Stranded/);
		fireEvent.click(link);
		expect(place()).toBe("/settings/support");
		await act(async () => answer({ id: "u1" }));
		await waitFor(() =>
			expect(link).toHaveAttribute(
				"href",
				"/settings/support?ticket=T-2652-0007",
			),
		);
		expect(link).toHaveFocus();
	});

	it("offers the text when that ticket is gone", async () => {
		await failAway(httpError(404, "not_found"));
		const box = await replyNotice();
		expect(within(box).queryByRole("link")).toBeNull();
		mocks.copy.mockResolvedValue(true);
		fireEvent.click(within(box).getByRole("button", { name: "Copy text" }));
		await waitFor(() =>
			expect(mocks.copy).toHaveBeenCalledWith("Stranded text"),
		);
	});

	it("offers the text on the ticket's own page when it turns out to be gone", async () => {
		await failAway(new Error("Network Error"));
		const box = await replyNotice();
		supportTicketsAPI.get.mockRejectedValue(httpError(404, "not_found"));
		client.removeQueries({ predicate: (q) => q.queryKey.includes("ticket") });
		fireEvent.click(within(box).getByRole("link"));
		expect(
			await screen.findByText("This ticket is not available here any more."),
		).toBeInTheDocument();
		expect(
			within(await replyNotice()).getByRole("button", { name: "Copy text" }),
		).toBeInTheDocument();
	});

	describe("attachments", () => {
		const file = { id: "77", name: "log\u202Etxt.exe", size: 4 };
		const open = async () => {
			supportTicketsAPI.get.mockResolvedValue(
				ok({
					ticket: ticket(),
					messages: [message({ attachments: [file] })],
				}),
			);
			renderPage(OPEN);
			return screen.findByRole("button", { name: "Download logtxt.exe" });
		};

		it("waits for another transfer before a download can be tried again", async () => {
			const button = await open();
			vi.useFakeTimers({ shouldAdvanceTime: true });
			try {
				supportTicketsAPI.download.mockRejectedValue(
					httpError(409, "transfer_in_progress", { retry_after: 5 }),
				);
				fireEvent.click(button);
				expect(
					await screen.findByText(
						/Another file is still being sent or downloaded/,
					),
				).toBeInTheDocument();
				expect(screen.queryByText(/The download failed/)).toBeNull();
				expect(button).toBeDisabled();
				await act(() => vi.advanceTimersByTimeAsync(5200));
				expect(button).toBeEnabled();
				expect(mocks.save).not.toHaveBeenCalled();
			} finally {
				vi.useRealTimers();
			}
		});

		it("saves a complete file under a clean name", async () => {
			const data = new Blob(["abcd"]);
			supportTicketsAPI.download.mockResolvedValue({ data });
			fireEvent.click(await open());
			await waitFor(() =>
				expect(mocks.save).toHaveBeenCalledWith(data, "logtxt.exe"),
			);
			expect(supportTicketsAPI.download).toHaveBeenCalledWith(
				"T-2652-0007",
				"77",
			);
		});

		it.each([
			["cut short", () => Promise.resolve({ data: new Blob(["ab"]) })],
			["broken", () => Promise.reject(new Error("Network Error"))],
			["refused", () => Promise.reject(httpError(404))],
		])(
			"shows a %s download as failed and saves nothing",
			async (_n, answer) => {
				supportTicketsAPI.download.mockImplementation(answer);
				fireEvent.click(await open());
				expect(await screen.findByText(/The download failed/)).toBeVisible();
				expect(mocks.save).not.toHaveBeenCalled();
			},
		);
	});
});

describe("new ticket", () => {
	const fill = async (subject = "Agent stops", description = "At night") => {
		fireEvent.change(await screen.findByLabelText("Subject"), {
			target: { value: subject },
		});
		fireEvent.change(screen.getByLabelText("Description"), {
			target: { value: description },
		});
	};
	const file = (name, size) => {
		const f = new File(["x"], name);
		Object.defineProperty(f, "size", { value: size });
		return f;
	};
	const attach = (...files) =>
		fireEvent.change(screen.getByTestId("ticket-files"), { target: { files } });
	const press = (name) => fireEvent.click(screen.getByRole("button", { name }));
	const keys = () =>
		supportTicketsAPI.create.mock.calls.map(([, o]) => o.idempotencyKey);

	it("sends everything once and opens the ticket", async () => {
		supportTicketsAPI.create.mockResolvedValue({
			data: { ticket: ticket(), support: cover({ used: 3 }) },
		});
		renderPage("?new=1");
		await fill();
		fireEvent.change(screen.getByLabelText(/Who is affected/), {
			target: { value: "site" },
		});
		const log = new File(["log"], "a.log");
		attach(log);
		press("Send ticket");
		press("Send ticket");
		await waitFor(() =>
			expect(place()).toBe("/settings/support?ticket=T-2652-0007"),
		);
		expect(supportTicketsAPI.create).toHaveBeenCalledTimes(1);
		const form = supportTicketsAPI.create.mock.calls[0][0];
		expect([...form.keys()]).toEqual([
			"subject",
			"description",
			"impact",
			"files[]",
		]);
		expect(form.get("impact")).toBe("site");
		expect(form.get("files[]").name).toBe("a.log");
		expect(mocks.toast.success).toHaveBeenCalledWith("Ticket T-2652-0007 sent");
		expect(await screen.findByText(/3 of 6 tickets used/)).toBeInTheDocument();
	});

	it("leaves the impact out when it is not set", async () => {
		supportTicketsAPI.create.mockResolvedValue({ data: { ticket: ticket() } });
		renderPage("?new=1");
		await fill();
		press("Send ticket");
		await waitFor(() => expect(supportTicketsAPI.create).toHaveBeenCalled());
		expect(supportTicketsAPI.create.mock.calls[0][0].has("impact")).toBe(false);
	});

	it("checks the limits before sending", async () => {
		renderPage("?new=1");
		await fill("  ", `${"x".repeat(19999)}\n`);
		attach(file("big.zip", 20 * 1024 * 1024 + 1));
		press("Send ticket");
		expect(await screen.findByText("Enter a subject.")).toBeInTheDocument();
		expect(screen.getByText(/Shorten this by 1 character\./)).toBeVisible();
		expect(screen.getByText("big.zip is larger than 20 MB.")).toBeVisible();
		await waitFor(() => expect(screen.getByLabelText("Subject")).toHaveFocus());
		press("Remove big.zip");
		attach(file("a", 13 * 1024 * 1024), file("b", 13 * 1024 * 1024));
		expect(screen.getByText(/larger than 25 MB in total/)).toBeVisible();
		attach(...Array.from({ length: 9 }, (_, i) => file(`f${i}`, 1)));
		expect(screen.getByText("Attach 10 files at most.")).toBeVisible();
		press("Send ticket");
		await settle();
		expect(supportTicketsAPI.create).not.toHaveBeenCalled();
	});

	it("shows the upload, then waits for the portal", async () => {
		let report;
		supportTicketsAPI.create.mockImplementation((_form, { onProgress }) => {
			report = onProgress;
			return new Promise(() => {});
		});
		renderPage("?new=1");
		await fill();
		press("Send ticket");
		await waitFor(() => expect(report).toBeTruthy());
		act(() => report(0.456));
		expect(screen.getByText("45%")).toBeInTheDocument();
		expect(screen.getByText("Sending")).toBeInTheDocument();
		act(() => report(1));
		expect(
			screen.getByText("Waiting for the portal to confirm"),
		).toBeInTheDocument();
		expect(screen.queryByText(/ sent$/)).toBeNull();
		expect(screen.getByLabelText("Subject")).toBeDisabled();
	});

	it("keeps everything after a lost answer, and keeps the key even when the content changes", async () => {
		supportTicketsAPI.create.mockRejectedValue(new Error("Network Error"));
		renderPage("?new=1");
		await fill();
		const log = new File(["log"], "a.log");
		attach(log);
		press("Send ticket");
		expect(
			await screen.findByText(/could not confirm that your ticket was sent/),
		).toBeInTheDocument();
		expect(screen.getByLabelText("Description")).toHaveValue("At night");
		expect(screen.getByText("a.log")).toBeInTheDocument();
		expect(mocks.toast.success).not.toHaveBeenCalled();
		expect(
			screen
				.getAllByRole("link", { name: /^Open in portal/ })
				.some((a) => a.href.includes("/patchmon/go/raise-request")),
		).toBe(true);

		press("Try again");
		await waitFor(() => expect(keys()).toHaveLength(2));
		await screen.findByRole("button", { name: "Try again" });
		await fill("Agent stops", "At night, every night");
		press("Try again");
		await waitFor(() => expect(keys()).toHaveLength(3));
		await screen.findByRole("button", { name: "Try again" });
		press("Remove a.log");
		press("Try again");
		await waitFor(() => expect(keys()).toHaveLength(4));
		expect(new Set(keys()).size).toBe(1);
	});

	const lostThen = async (error) => {
		supportTicketsAPI.create.mockRejectedValueOnce(new Error("Network Error"));
		renderPage("?new=1");
		await fill();
		press("Send ticket");
		await screen.findByText(/could not confirm/);
		await fill("Agent stops", "Changed text");
		if (error) supportTicketsAPI.create.mockRejectedValueOnce(error);
	};

	it("accepts changed content under the first key when the first send never arrived", async () => {
		await lostThen();
		supportTicketsAPI.create.mockResolvedValue({ data: { ticket: ticket() } });
		press("Try again");
		await waitFor(() =>
			expect(place()).toBe("/settings/support?ticket=T-2652-0007"),
		);
		expect(new Set(keys()).size).toBe(1);
		expect(supportTicketsAPI.create.mock.calls[1][0].get("description")).toBe(
			"Changed text",
		);
	});

	it("after a conflict refreshes the list, keeps the text, and only then offers a new ticket", async () => {
		await lostThen(httpError(409, "idempotency_conflict"));
		let listed;
		supportTicketsAPI.list.mockReturnValue(
			new Promise((resolve) => {
				listed = resolve;
			}),
		);
		press("Try again");
		await waitFor(() => expect(keys()).toHaveLength(2));
		await settle();
		const offer = { name: "Send as a new ticket" };
		expect(screen.queryByRole("button", offer)).toBeNull();
		await act(async () => listed(ok(list())));
		expect(
			await screen.findByText(
				/An earlier version of this ticket was already sent/,
			),
		).toBeInTheDocument();
		expect(screen.getByRole("table")).toHaveTextContent("Agent stops");
		expect(screen.getByLabelText("Description")).toHaveValue("Changed text");
		expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();

		fireEvent.submit(screen.getByRole("form", { name: "New ticket" }));
		await settle();
		expect(keys()).toHaveLength(2);

		fireEvent.click(screen.getByRole("radio", { name: "All" }));
		expect(place()).toBe("/settings/support?new=1&state=all");
		expect(screen.getByLabelText("Description")).toHaveValue("Changed text");

		supportTicketsAPI.create.mockResolvedValue({ data: { ticket: ticket() } });
		fireEvent.click(screen.getByRole("button", offer));
		await waitFor(() => expect(keys()).toHaveLength(3));
		expect(keys()[1]).toBe(keys()[0]);
		expect(keys()[2]).not.toBe(keys()[0]);
	});

	it("takes a new key for changed content after a real refusal", async () => {
		supportTicketsAPI.create.mockRejectedValue(
			httpError(400, "invalid_request"),
		);
		renderPage("?new=1");
		await fill();
		press("Send ticket");
		await screen.findByText(
			"Your ticket was not sent. Try again, or use the portal.",
		);
		await fill("Agent stops", "Changed text");
		press("Try again");
		await waitFor(() => expect(keys()).toHaveLength(2));
		expect(keys()[1]).not.toBe(keys()[0]);
	});

	it.each(["cover_unknown", "temporarily_unavailable"])(
		"keeps the text, the files and the key after a 503 %s, also for changed text",
		async (code) => {
			supportTicketsAPI.create.mockRejectedValue(httpError(503, code));
			renderPage("?new=1");
			await fill();
			attach(new File(["log"], "a.log"));
			press("Send ticket");
			expect(await screen.findByText(/Try again shortly/)).toBeInTheDocument();
			expect(screen.getByText("a.log")).toBeInTheDocument();
			await fill("Agent stops", "Changed text");
			press("Try again");
			await waitFor(() => expect(keys()).toHaveLength(2));
			expect(keys()[1]).toBe(keys()[0]);
		},
	);

	it("waits for another file transfer, then sends the same ticket under the same key", async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		try {
			supportTicketsAPI.create.mockRejectedValue(
				httpError(409, "transfer_in_progress", { retry_after: 5 }),
			);
			renderPage("?new=1");
			await fill();
			attach(new File(["log"], "a.log"));
			press("Send ticket");
			expect(
				await screen.findByText(
					"Another file is still being sent or downloaded. Try again in a moment.",
				),
			).toBeInTheDocument();
			expect(screen.getByRole("button", { name: "Try again" })).toBeDisabled();
			expect(screen.getByText("a.log")).toBeInTheDocument();
			await act(() => vi.advanceTimersByTimeAsync(5200));
			expect(screen.getByRole("button", { name: "Try again" })).toBeEnabled();
			await fill("Agent stops", "Changed text");
			press("Try again");
			await waitFor(() => expect(keys()).toHaveLength(2));
			expect(keys()[1]).toBe(keys()[0]);
		} finally {
			vi.useRealTimers();
		}
	});

	it("keeps the key when a retry of a lost send is refused", async () => {
		await lostThen(httpError(403, "access_denied"));
		press("Try again");
		expect(
			await screen.findByText(/An earlier try may have been sent\./),
		).toBeInTheDocument();
		press("Try again");
		await waitFor(() => expect(keys()).toHaveLength(3));
		expect(new Set(keys()).size).toBe(1);
	});

	it("stops promising after 24 hours, and asks to look first", async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		try {
			await lostThen();
			expect(screen.getByText(/It cannot be sent twice/)).toBeInTheDocument();
			await act(() =>
				vi.advanceTimersByTimeAsync((24 * 60 - 10) * 60 * 1000 + 200),
			);
			expect(
				screen.getByText(/trying again could send it twice/),
			).toBeInTheDocument();
			expect(screen.queryByText(/cannot be sent twice/)).toBeNull();
			expect(await screen.findByRole("table")).toBeInTheDocument();
			expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
			expect(screen.getByText("Your tickets")).toBeInTheDocument();
			press("Send as a new ticket");
			await waitFor(() => expect(keys()).toHaveLength(2));
			expect(keys()[1]).not.toBe(keys()[0]);
		} finally {
			vi.useRealTimers();
		}
	});

	const holdSend = () => {
		const held = {};
		supportTicketsAPI.create.mockImplementation(
			() =>
				new Promise((resolve, reject) => {
					Object.assign(held, { resolve, reject });
				}),
		);
		return held;
	};

	it("goes on sending when the user leaves and comes back, and sends once", async () => {
		const held = holdSend();
		renderPage("?new=1");
		await fill();
		press("Send ticket");
		await waitFor(() => expect(held.resolve).toBeTruthy());
		fireEvent.click(screen.getByRole("link", { name: "All tickets" }));
		expect(mocks.confirm).not.toHaveBeenCalled();
		const closing = new Event("beforeunload", { cancelable: true });
		window.dispatchEvent(closing);
		expect(closing.defaultPrevented).toBe(true);

		fireEvent.click(await screen.findByRole("link", { name: "New ticket" }));
		expect(
			await screen.findByRole("button", { name: "Send ticket" }),
		).toBeDisabled();
		expect(screen.getByText("Sending")).toBeInTheDocument();
		expect(screen.getByLabelText("Subject")).toHaveValue("Agent stops");
		fireEvent.submit(screen.getByRole("form", { name: "New ticket" }));
		await settle();
		expect(keys()).toHaveLength(1);

		await act(async () => held.resolve({ data: { ticket: ticket() } }));
		await waitFor(() =>
			expect(place()).toBe("/settings/support?ticket=T-2652-0007"),
		);
	});

	it("confirms and refreshes the list when it ends while the user is elsewhere", async () => {
		const held = holdSend();
		renderPage("?new=1");
		await fill();
		press("Send ticket");
		await waitFor(() => expect(held.resolve).toBeTruthy());
		fireEvent.click(screen.getByRole("link", { name: "All tickets" }));
		await screen.findByRole("table");
		const reads = supportTicketsAPI.list.mock.calls.length;
		await act(async () => held.resolve({ data: { ticket: ticket() } }));
		await waitFor(() =>
			expect(mocks.toast.success).toHaveBeenCalledWith(
				"Ticket T-2652-0007 sent",
			),
		);
		expect(supportTicketsAPI.list.mock.calls.length).toBeGreaterThan(reads);
		expect(place()).toBe("/settings/support");
		const closing = new Event("beforeunload", { cancelable: true });
		window.dispatchEvent(closing);
		expect(closing.defaultPrevented).toBe(false);
	});

	it("says so when it fails while the user is elsewhere, and keeps the text", async () => {
		const held = holdSend();
		renderPage("?new=1");
		await fill();
		press("Send ticket");
		await waitFor(() => expect(held.reject).toBeTruthy());
		fireEvent.click(screen.getByRole("link", { name: "All tickets" }));
		await act(async () => held.reject(new Error("Network Error")));
		expect(mocks.toast.error).toHaveBeenCalledWith(
			"PatchMon could not confirm that your ticket was sent. The text is kept on the Support page, under New ticket.",
		);
		fireEvent.click(await screen.findByRole("link", { name: "New ticket" }));
		expect(await screen.findByLabelText("Subject")).toHaveValue("Agent stops");
		expect(screen.getByText(/could not confirm/)).toBeInTheDocument();
	});

	it("stops the request and shows nothing once the drafts are cleared", async () => {
		const held = holdSend();
		renderPage("?new=1");
		await fill();
		press("Send ticket");
		await waitFor(() => expect(held.resolve).toBeTruthy());
		const { signal } = supportTicketsAPI.create.mock.calls[0][1];
		act(() => clearTicketDrafts());
		expect(signal.aborted).toBe(true);
		await act(async () => held.resolve({ data: { ticket: ticket() } }));
		expect(mocks.toast.success).not.toHaveBeenCalled();
		expect(screen.getByLabelText("Subject")).toHaveValue("");
	});

	const switchedOff = {
		data: status({
			available: false,
			reason: "switched_off",
			me: { status: "none", as: null, scopes: [] },
		}),
	};
	const loseTheForm = async (error, next = switchedOff) => {
		renderPage("?new=1");
		await fill("Private subject", "Private text");
		attach(new File(["log"], "a.log"));
		supportTicketsAPI.create.mockImplementation(() => {
			accountLinkAPI.getStatus.mockResolvedValue(next);
			return Promise.reject(error);
		});
		press("Send ticket");
	};
	const notice = () => screen.findByRole("region", { name: "Your ticket" });

	it("keeps the text in reach on today's page when the feature is switched off mid-send", async () => {
		await loseTheForm(httpError(404, "not_found"));
		const box = await notice();
		await expectToday();
		expect(box).toHaveTextContent("It was not sent.");
		expect(box).toHaveTextContent("Files: a.log");
		expect(screen.queryByRole("textbox")).toBeNull();
		expect(within(box).queryByRole("button", { name: /send|try/i })).toBeNull();
		mocks.copy.mockResolvedValue(true);
		fireEvent.click(within(box).getByRole("button", { name: "Copy text" }));
		await waitFor(() =>
			expect(mocks.copy).toHaveBeenCalledWith(
				"Private subject\n\nPrivate text",
			),
		);
		fireEvent.click(within(box).getByRole("button", { name: "Dismiss" }));
		expect(screen.queryByRole("region", { name: "Your ticket" })).toBeNull();
	});

	it("says when it may have been sent already", async () => {
		renderPage("?new=1");
		await fill();
		supportTicketsAPI.create.mockRejectedValue(new Error("Network Error"));
		press("Send ticket");
		await screen.findByText(/could not confirm/);
		supportTicketsAPI.create.mockImplementation(() => {
			accountLinkAPI.getStatus.mockResolvedValue(switchedOff);
			return Promise.reject(httpError(404, "not_found"));
		});
		press("Try again");
		expect(await notice()).toHaveTextContent("It may have been sent already.");
	});

	it("shows it when the link is removed while typing", async () => {
		const client = renderPage("?new=1");
		await fill();
		accountLinkAPI.getStatus.mockResolvedValue(switchedOff);
		await act(() => client.refetchQueries({ queryKey: ["license"] }));
		expect(await notice()).toHaveTextContent("It has not been sent.");
	});

	it.each([
		[
			"the profile is somebody else's",
			() => fetchProfile.mockResolvedValue({ id: "u2" }),
		],
		[
			"the profile cannot be read",
			() => fetchProfile.mockRejectedValue(httpError(503)),
		],
		[
			"the profile is still loading",
			() => fetchProfile.mockReturnValue(new Promise(() => {})),
		],
		[
			"the browser holds nobody",
			() => localStorage.getItem.mockReturnValue(null),
		],
		[
			"the browser holds somebody else",
			() => localStorage.getItem.mockReturnValue(JSON.stringify({ id: "u2" })),
		],
	])("shows nothing of the text when %s", async (_name, doubt) => {
		const client = renderPage("?new=1");
		await fill("Private subject", "Private text");
		doubt();
		accountLinkAPI.getStatus.mockResolvedValue(switchedOff);
		await act(() => client.refetchQueries({ queryKey: ["license"] }));
		await expectToday();
		await settle();
		expect(screen.queryByRole("region", { name: "Your ticket" })).toBeNull();
		expect(document.body.textContent).not.toMatch(/Private/);
	});

	it("names New ticket on the list", async () => {
		mocks.confirm.mockResolvedValue(true);
		renderPage("?new=1");
		await fill("Private subject", "Private text");
		fireEvent.click(screen.getByRole("link", { name: "All tickets" }));
		const box = await notice();
		expect(
			within(box).getByRole("link", { name: "Open New ticket" }),
		).toHaveAttribute("href", "/settings/support?new=1");
		expect(box).not.toHaveTextContent("Private");
	});

	const refocus = () => {
		let settleProfile;
		fetchProfile.mockReturnValue(
			new Promise((resolve, reject) => {
				settleProfile = { resolve, reject };
			}),
		);
		act(() => {
			focusManager.setFocused(false);
			focusManager.setFocused(true);
		});
		return () => settleProfile;
	};
	afterEach(() => focusManager.setFocused(undefined));

	it("keeps the notice and the focus while the user is checked again, without anything private", async () => {
		await loseTheForm(httpError(404, "not_found"));
		const box = await notice();
		const copy = within(box).getByRole("button", { name: "Copy text" });
		const dismiss = within(box).getByRole("button", { name: "Dismiss" });
		copy.focus();
		const profile = refocus();
		await waitFor(() => expect(copy).toHaveAttribute("aria-disabled", "true"));
		expect(copy).toBeEnabled();
		expect(copy).toHaveFocus();
		expect(box).toBeInTheDocument();
		expect(document.body.innerHTML).not.toMatch(/a\.log|Private/);
		fireEvent.click(copy);
		fireEvent.click(dismiss);
		expect(mocks.copy).not.toHaveBeenCalled();
		expect(box).toBeInTheDocument();

		await act(async () => profile().resolve({ id: "u1" }));
		await waitFor(() => expect(copy).toHaveAttribute("aria-disabled", "false"));
		expect(copy).toHaveFocus();
		expect(box).toHaveTextContent("a.log");
		mocks.copy.mockResolvedValue(true);
		fireEvent.click(copy);
		await waitFor(() => expect(mocks.copy).toHaveBeenCalledTimes(1));
	});

	it("checks the browser's user again at the click", async () => {
		await loseTheForm(httpError(404, "not_found"));
		const box = await notice();
		localStorage.getItem.mockReturnValue(JSON.stringify({ id: "u2" }));
		fireEvent.click(within(box).getByRole("button", { name: "Copy text" }));
		await settle();
		expect(mocks.copy).not.toHaveBeenCalled();
	});

	it.each([
		["finds somebody else", (p) => p.resolve({ id: "u2" })],
		["fails", (p) => p.reject(httpError(503))],
	])("removes the notice when the check %s", async (_name, end) => {
		await loseTheForm(httpError(404, "not_found"));
		await notice();
		const profile = refocus();
		await waitFor(() => expect(profile()).toBeTruthy());
		await act(async () => end(profile()));
		await waitFor(() =>
			expect(screen.queryByRole("region", { name: "Your ticket" })).toBeNull(),
		);
	});

	it("never turns into a sendable draft for a different connected account", async () => {
		const client = renderPage("?new=1");
		await fill("Private subject", "Private text");
		accountLinkAPI.getStatus.mockResolvedValue({
			data: status({ me: { as: "ben@example.com" } }),
		});
		await act(() => client.refetchQueries({ queryKey: ["license"] }));
		expect(await notice()).toBeInTheDocument();
		expect(await screen.findByLabelText("Subject")).toHaveValue("");
		press("Send ticket");
		expect(await screen.findByText("Enter a subject.")).toBeInTheDocument();
		expect(supportTicketsAPI.create).not.toHaveBeenCalled();
	});

	it("asks before Connect drops unsent text", async () => {
		const client = renderPage("?new=1");
		await fill();
		accountLinkAPI.getStatus.mockResolvedValue({
			data: status({
				me: {
					status: "none",
					as: null,
					scopes: [],
					can_connect: true,
					missing: ["tickets"],
				},
			}),
		});
		await act(() => client.refetchQueries({ queryKey: ["license"] }));
		mocks.confirm.mockResolvedValue(false);
		fireEvent.click(await screen.findByRole("button", { name: "Connect" }));
		await waitFor(() =>
			expect(mocks.confirm).toHaveBeenCalledWith(
				expect.objectContaining({ title: "Leave without sending?" }),
			),
		);
		await settle();
		expect(accountLinkAPI.cloudStart).not.toHaveBeenCalled();
		mocks.confirm.mockResolvedValue(true);
		accountLinkAPI.cloudStart.mockRejectedValue(httpError(409, "copied"));
		fireEvent.click(screen.getByRole("button", { name: "Connect" }));
		await waitFor(() => expect(accountLinkAPI.cloudStart).toHaveBeenCalled());
	});

	it.each([null, {}, "<html>", { ticket: { reference: "nope" } }])(
		"never says it was sent after the answer %j",
		async (data) => {
			supportTicketsAPI.create.mockResolvedValue({ data });
			renderPage("?new=1");
			await fill();
			press("Send ticket");
			expect(await screen.findByText(/could not confirm/)).toBeInTheDocument();
			expect(mocks.toast.success).not.toHaveBeenCalled();
		},
	);

	it.each([
		[
			429,
			"rate_limited",
			{ retry_after: 600 },
			/Try again in 10 minutes/,
			true,
		],
		[503, "cover_unknown", {}, /support plan cannot be checked/, false],
		[
			503,
			"temporarily_unavailable",
			{ retry_after: 30 },
			/could not confirm.* Try again in less than a minute\./,
			true,
		],
		[408, "upload_timeout", {}, /upload took too long/, false],
		[413, "too_large", { fields: ["files"] }, /files are too large/, false],
		[413, null, {}, /files are too large/, false],
		[404, "not_found", {}, /tickets are not available in PatchMon/, false],
		[
			409,
			"reconnect",
			{},
			/connection to your PatchMon account has ended/,
			false,
		],
		[
			403,
			"support_not_included",
			{},
			/does not include support tickets/,
			false,
		],
		[403, "access_denied", {}, /did not allow it/, false],
		[400, "invalid_request", {}, /Your ticket was not sent\. Try again/, false],
	])(
		"explains a %i %s and keeps the text",
		async (http, code, extra, text, waits) => {
			supportTicketsAPI.create.mockRejectedValue(httpError(http, code, extra));
			renderPage("?new=1");
			await fill();
			press("Send ticket");
			expect(await screen.findByText(text)).toBeInTheDocument();
			expect(screen.getByLabelText("Subject")).toHaveValue("Agent stops");
			const again = screen.getByRole("button", { name: "Try again" });
			expect(again.disabled).toBe(waits);
		},
	);

	it("marks the refused fields in its own words", async () => {
		supportTicketsAPI.create.mockRejectedValue(
			httpError(422, "validation_failed", {
				fields: ["subject", "files", "other"],
			}),
		);
		renderPage("?new=1");
		await fill();
		press("Send ticket");
		expect(
			await screen.findByText(/did not accept this subject/),
		).toBeVisible();
		expect(screen.getByText(/did not accept these files/)).toBeVisible();
		const subject = screen.getByLabelText("Subject");
		expect(subject).toHaveAttribute("aria-invalid", "true");
		const summary = screen.getByText(/Check the fields marked below/);
		expect(
			summary.compareDocumentPosition(subject) &
				Node.DOCUMENT_POSITION_FOLLOWING,
		).toBeTruthy();
		await waitFor(() => expect(subject).toHaveFocus());
	});

	it("keeps the form while the link ends, and does not give the text to another person", async () => {
		const client = renderPage("?new=1");
		await fill("Private", "Only mine");
		accountLinkAPI.getStatus.mockResolvedValue({
			data: status({
				me: { status: "reconnect", scopes: [], can_connect: true },
			}),
		});
		await act(() => client.refetchQueries({ queryKey: ["license"] }));
		expect(screen.getByLabelText("Subject")).toHaveValue("Private");
		accountLinkAPI.getStatus.mockResolvedValue({
			data: status({ me: { as: "ben@example.com" } }),
		});
		await act(() => client.refetchQueries({ queryKey: ["license"] }));
		await waitFor(() =>
			expect(screen.getByLabelText("Subject")).toHaveValue(""),
		);
	});

	it.each([
		["another person", status({ me: { as: "ben@example.com" } })],
		["nobody", status({ me: { status: "none", as: null, scopes: [] } })],
	])("sends nothing when the connected account is now %s", async (_n, next) => {
		renderPage("?new=1");
		await fill("Private", "Only mine");
		accountLinkAPI.getStatus.mockResolvedValue({ data: next });
		press("Send ticket");
		await waitFor(() =>
			expect(screen.queryByDisplayValue("Private")).toBeNull(),
		);
		await settle();
		expect(supportTicketsAPI.create).not.toHaveBeenCalled();
	});

	it("sends nothing when it cannot check who is signed in", async () => {
		renderPage("?new=1");
		await fill();
		accountLinkAPI.getStatus.mockRejectedValue(httpError(503));
		press("Send ticket");
		expect(
			await screen.findByText(/could not check who is signed in/),
		).toBeInTheDocument();
		expect(screen.getByLabelText("Subject")).toHaveValue("Agent stops");
		expect(supportTicketsAPI.create).not.toHaveBeenCalled();
	});

	it("sends nothing when this browser now holds another user", async () => {
		renderPage("?new=1");
		await fill();
		localStorage.getItem.mockReturnValue(JSON.stringify({ id: "u2" }));
		try {
			press("Send ticket");
			expect(
				await screen.findByText(/account signed in here has changed/),
			).toBeInTheDocument();
			expect(supportTicketsAPI.create).not.toHaveBeenCalled();
		} finally {
			localStorage.getItem.mockReset();
		}
	});

	it("warns before leaving with unsent text, and still has it on return", async () => {
		mocks.confirm.mockResolvedValue(false);
		renderPage("?new=1");
		await screen.findByLabelText("Subject");
		const quiet = new Event("beforeunload", { cancelable: true });
		window.dispatchEvent(quiet);
		expect(quiet.defaultPrevented).toBe(false);
		await fill();
		const loud = new Event("beforeunload", { cancelable: true });
		window.dispatchEvent(loud);
		expect(loud.defaultPrevented).toBe(true);

		fireEvent.click(screen.getByRole("link", { name: "All tickets" }));
		await waitFor(() =>
			expect(mocks.confirm).toHaveBeenCalledWith(
				expect.objectContaining({
					title: "Leave without sending?",
					message: "Your ticket has not been sent.",
				}),
			),
		);
		expect(place()).toBe("/settings/support?new=1");
		mocks.confirm.mockResolvedValue(true);
		fireEvent.click(screen.getByRole("link", { name: "All tickets" }));
		fireEvent.click(await screen.findByRole("link", { name: "New ticket" }));
		expect(await screen.findByLabelText("Description")).toHaveValue("At night");
	});
});

describe("this browser", () => {
	const MAIN = "https://acme.cloud.example.invalid";
	const PROVE = { name: "Continue to the portal" };
	const unproven = (me) => ({
		data: status({ me: { browser: "unknown", as: null, scopes: [], ...me } }),
	});
	const elsewhere = unproven({ browser: "other_address", main_url: MAIN });
	const refusal = (code = "browser_unknown") => httpError(403, code);
	const press = (name) => fireEvent.click(screen.getByRole("button", { name }));
	const expectNothingPersonal = (client) => {
		expect(document.body.textContent.replace(place(), "")).not.toMatch(
			/Agent stops|T-2652|ana@example/,
		);
		expect(
			client
				.getQueryCache()
				.getAll()
				.filter(
					({ queryKey, state }) =>
						["tickets", "ticket"].includes(queryKey[3]) && state.data,
				),
		).toEqual([]);
		expect(
			JSON.stringify(
				client
					.getQueryCache()
					.getAll()
					.map(({ queryKey }) => queryKey),
			),
		).not.toMatch(/ana@example/);
	};
	const type = async (name, value) =>
		fireEvent.change(await screen.findByRole("textbox", { name }), {
			target: { value },
		});

	it.each(["", "?new=1", "?ticket=T-2652-0007"])(
		"asks for the portal at %j and reads no tickets",
		async (search) => {
			accountLinkAPI.getStatus.mockResolvedValue(unproven());
			accountLinkAPI.cloudStart.mockRejectedValue(httpError(409, "copied"));
			renderPage(search);
			expect(
				await screen.findByText(
					"You're signed in to PatchMon. Your tickets need one more step in this browser: continue to the PatchMon portal, and you come straight back to this page. PatchMon then remembers this browser for 180 days. On a shared computer, use a private window.",
				),
			).toBeInTheDocument();
			await expectToday();
			expect(screen.queryByRole("textbox")).toBeNull();
			expect(supportTicketsAPI.list).not.toHaveBeenCalled();
			expect(supportTicketsAPI.get).not.toHaveBeenCalled();
			press(PROVE.name);
			await waitFor(() =>
				expect(accountLinkAPI.cloudStart).toHaveBeenCalledWith(
					"/settings/support",
					null,
				),
			);
		},
	);

	it("leads to Support at the main address", async () => {
		accountLinkAPI.getStatus.mockResolvedValue(elsewhere);
		renderPage();
		expect(
			await screen.findByRole("link", { name: /^Open Support there/ }),
		).toHaveAttribute("href", `${MAIN}/settings/support`);
		expect(
			screen.getByText(
				"Your tickets open only at this workspace's main address, acme.cloud.example.invalid. You may have to sign in there.",
			),
		).toBeInTheDocument();
		await expectToday();
	});

	it("still offers the portal buttons for a plan without support", async () => {
		accountLinkAPI.getStatus.mockResolvedValue(unproven());
		supportTicketsAPI.getCover.mockResolvedValue(
			ok(cover({ included: false })),
		);
		renderPage();
		expect(await screen.findByTestId("support-locked")).toBeInTheDocument();
		expect(screen.getByRole("button", PROVE)).toBeInTheDocument();
	});

	it("looks as it does without tickets while they are switched off, and keeps the text", async () => {
		const client = renderPage("?ticket=T-2652-0007");
		await type("Reply", "Still broken");
		accountLinkAPI.getStatus.mockResolvedValue(
			unproven({ available: ["billing"] }),
		);
		await act(() => client.refetchQueries({ queryKey: ["license"] }));
		await expectToday();
		expect(
			await screen.findByRole("region", { name: /^Your reply/ }),
		).toBeInTheDocument();
		expect(screen.queryByRole("textbox")).toBeNull();
		expect(screen.queryByText(/Show that it's you|main address/)).toBeNull();
		expect(document.body.textContent).not.toMatch(/Agent stops|ana@example/);
	});

	it("drops the list after a 403, and asks once", async () => {
		const client = renderPage();
		await screen.findByRole("table");
		supportTicketsAPI.list.mockClear();
		supportTicketsAPI.list.mockRejectedValue(refusal());
		await act(() =>
			client.refetchQueries({
				queryKey: ["license", "account-link", "u1", "tickets"],
			}),
		);
		expect(await screen.findByRole("button", PROVE)).toBeInTheDocument();
		expect(
			screen.getByRole("heading", { name: "Show that it's you" }),
		).toHaveFocus();
		await act(() => new Promise((r) => setTimeout(r, 200)));
		expect(supportTicketsAPI.list).toHaveBeenCalledTimes(1);
		expect(accountLinkAPI.getStatus).toHaveBeenCalledTimes(2);
		expectNothingPersonal(client);
	});

	it("drops an open ticket when a download is refused", async () => {
		supportTicketsAPI.get.mockResolvedValue(ok(ticketAnswer));
		supportTicketsAPI.download.mockRejectedValue(refusal("other_address"));
		const client = renderPage("?ticket=T-2652-0007");
		await screen.findByRole("button", { name: "Download log.txt" });
		accountLinkAPI.getStatus.mockResolvedValue(elsewhere);
		press("Download log.txt");
		expect(
			await screen.findByRole("link", { name: /^Open Support there/ }),
		).toBeInTheDocument();
		expect(document.body.textContent).not.toMatch(/web01|log\.txt/);
		expectNothingPersonal(client);
		expect(mocks.save).not.toHaveBeenCalled();
	});

	it.each([
		["the reply is refused", () => {}],
		[
			"the check before it finds the browser unknown",
			() => accountLinkAPI.getStatus.mockResolvedValue(unproven()),
		],
	])("keeps the text of a reply when %s", async (_name, prepare) => {
		supportTicketsAPI.reply.mockImplementation(() => {
			accountLinkAPI.getStatus.mockResolvedValue(unproven());
			return Promise.reject(refusal());
		});
		const client = renderPage("?ticket=T-2652-0007");
		await type("Reply", "Still broken");
		prepare();
		press("Send reply");
		const box = await screen.findByRole("region", { name: /^Your reply/ });
		expect(screen.getByRole("button", PROVE)).toBeInTheDocument();
		expect(screen.queryByRole("textbox")).toBeNull();
		expect(document.body.textContent).not.toMatch(/Agent stops|ana@example/);
		expect(box).toHaveTextContent(
			"It was not sent. Copy the text before you continue to the portal, so that you can paste it when you come back.",
		);
		mocks.copy.mockResolvedValue(true);
		fireEvent.click(within(box).getByRole("button", { name: "Copy text" }));
		await waitFor(() =>
			expect(mocks.copy).toHaveBeenCalledWith("Still broken"),
		);
		mocks.confirm.mockResolvedValue(false);
		press(PROVE.name);
		await waitFor(() => expect(mocks.confirm).toHaveBeenCalled());
		expect(accountLinkAPI.cloudStart).not.toHaveBeenCalled();

		accountLinkAPI.getStatus.mockResolvedValue({ data: status() });
		await act(() => client.refetchQueries({ queryKey: ["license"] }));
		expect(await screen.findByRole("textbox", { name: "Reply" })).toHaveValue(
			"Still broken",
		);
	});

	it("shows the text to nobody else", async () => {
		const client = renderPage("?new=1");
		await type("Subject", "Private subject");
		fetchProfile.mockResolvedValue({ id: "u2" });
		accountLinkAPI.getStatus.mockResolvedValue(unproven());
		await act(() => client.refetchQueries({ queryKey: ["license"] }));
		expect(await screen.findByRole("button", PROVE)).toBeInTheDocument();
		await settle();
		expect(screen.queryByRole("region", { name: "Your ticket" })).toBeNull();
		expect(document.body.innerHTML).not.toMatch(/Private/);
	});

	it("stops an upload, and says it may have been sent", async () => {
		supportTicketsAPI.create.mockImplementation(
			(_form, { signal }) =>
				new Promise((_resolve, reject) => {
					signal.addEventListener("abort", () => reject(new Error("canceled")));
				}),
		);
		const client = renderPage("?new=1");
		await type("Subject", "Agent stops");
		await type("Description", "At night");
		press("Send ticket");
		await waitFor(() => expect(supportTicketsAPI.create).toHaveBeenCalled());
		accountLinkAPI.getStatus.mockResolvedValue(unproven());
		await act(() =>
			client.refetchQueries({
				queryKey: ["license", "account-link", "u1", "status"],
			}),
		);
		const { signal } = supportTicketsAPI.create.mock.calls[0][1];
		await waitFor(() => expect(signal.aborted).toBe(true));
		expect(
			await screen.findByRole("region", { name: "Your ticket" }),
		).toHaveTextContent("It may have been sent already.");
		expect(supportTicketsAPI.create).toHaveBeenCalledTimes(1);
	});
});

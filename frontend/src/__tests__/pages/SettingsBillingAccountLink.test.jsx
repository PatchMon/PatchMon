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
import { MemoryRouter } from "react-router-dom";
import {
	afterAll,
	afterEach,
	beforeAll,
	beforeEach,
	describe,
	expect,
	it,
	vi,
} from "vitest";

const auth = vi.hoisted(() => ({ permissions: [], user: null }));
const settings = vi.hoisted(() => ({ value: {} }));

vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));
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
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));
vi.mock("../../utils/api", async (orig) => ({
	...(await orig()),
	licenseAPI: { getEntitlements: vi.fn(), getStatus: vi.fn() },
	billingAPI: { createPortalSession: vi.fn() },
	accountLinkAPI: {
		getStatus: vi.fn(),
		getBilling: vi.fn(),
		cloudStart: vi.fn(),
	},
}));

import SettingsBilling from "../../pages/settings/SettingsBilling";
import { formatBillingDate, formatMinorUnits } from "../../utils/accountLink";
import { accountLinkAPI, formatDate, licenseAPI } from "../../utils/api";
import { formatLicenceDate } from "../../utils/licenceDisplay";
import { LICENSE_QUERY_KEY } from "../../utils/license";
import { clearTicketDrafts, readDraft } from "../../utils/ticketDrafts";
import { sendDraft } from "../../utils/ticketSends";

const zone = process.env.TZ;
beforeAll(() => {
	process.env.TZ = "Europe/London";
});
afterAll(() => {
	if (zone === undefined) delete process.env.TZ;
	else process.env.TZ = zone;
});

// Queries collapse the page's white space, and some locales format with narrow spaces.
const shown = (text) => text.replace(/\s+/g, " ");
const gbp = (amount) => shown(formatMinorUnits(amount, "GBP"));
const hoursAgo = (hours) =>
	new Date(Date.now() - hours * 60 * 60 * 1000).toISOString();

const PORTAL = "https://portal.example.invalid";
const MARKER = "patchmon.account_link.";
const markers = () =>
	localStorage.setItem.mock.calls.filter(([key]) => key.startsWith(MARKER));
const CONNECT = { name: "Connect" };

const status = ({ me, server, ...rest } = {}) => ({
	available: true,
	reason: null,
	deployment: "cloud",
	server: { status: "active", company: "Example Ltd", ...server },
	me: {
		status: "linked",
		browser: "known",
		available: ["billing", "tickets"],
		as: "ana@example.com",
		scopes: ["plan", "billing"],
		can_connect: false,
		...me,
	},
	can_disconnect: false,
	portal_url: PORTAL,
	...rest,
});
const unlinked = status({
	me: { status: "none", as: null, scopes: [], can_connect: true },
});

const invoice = (over = {}) => ({
	id: "1042",
	number: "INV-1042",
	status: "issued",
	issue_date: "2026-12-01",
	due_date: "2026-12-31",
	currency: "GBP",
	amount: 12000,
	mixed: false,
	balance: 12000,
	...over,
});
const billing = (over = {}) => ({
	card: {
		brand: "visa",
		last4: "4242",
		exp_month: 4,
		exp_year: 2028,
		status: "active",
	},
	direct_debit: false,
	plan: { name: "PatchMon Cloud", renews_on: "2027-03-01", cycle: "annual" },
	invoices: [invoice()],
	page: 1,
	per_page: 20,
	total: 1,
	as_of: hoursAgo(0),
	stale: false,
	...over,
});

const httpError = (code, status, extra = {}, headers = {}) =>
	Object.assign(new Error(String(status)), {
		response: { status, data: code ? { code, ...extra } : extra, headers },
	});

const renderPage = (
	entitlements = { state: "active", cloud: true, plan: "cloud_paid" },
) => {
	licenseAPI.getEntitlements.mockResolvedValue({ data: entitlements });
	const client = new QueryClient();
	const page = () => (
		<QueryClientProvider client={client}>
			<MemoryRouter>
				<SettingsBilling />
			</MemoryRouter>
		</QueryClientProvider>
	);
	const view = render(page());
	client.rerenderPage = () => view.rerender(page());
	return client;
};

const expectLinks = (names) => {
	expect(screen.getByRole("link", { name: /^Open portal/ })).toHaveAttribute(
		"href",
		PORTAL,
	);
	for (const name of names) {
		expect(screen.getByRole("link", { name })).toBeInTheDocument();
	}
};
const expectPortalLinks = () => expectLinks([/^Payment methods/, /^Invoices/]);
const expectOnlyPortalLinks = () => {
	expectPortalLinks();
	expect(screen.queryByRole("button")).toBeNull();
	expect(
		screen.queryAllByRole("heading").map((heading) => heading.textContent),
	).toEqual(["Billing", "Plan", "Payment and invoices"]);
	expect(screen.queryByRole("alert")).toBeNull();
};

const settle = async (mock) => {
	await waitFor(() => expect(mock).toHaveBeenCalled());
	await screen.findByRole("link", { name: /^Open portal/ });
	await new Promise((r) => setTimeout(r, 20));
};

const originalLocation = window.location;
const assign = vi.fn();

beforeEach(() => {
	vi.resetAllMocks();
	sessionStorage.clear();
	auth.permissions = ["can_manage_billing"];
	auth.user = { id: "u1" };
	settings.value = {
		admin_mode: true,
		billing_portal: true,
		client_portal_url: PORTAL,
	};
	accountLinkAPI.getStatus.mockResolvedValue({ data: status() });
	accountLinkAPI.getBilling.mockResolvedValue({ data: billing() });
	Object.defineProperty(window, "location", {
		configurable: true,
		value: { ...originalLocation, assign },
	});
});
afterEach(() => {
	Object.defineProperty(window, "location", {
		configurable: true,
		value: originalLocation,
	});
});

const table = async () => within(await screen.findByRole("table"));

describe("linked", () => {
	it("shows the plan, the card and the invoices, each with its own way to the portal", async () => {
		renderPage();
		expect(await screen.findByText("PatchMon Cloud")).toBeInTheDocument();
		expect(screen.getByText("Billed annually")).toBeInTheDocument();
		expect(screen.getByText("Visa ending 4242")).toBeInTheDocument();
		expect(screen.getByText("Expires 04/2028")).toBeInTheDocument();
		expect(
			screen.getByText(/Connected as ana@example.com for Example Ltd/),
		).toBeInTheDocument();
		const rows = await table();
		expect(rows.getByText("INV-1042")).toBeInTheDocument();
		expect(rows.getByText(gbp(12000))).toBeInTheDocument();
		expect(rows.getByText("Issued")).toHaveClass("badge-primary");
		expect(screen.queryByText(/As of/)).toBeNull();
		expect(screen.queryByRole("button", CONNECT)).toBeNull();
		expectLinks([
			/^Change plan/,
			/^Manage payment method/,
			/^View invoices in portal/,
		]);
		expect(
			screen.queryAllByRole("heading").map((heading) => heading.textContent),
		).toEqual(["Billing", "Plan", "Payment method", "Invoices"]);
	});

	it("shows a card added in the portal on return to the tab", async () => {
		accountLinkAPI.getBilling.mockResolvedValue({
			data: billing({ card: null, invoices: [], total: 0 }),
		});
		renderPage();
		expect(await screen.findByText("PatchMon Cloud")).toBeInTheDocument();
		expect(screen.queryByText("Visa ending 4242")).toBeNull();
		accountLinkAPI.getBilling.mockResolvedValue({ data: billing() });
		act(() => {
			focusManager.setFocused(false);
			focusManager.setFocused(true);
		});
		expect(await screen.findByText("Visa ending 4242")).toBeInTheDocument();
		expect((await table()).getByText("INV-1042")).toBeInTheDocument();
		focusManager.setFocused(undefined);
	});

	it("shows Direct Debit without a card", async () => {
		accountLinkAPI.getBilling.mockResolvedValue({
			data: billing({ card: null, direct_debit: true }),
		});
		renderPage();
		expect(await screen.findByText("Direct Debit")).toBeInTheDocument();
		expectLinks([/^Manage payment method/]);
	});

	it("shows the card first when both are set up", async () => {
		accountLinkAPI.getBilling.mockResolvedValue({
			data: billing({ direct_debit: true }),
		});
		renderPage();
		expect(await screen.findByText("Visa ending 4242")).toBeInTheDocument();
		expect(screen.getByText("Direct Debit is also set up")).toBeVisible();
	});

	it("handles every null", async () => {
		accountLinkAPI.getStatus.mockResolvedValue({
			data: status({ server: { company: null }, me: { as: null } }),
		});
		accountLinkAPI.getBilling.mockResolvedValue({
			data: billing({ card: null, plan: null, invoices: null, total: 0 }),
		});
		renderPage();
		expect(await screen.findByText("None yet")).toBeInTheDocument();
		expectLinks([/^Add payment method/]);
		expect(screen.queryByText(/Renew|Cancelled|End date/)).toBeNull();
		expect(screen.getByText("No invoices yet.")).toBeInTheDocument();
		expect(
			screen.queryByText(/Connected as|null|undefined|NaN|1970/),
		).toBeNull();
	});

	it("handles nulls inside the plan and an invoice", async () => {
		accountLinkAPI.getBilling.mockResolvedValue({
			data: billing({
				plan: { name: "PatchMon Cloud", renews_on: null, cycle: null },
				invoices: [
					invoice({
						issue_date: null,
						due_date: null,
						balance: null,
						currency: "",
					}),
				],
			}),
		});
		renderPage();
		expect(
			await screen.findByText("Cancelled, will not renew"),
		).toBeInTheDocument();
		const rows = await table();
		expect(rows.getAllByText("Not set")).toHaveLength(2);
		expect(rows.getByText("Not available")).toBeInTheDocument();
		expect(screen.queryByText(/null|undefined|NaN|1970/)).toBeNull();
	});

	const cancelled = () =>
		accountLinkAPI.getBilling.mockResolvedValue({
			data: billing({
				plan: { name: "PatchMon Cloud", renews_on: null, cycle: "annual" },
			}),
		});
	const licenceEnds = (term_end) =>
		licenseAPI.getStatus.mockResolvedValue({
			data: { state: "active", licence: { licence_id: "lic_1", term_end } },
		});

	it("shows the renewal date, not the licence's end, while the plan renews", async () => {
		auth.permissions = ["can_manage_billing", "can_manage_license"];
		licenceEnds("2027-06-15T12:00:00Z");
		renderPage();
		expect(
			await screen.findByText(
				shown(`Renews on ${formatBillingDate("2027-03-01")}`),
			),
		).toBeInTheDocument();
		await waitFor(() => expect(licenseAPI.getStatus).toHaveBeenCalled());
		expect(screen.queryByText(/Cancelled|End date/)).toBeNull();
	});

	it("shows a cancelled plan with the licence's end date", async () => {
		auth.permissions = ["can_manage_billing", "can_manage_license"];
		licenceEnds("2027-06-15T12:00:00Z");
		cancelled();
		renderPage();
		expect(
			await screen.findByText(
				shown(`End date: ${formatLicenceDate("2027-06-15T12:00:00Z")}`),
			),
		).toBeInTheDocument();
		expect(screen.getByText("Cancelled, will not renew")).toBeInTheDocument();
		expect(screen.queryByText(/Renews on/)).toBeNull();
	});

	it.each([undefined, null, "", "soon", "0001-01-01T00:00:00Z"])(
		"leaves the end date out when the licence's is %s",
		async (term_end) => {
			auth.permissions = ["can_manage_billing", "can_manage_license"];
			licenceEnds(term_end);
			cancelled();
			renderPage();
			expect(
				await screen.findByText("Cancelled, will not renew"),
			).toBeInTheDocument();
			await waitFor(() => expect(licenseAPI.getStatus).toHaveBeenCalled());
			expect(screen.queryByText(/End date|Invalid|1970|Renews on/)).toBeNull();
		},
	);

	it("leaves the end date out for a user who cannot read the licence", async () => {
		cancelled();
		renderPage();
		expect(
			await screen.findByText("Cancelled, will not renew"),
		).toBeInTheDocument();
		expect(screen.queryByText(/End date/)).toBeNull();
		expect(licenseAPI.getStatus).not.toHaveBeenCalled();
	});

	it("does not call a plan cancelled over a date it cannot read", async () => {
		accountLinkAPI.getBilling.mockResolvedValue({
			data: billing({
				plan: { name: "PatchMon Cloud", renews_on: "soon", cycle: null },
			}),
		});
		renderPage();
		expect(
			await screen.findByText("Renewal date not available"),
		).toBeInTheDocument();
		expect(screen.queryByText(/Cancelled|Invalid/)).toBeNull();
	});

	it("words each invoice status, a part payment, a mixed invoice and an unknown status", async () => {
		accountLinkAPI.getBilling.mockResolvedValue({
			data: billing({
				invoices: [
					invoice({ id: "1", status: "part_paid", balance: 4000 }),
					invoice({ id: "2", status: "paid", balance: 0 }),
					invoice({ id: "3", status: "overdue" }),
					invoice({ id: "4", status: "void", balance: 1 }),
					invoice({ id: "5", mixed: true, balance: null }),
					invoice({ id: "6", status: "on_hold" }),
				],
			}),
		});
		renderPage();
		const rows = await table();
		for (const label of ["Part paid", "Paid", "Overdue", "Void", "On hold"]) {
			expect(rows.getByText(label)).toBeInTheDocument();
		}
		expect(rows.getByText(`${gbp(4000)} left to pay`)).toBeInTheDocument();
		expect(rows.getAllByText(/left to pay/)).toHaveLength(1);
		expect(rows.getByText("Part of a larger invoice")).toBeInTheDocument();
	});

	it("renders portal text as text and adds no links from it", async () => {
		const html = '<img src=x onerror="alert(1)"><a href="https://evil">x</a>';
		accountLinkAPI.getBilling.mockResolvedValue({
			data: billing({
				plan: { name: html, renews_on: null, cycle: "javascript:1" },
				invoices: [invoice({ number: html })],
			}),
		});
		renderPage();
		expect((await screen.findAllByText(html)).length).toBeGreaterThan(1);
		expect(document.querySelector("img")).toBeNull();
		for (const link of screen.getAllByRole("link")) {
			expect(new URL(link.href).origin).toBe(PORTAL);
		}
	});

	it("pages through invoices and keeps the plan when a page fails", async () => {
		accountLinkAPI.getBilling.mockImplementation((page) =>
			page === 1
				? Promise.resolve({ data: billing({ total: 45 }) })
				: Promise.reject(httpError("temporarily_unavailable", 503)),
		);
		renderPage();
		expect(await screen.findByText("Page 1 of 3")).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Previous" })).toBeDisabled();
		fireEvent.click(screen.getByRole("button", { name: "Next" }));
		expect(
			await screen.findByText("Invoices could not be loaded"),
		).toBeInTheDocument();
		expect(screen.getByText("PatchMon Cloud")).toBeInTheDocument();
		expect(accountLinkAPI.getBilling).toHaveBeenLastCalledWith(2);
		accountLinkAPI.getBilling.mockImplementation((page) =>
			Promise.resolve({
				data:
					page === 1
						? billing({ total: 45 })
						: billing({
								page: 2,
								total: 45,
								invoices: [invoice({ id: "2", number: "INV-2" })],
							}),
			}),
		);
		fireEvent.click(screen.getByRole("button", { name: "Try again" }));
		expect((await table()).getByText("INV-2")).toBeInTheDocument();
		fireEvent.click(screen.getByRole("button", { name: "Previous" }));
		expect((await table()).getByText("INV-1042")).toBeInTheDocument();
	});
});

describe("portal slow or down", () => {
	it("dates old figures and looks again only when asked", async () => {
		const as_of = hoursAgo(3);
		accountLinkAPI.getBilling.mockResolvedValue({
			data: billing({ stale: true, as_of }),
		});
		renderPage();
		expect(await screen.findByText(/^As of/)).toHaveTextContent(
			shown(`As of ${formatDate(as_of)}.`),
		);
		expect(screen.getByText("Visa ending 4242")).toBeInTheDocument();
		expect(accountLinkAPI.getBilling).toHaveBeenCalledTimes(1);
		accountLinkAPI.getBilling.mockResolvedValue({ data: billing() });
		fireEvent.click(screen.getByRole("button", { name: "Try again" }));
		await waitFor(() => expect(screen.queryByText(/^As of/)).toBeNull());
		expect(accountLinkAPI.getBilling).toHaveBeenCalledTimes(2);
	});

	// The server's clock, whatever the browser's says.
	const answer = (hoursOld, over) => ({
		data: billing({ as_of: "2026-12-22T00:00:00Z", ...over }),
		headers: {
			date: new Date(
				Date.UTC(2026, 11, 22) + hoursOld * 60 * 60 * 1000,
			).toUTCString(),
		},
	});
	const withBrowserClock = async (hoursOff, run) => {
		vi.useFakeTimers({
			shouldAdvanceTime: true,
			now: Date.UTC(2026, 11, 22) + hoursOff * 60 * 60 * 1000,
		});
		try {
			await run();
		} finally {
			vi.useRealTimers();
		}
	};
	const pass = (minutes) =>
		act(() => vi.advanceTimersByTimeAsync(minutes * 60 * 1000));

	it.each([25, -25])(
		"shows fresh figures when the browser's clock is %i hours out, for 24 hours",
		(hoursOff) =>
			withBrowserClock(hoursOff, async () => {
				accountLinkAPI.getBilling.mockResolvedValue(answer(0));
				renderPage();
				expect(await screen.findByText("Visa ending 4242")).toBeVisible();
				await pass(23 * 60);
				expect(screen.getByText("Visa ending 4242")).toBeVisible();
				await pass(62);
				expect(screen.queryByText("Visa ending 4242")).toBeNull();
			}),
	);

	it.each([0, 25, -25])(
		"gives figures 23 hours old on arrival one more hour, with the browser's clock %i hours out",
		(hoursOff) =>
			withBrowserClock(hoursOff, async () => {
				accountLinkAPI.getBilling.mockResolvedValue(
					answer(23, { stale: true }),
				);
				renderPage();
				expect(await screen.findByText("Visa ending 4242")).toBeVisible();
				await pass(55);
				expect(screen.getByText("Visa ending 4242")).toBeVisible();
				await pass(7);
				expect(screen.queryByText("Visa ending 4242")).toBeNull();
				expect(accountLinkAPI.getBilling).toHaveBeenCalledTimes(1);
			}),
	);

	it("trusts the server when the answer has no Date header", async () => {
		accountLinkAPI.getBilling.mockResolvedValue({
			data: billing({ as_of: "2020-01-01T00:00:00Z" }),
			headers: {},
		});
		renderPage();
		expect(await screen.findByText("Visa ending 4242")).toBeInTheDocument();
	});

	it.each([
		[
			"the server's wait",
			{ "retry-after": "150" },
			/Too many attempts\. Try again in 3 minutes\./,
			149,
			2,
		],
		[
			"a minute when it names none",
			{},
			/Too many attempts\. Try again in (1|less than a) minute\./,
			59,
			2,
		],
	])(
		"holds Try again back for %s after a 429",
		(_name, headers, text, before, after) =>
			withBrowserClock(0, async () => {
				accountLinkAPI.getBilling.mockResolvedValue(answer(3, { stale: true }));
				renderPage();
				const button = await screen.findByRole("button", { name: "Try again" });
				accountLinkAPI.getBilling.mockRejectedValue(
					httpError(null, 429, { error: "x" }, headers),
				);
				fireEvent.click(button);
				expect(await screen.findByText(/^As of/)).toBeInTheDocument();
				await waitFor(() =>
					expect(screen.getByText(/^As of/)).toHaveTextContent(text),
				);
				expect(button).toBeDisabled();
				expect(screen.getByText("Visa ending 4242")).toBeInTheDocument();
				await act(() => vi.advanceTimersByTimeAsync((before - 5) * 1000));
				expect(button).toBeDisabled();
				await act(() => vi.advanceTimersByTimeAsync((after + 5) * 1000));
				expect(button).toBeEnabled();
				expect(screen.getByText(/^As of/)).not.toHaveTextContent("Too many");
				accountLinkAPI.getBilling.mockResolvedValue(answer(0));
				fireEvent.click(button);
				await waitFor(() => expect(screen.queryByText(/^As of/)).toBeNull());
			}),
	);

	it("hides figures more than 24 hours old when they arrive", async () => {
		accountLinkAPI.getBilling.mockResolvedValue(answer(24.1, { stale: true }));
		renderPage();
		expect(
			await screen.findByText("Your billing details could not be loaded"),
		).toBeInTheDocument();
		expect(screen.queryByText("Visa ending 4242")).toBeNull();
		expect(screen.queryByText("INV-1042")).toBeNull();
		expectPortalLinks();
	});

	it("keeps and dates the figures on screen when a refresh fails", async () => {
		const client = renderPage();
		await screen.findByText("PatchMon Cloud");
		accountLinkAPI.getBilling.mockRejectedValue(new Error("Network Error"));
		await client.refetchQueries({
			queryKey: ["license", "account-link", "u1", "billing"],
		});
		expect(await screen.findByText(/^As of/)).toBeInTheDocument();
		expect(screen.getByText("Visa ending 4242")).toBeInTheDocument();
	});

	it.each([
		[httpError("temporarily_unavailable", 503), /cannot be reached/],
		[new Error("timeout"), /cannot be reached/],
		[
			httpError("rate_limited", 429, { retry_after: 240 }),
			/Try again in 4 minutes/,
		],
		[httpError(null, 429, { error: "x" }), /in a few minutes/],
		[
			httpError(null, 429, { message: "x" }, { "retry-after": "20" }),
			/in less than a minute/,
		],
	])(
		"offers a retry when there is nothing to show (%#)",
		async (error, text) => {
			accountLinkAPI.getBilling.mockRejectedValue(error);
			renderPage();
			expect(await screen.findByText(text)).toBeInTheDocument();
			expectPortalLinks();
			accountLinkAPI.getBilling.mockResolvedValue({ data: billing() });
			fireEvent.click(screen.getByRole("button", { name: "Try again" }));
			expect(await screen.findByText("Visa ending 4242")).toBeInTheDocument();
		},
	);

	it.each([
		httpError("temporarily_unavailable", 503),
		httpError("not_found", 404),
		new Error("Network Error"),
	])(
		"falls back to the portal links when the status fails (%#)",
		async (error) => {
			accountLinkAPI.getStatus.mockRejectedValue(error);
			renderPage();
			await settle(accountLinkAPI.getStatus);
			expectOnlyPortalLinks();
			expect(accountLinkAPI.getBilling).not.toHaveBeenCalled();
		},
	);
});

describe("not available", () => {
	it.each([
		"switched_off",
		"no_licence",
		"offline_licence",
		"portal_off",
		"weak_key",
		"needs_https",
		"self_hosted_off",
		"something_new",
	])(
		"%s shows the portal links alone, even for a linked user",
		async (reason) => {
			accountLinkAPI.getStatus.mockResolvedValue({
				data: status({ available: false, reason, me: { can_connect: true } }),
			});
			renderPage();
			await settle(accountLinkAPI.getStatus);
			expectOnlyPortalLinks();
			expect(accountLinkAPI.getBilling).not.toHaveBeenCalled();
		},
	);

	it.each(["portal_off", "weak_key", "no_licence", "offline_licence"])(
		"falls back when billing answers %s",
		async (code) => {
			accountLinkAPI.getBilling.mockRejectedValue(httpError(code, 409));
			renderPage();
			await settle(accountLinkAPI.getBilling);
			expectOnlyPortalLinks();
			expect(accountLinkAPI.getStatus).toHaveBeenCalledTimes(2);
		},
	);

	it("asks nothing on self-hosted", async () => {
		settings.value = { admin_mode: false, client_portal_url: PORTAL };
		renderPage({ state: "active", plan: "pro" });
		await screen.findByRole("link", { name: /^Open portal/ });
		expectOnlyPortalLinks();
		expect(accountLinkAPI.getStatus).not.toHaveBeenCalled();
	});

	it("asks nothing without can_manage_billing", async () => {
		auth.permissions = [];
		renderPage();
		await screen.findByRole("link", { name: /^Open portal/ });
		expect(accountLinkAPI.getStatus).not.toHaveBeenCalled();
	});

	it("asks nothing while billing is with the payment provider", async () => {
		settings.value = { admin_mode: true, billing_portal: false };
		renderPage();
		await screen.findByRole("button", { name: "Manage payment details" });
		expect(accountLinkAPI.getStatus).not.toHaveBeenCalled();
	});
});

describe("link states", () => {
	it("shows no Connect when can_connect is false", async () => {
		accountLinkAPI.getStatus.mockResolvedValue({
			data: status({ me: { status: "none", scopes: [], can_connect: false } }),
		});
		renderPage();
		await settle(accountLinkAPI.getStatus);
		expectOnlyPortalLinks();
	});

	it.each([
		["not linked", { status: "none", as: null, scopes: [] }],
		["linked without billing", { scopes: ["plan"] }],
		["ended", { status: "reconnect", scopes: [] }],
	])("offers Connect only when it can add billing: %s", async (_name, me) => {
		const answer = (missing) => ({
			data: status({ me: { ...me, can_connect: true, missing } }),
		});
		accountLinkAPI.getStatus.mockResolvedValue(answer(["tickets"]));
		const client = renderPage();
		await settle(accountLinkAPI.getStatus);
		expect(screen.queryByRole("button", CONNECT)).toBeNull();
		expectPortalLinks();
		for (const missing of [["billing"], undefined]) {
			accountLinkAPI.getStatus.mockResolvedValue(answer(missing));
			await client.refetchQueries({ queryKey: LICENSE_QUERY_KEY });
			expect(await screen.findByRole("button", CONNECT)).toBeEnabled();
		}
	});

	it("offers Connect next to Add packs on Cloud Free", async () => {
		accountLinkAPI.getStatus.mockResolvedValue({ data: unlinked });
		renderPage({ state: "active", cloud: true, plan: "cloud_free" });
		expect(await screen.findByRole("button", CONNECT)).toBeEnabled();
		expect(screen.getByRole("link", { name: /^Add packs/ })).toBeVisible();
	});

	it("asks for the main contact when linked without billing, and lets them connect again", async () => {
		accountLinkAPI.getStatus.mockResolvedValue({
			data: status({ me: { scopes: ["plan"], can_connect: true } }),
		});
		renderPage();
		expect(
			await screen.findByText("Ask your company's main contact"),
		).toBeInTheDocument();
		expect(screen.getByRole("button", CONNECT)).toBeEnabled();
		expect(accountLinkAPI.getBilling).not.toHaveBeenCalled();
		expectPortalLinks();
	});

	it("hides figures already on screen after billing_role_required", async () => {
		const client = renderPage();
		await screen.findByText("Visa ending 4242");
		accountLinkAPI.getBilling.mockRejectedValue(
			httpError("billing_role_required", 403),
		);
		await client.refetchQueries({
			queryKey: ["license", "account-link", "u1", "billing"],
		});
		expect(
			await screen.findByText("Ask your company's main contact"),
		).toBeInTheDocument();
		expect(screen.queryByText("Visa ending 4242")).toBeNull();
		expect(screen.queryByRole("button", CONNECT)).toBeNull();
	});

	it("offers to connect again when the link has ended", async () => {
		accountLinkAPI.getStatus.mockResolvedValue({
			data: status({
				me: { status: "reconnect", scopes: [], can_connect: true },
			}),
		});
		renderPage();
		expect(await screen.findByText("Connect again")).toBeInTheDocument();
		expect(screen.getByRole("button", CONNECT)).toBeEnabled();
	});

	it("offers to connect again while the server itself is reconnecting", async () => {
		accountLinkAPI.getStatus.mockResolvedValue({
			data: status({
				server: { status: "reconnect" },
				me: { status: "reconnect", scopes: [], can_connect: true },
			}),
		});
		renderPage();
		expect(await screen.findByText("Connect again")).toBeInTheDocument();
		expect(screen.getByRole("button", CONNECT)).toBeEnabled();
		expect(accountLinkAPI.getBilling).not.toHaveBeenCalled();
		expectPortalLinks();
	});

	it("says so when it cannot be connected again yet", async () => {
		accountLinkAPI.getStatus.mockResolvedValue({
			data: status({
				me: { status: "reconnect", scopes: [], can_connect: false },
			}),
		});
		renderPage();
		expect(await screen.findByText(/Try again later/)).toBeInTheDocument();
		expect(screen.queryByRole("button", CONNECT)).toBeNull();
	});

	it("reads the status again when billing says the link has ended", async () => {
		accountLinkAPI.getBilling.mockRejectedValue(httpError("reconnect", 409));
		accountLinkAPI.getStatus
			.mockResolvedValueOnce({ data: status() })
			.mockResolvedValue({
				data: status({
					me: { status: "reconnect", scopes: [], can_connect: true },
				}),
			});
		renderPage();
		expect(await screen.findByRole("button", CONNECT)).toBeEnabled();
		expect(accountLinkAPI.getStatus).toHaveBeenCalledTimes(2);
		expect(accountLinkAPI.getBilling).toHaveBeenCalledTimes(1);
	});

	it("offers Connect after billing answers not_linked", async () => {
		accountLinkAPI.getBilling.mockRejectedValue(httpError("not_linked", 409));
		accountLinkAPI.getStatus
			.mockResolvedValueOnce({ data: status() })
			.mockResolvedValue({ data: unlinked });
		renderPage();
		expect(await screen.findByRole("button", CONNECT)).toBeEnabled();
	});

	it("explains insufficient_scope while the status still lists billing", async () => {
		accountLinkAPI.getBilling.mockRejectedValue(
			httpError("insufficient_scope", 409),
		);
		renderPage();
		expect(
			await screen.findByText("Billing is not part of your connection"),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", CONNECT)).toBeNull();
		expectPortalLinks();
	});

	it("offers Connect after insufficient_scope once the status allows it", async () => {
		accountLinkAPI.getBilling.mockRejectedValue(
			httpError("insufficient_scope", 409),
		);
		accountLinkAPI.getStatus
			.mockResolvedValueOnce({ data: status() })
			.mockResolvedValue({
				data: status({ me: { scopes: ["plan"], can_connect: true } }),
			});
		renderPage();
		expect(await screen.findByRole("button", CONNECT)).toBeEnabled();
		expect(accountLinkAPI.getBilling).toHaveBeenCalledTimes(1);
	});

	it("explains a link without billing that cannot be widened", async () => {
		accountLinkAPI.getStatus.mockResolvedValue({
			data: status({ me: { scopes: ["plan"], can_connect: false } }),
		});
		renderPage();
		expect(
			await screen.findByText("Billing is not part of your connection"),
		).toBeInTheDocument();
		expect(accountLinkAPI.getBilling).not.toHaveBeenCalled();
	});

	it("keeps the main contact message on screen while it asks again", async () => {
		accountLinkAPI.getBilling.mockRejectedValue(
			httpError("billing_role_required", 403),
		);
		const client = renderPage();
		await screen.findByText("Ask your company's main contact");
		let answer;
		accountLinkAPI.getBilling.mockReturnValue(
			new Promise((resolve) => {
				answer = resolve;
			}),
		);
		act(() => {
			client.refetchQueries({ queryKey: ["license", "account-link"] });
		});
		await waitFor(() =>
			expect(accountLinkAPI.getBilling).toHaveBeenCalledTimes(2),
		);
		expect(
			screen.getByText("Ask your company's main contact"),
		).toBeInTheDocument();
		expect(screen.queryByText("Loading your billing details")).toBeNull();
		await act(async () => answer({ data: billing() }));
		expect(await screen.findByText("Visa ending 4242")).toBeInTheDocument();
	});

	it.each(["cloud_paid", "cloud_free"])(
		"leaves the way to the portal open for %s",
		async (plan) => {
			accountLinkAPI.getBilling.mockRejectedValue(
				httpError("access_denied", 403),
			);
			renderPage({ state: "active", cloud: true, plan });
			expect(
				await screen.findByText(
					/did not allow PatchMon to show them. You can still open them in the portal/,
				),
			).toBeInTheDocument();
			expectPortalLinks();
		},
	);

	it("explains a copied server, from the status or from billing", async () => {
		accountLinkAPI.getBilling.mockRejectedValue(httpError("copied", 409));
		renderPage();
		expect(
			await screen.findByText(/copy of another PatchMon server/),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", CONNECT)).toBeNull();
		expectPortalLinks();
	});

	it("explains access_denied", async () => {
		accountLinkAPI.getBilling.mockRejectedValue(
			httpError("access_denied", 403),
		);
		renderPage();
		expect(
			await screen.findByText(/did not allow PatchMon to show them/),
		).toBeInTheDocument();
		expectPortalLinks();
	});

	const asBen = () => {
		accountLinkAPI.getStatus.mockResolvedValue({
			data: status({ me: { as: "ben@example.com" } }),
		});
		accountLinkAPI.getBilling.mockReturnValue(new Promise(() => {}));
	};

	it("never shows one person's figures under another who signed in from another tab", async () => {
		const client = renderPage();
		await screen.findByText("Visa ending 4242");
		asBen();
		await client.refetchQueries({
			queryKey: ["license", "account-link", "u1", "status"],
		});
		await waitFor(() =>
			expect(screen.queryByText("Visa ending 4242")).toBeNull(),
		);
		expect(screen.getByText("Loading your billing details")).toBeVisible();
		expect(screen.queryByText("INV-1042")).toBeNull();
	});

	it("starts afresh when this tab's user changes", async () => {
		const client = renderPage();
		await screen.findByText("Visa ending 4242");
		asBen();
		auth.user = { id: "u2" };
		client.rerenderPage();
		expect(screen.queryByText("Visa ending 4242")).toBeNull();
		await waitFor(() =>
			expect(accountLinkAPI.getStatus).toHaveBeenCalledTimes(2),
		);
	});

	it("drops everything about the person when they sign out", async () => {
		const client = renderPage();
		await screen.findByText("Visa ending 4242");
		client.removeQueries({ queryKey: LICENSE_QUERY_KEY });
		expect(
			client
				.getQueryCache()
				.getAll()
				.filter((q) => q.queryKey.includes("account-link")),
		).toEqual([]);
	});
});

describe("Connect", () => {
	const press = async () => {
		accountLinkAPI.getStatus.mockResolvedValue({ data: unlinked });
		renderPage();
		fireEvent.click(await screen.findByRole("button", CONNECT));
	};

	it("leaves a marker and goes to the portal", async () => {
		const url = `${PORTAL}/patchmon/sign-in?ctx=acme&state=state-1`;
		accountLinkAPI.cloudStart.mockResolvedValue({ data: { url } });
		await press();
		await waitFor(() => expect(assign).toHaveBeenCalledWith(url));
		expect(accountLinkAPI.cloudStart).toHaveBeenCalledWith(
			"/settings/billing",
			null,
		);
		expect(markers()).toHaveLength(1);
		const [[key, value]] = markers();
		expect(key).toBe(`${MARKER}state-1`);
		expect(JSON.parse(value)).toEqual({
			userId: "u1",
			returnPath: "/settings/billing",
			at: expect.any(Number),
		});
	});

	it.each([
		"https://evil.example.invalid/?state=s",
		"http://portal.example.invalid/?state=s",
		"https://portal.example.invalid@evil.example.invalid/?state=s",
		"javascript:alert(1)//?state=s",
		`${PORTAL}/patchmon/sign-in`,
		null,
	])("refuses to follow %s", async (url) => {
		accountLinkAPI.cloudStart.mockResolvedValue({ data: { url } });
		await press();
		expect(await screen.findByRole("alert")).toBeInTheDocument();
		expect(assign).not.toHaveBeenCalled();
		expect(markers()).toEqual([]);
		expectPortalLinks();
	});

	it.each([
		["weak_key", 409, /cannot store the connection safely/],
		["needs_https", 409, /over HTTPS/],
		["no_licence", 409, /no licence yet/],
		["offline_licence", 409, /offline licence/],
		["portal_off", 409, /not available here/],
		["not_found", 404, /not available here/],
		["copied", 409, /copy of another PatchMon server/],
		["session_ended", 401, /session has ended/],
		["temporarily_unavailable", 503, /cannot be reached/],
		[null, 403, /not allowed/],
	])("explains %s (%i)", async (code, http, text) => {
		accountLinkAPI.cloudStart.mockRejectedValue(httpError(code, http));
		await press();
		expect(await screen.findByRole("alert")).toHaveTextContent(text);
		expect(screen.getByRole("button", CONNECT)).toBeEnabled();
		expectPortalLinks();
	});

	it("explains the per-user limit from its header", async () => {
		accountLinkAPI.cloudStart.mockRejectedValue(
			httpError(null, 429, { message: "x" }, { "retry-after": "61" }),
		);
		await press();
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"Try again in 2 minutes",
		);
	});

	it("links to the main address", async () => {
		accountLinkAPI.cloudStart.mockRejectedValue(
			httpError("use_primary_host", 409, {
				address: "https://acme.cloud.example.invalid",
			}),
		);
		await press();
		expect(
			await screen.findByRole("link", {
				name: "https://acme.cloud.example.invalid",
			}),
		).toHaveAttribute(
			"href",
			"https://acme.cloud.example.invalid/settings/billing",
		);
	});

	it.each(["javascript:alert(1)", "http://acme.example.invalid", undefined])(
		"never links to the main address %s",
		async (address) => {
			accountLinkAPI.cloudStart.mockRejectedValue(
				httpError("use_primary_host", 409, { address }),
			);
			await press();
			const alert = await screen.findByRole("alert");
			expect(alert).toHaveTextContent("main address");
			expect(within(alert).queryByRole("link")).toBeNull();
		},
	);
});

describe("this browser", () => {
	const MAIN = "https://acme.cloud.example.invalid";
	const PROVE = { name: "Continue to the portal" };
	const unproven = (me) =>
		status({
			me: { browser: "unknown", as: null, scopes: [], ...me },
		});
	const refuse = (code) =>
		accountLinkAPI.getBilling.mockRejectedValue(httpError(code, 403));
	const personal = /ana@example|Visa|4242|INV-1042|Example Ltd/;
	const stored = (client) =>
		client
			.getQueryCache()
			.getAll()
			.filter(({ queryKey }) => queryKey[3] === "billing")
			.map(({ state }) => state.data)
			.filter(Boolean);

	it.each([
		["unknown", { browser: "unknown" }],
		["not named", { browser: undefined }],
		["not one PatchMon knows", { browser: "soon" }],
	])(
		"asks for the portal when it is %s, and reads no billing",
		async (_n, me) => {
			accountLinkAPI.getStatus.mockResolvedValue({ data: unproven(me) });
			renderPage();
			expect(
				await screen.findByRole("heading", { name: "Show that it's you" }),
			).toBeInTheDocument();
			expect(
				screen.getByText(
					"You're signed in to PatchMon. Your billing needs one more step in this browser: continue to the PatchMon portal, and you come straight back to this page. PatchMon then remembers this browser for 180 days. On a shared computer, use a private window.",
				),
			).toBeInTheDocument();
			expect(
				screen.getByRole("heading", { name: "Show that it's you" }),
			).not.toHaveFocus();
			expect(screen.getAllByRole("button")).toEqual([
				screen.getByRole("button", PROVE),
			]);
			expect(accountLinkAPI.getBilling).not.toHaveBeenCalled();
			expectPortalLinks();
		},
	);

	it.each([
		["unknown", "https://acme.cloud.example.invalid"],
		["other_address", MAIN],
	])(
		"offers nothing for %s while billing is switched off",
		async (browser, main_url) => {
			accountLinkAPI.getStatus.mockResolvedValue({
				data: unproven({ browser, main_url, available: ["tickets"] }),
			});
			renderPage();
			await settle(accountLinkAPI.getStatus);
			expectOnlyPortalLinks();
		},
	);

	it("says so when a refusal here stops a ticket on its way", async () => {
		const client = renderPage();
		await screen.findByText("Visa ending 4242");
		const onAway = vi.fn();
		sendDraft("d", {
			content: { subject: "Agent stops", files: [] },
			userId: "u1",
			confirmOwner: async () => true,
			send: (_form, { signal }) =>
				new Promise((_resolve, reject) => {
					signal.addEventListener("abort", () => reject(new Error("canceled")));
				}),
			onAway,
		});
		await waitFor(() => expect(readDraft("d").attempt).toBeTruthy());
		refuse("browser_unknown");
		await act(() =>
			client.refetchQueries({
				queryKey: ["license", "account-link", "u1", "billing"],
			}),
		);
		await waitFor(() => expect(onAway).toHaveBeenCalledWith(true));
		expect(readDraft("d").content.subject).toBe("Agent stops");
		clearTicketDrafts();
	});

	it("starts Connect and comes back to Billing", async () => {
		const url = `${PORTAL}/patchmon/sign-in?ctx=acme&state=state-1`;
		accountLinkAPI.getStatus.mockResolvedValue({ data: unproven() });
		accountLinkAPI.cloudStart.mockResolvedValue({ data: { url } });
		renderPage();
		fireEvent.click(await screen.findByRole("button", PROVE));
		await waitFor(() => expect(assign).toHaveBeenCalledWith(url));
		expect(accountLinkAPI.cloudStart).toHaveBeenCalledWith(
			"/settings/billing",
			null,
		);
	});

	it("shows nothing personal while the status is not known", async () => {
		accountLinkAPI.getStatus.mockReturnValue(new Promise(() => {}));
		renderPage();
		await settle(accountLinkAPI.getStatus);
		expectOnlyPortalLinks();
		expect(accountLinkAPI.getBilling).not.toHaveBeenCalled();
	});

	it("leads to the same page at the main address", async () => {
		accountLinkAPI.getStatus.mockResolvedValue({
			data: unproven({ browser: "other_address", main_url: MAIN }),
		});
		renderPage();
		expect(
			await screen.findByText(
				"Your billing opens only at this workspace's main address, acme.cloud.example.invalid. You may have to sign in there.",
			),
		).toBeInTheDocument();
		expect(
			screen.getByRole("link", { name: /^Open Billing there/ }),
		).toHaveAttribute("href", `${MAIN}/settings/billing`);
		expect(screen.queryByRole("button")).toBeNull();
		expectPortalLinks();
	});

	it.each([
		"http://acme.cloud.example.invalid",
		"javascript:alert(1)",
		"https://user:pass@acme.cloud.example.invalid",
		"https://acme.cloud.example.invalid/elsewhere",
		"https://acme.cloud.example.invalid?next=1",
		undefined,
	])("never links to the main address %s", async (main_url) => {
		accountLinkAPI.getStatus.mockResolvedValue({
			data: unproven({ browser: "other_address", main_url }),
		});
		renderPage();
		expect(
			await screen.findByText(
				"Your billing opens only at this workspace's main address. You may have to sign in there.",
			),
		).toBeInTheDocument();
		expect(screen.queryByRole("link", { name: /there/ })).toBeNull();
	});

	it.each([
		["browser_unknown", { browser: "unknown" }, "Show that it's you"],
		[
			"other_address",
			{ browser: "other_address", main_url: MAIN },
			"See your billing at the main address",
		],
	])("drops the figures after a 403 %s", async (code, me, title) => {
		const client = renderPage();
		await screen.findByText("Visa ending 4242");
		refuse(code);
		accountLinkAPI.getStatus.mockResolvedValue({ data: unproven(me) });
		await act(() =>
			client.refetchQueries({
				queryKey: ["license", "account-link", "u1", "billing"],
			}),
		);
		const heading = await screen.findByRole("heading", { name: title });
		await waitFor(() => expect(heading).toHaveFocus());
		expect(document.body.textContent).not.toMatch(personal);
		await waitFor(() => expect(stored(client)).toEqual([]));
		if (me.main_url) {
			expect(
				await screen.findByRole("link", { name: /^Open Billing there/ }),
			).toBeInTheDocument();
		}
	});

	it("drops the figures when only the status says so", async () => {
		const client = renderPage();
		await screen.findByText("Visa ending 4242");
		accountLinkAPI.getStatus.mockResolvedValue({ data: unproven() });
		await act(() =>
			client.refetchQueries({
				queryKey: ["license", "account-link", "u1", "status"],
			}),
		);
		expect(await screen.findByRole("button", PROVE)).toBeInTheDocument();
		expect(document.body.textContent).not.toMatch(personal);
		expect(stored(client)).toEqual([]);
	});

	it("takes the figures out of the page the moment it is left", async () => {
		renderPage();
		await screen.findByText("Visa ending 4242");
		window.dispatchEvent(new Event("pagehide"));
		expect(document.body.textContent).not.toMatch(personal);
		expectLinks([]);
		act(() => {
			window.dispatchEvent(new Event("pageshow"));
		});
		expect(await screen.findByText("Visa ending 4242")).toBeInTheDocument();
	});

	it("does not ask in a loop when the status contradicts the refusal", async () => {
		refuse("browser_unknown");
		renderPage();
		expect(await screen.findByRole("button", PROVE)).toBeInTheDocument();
		await act(() => new Promise((r) => setTimeout(r, 200)));
		expect(accountLinkAPI.getBilling).toHaveBeenCalledTimes(1);
		expect(accountLinkAPI.getStatus).toHaveBeenCalledTimes(2);
		expect(screen.getByRole("button", PROVE)).toBeInTheDocument();
	});

	it("shows the billing once another tab has settled it", async () => {
		accountLinkAPI.getStatus.mockResolvedValue({ data: unproven() });
		renderPage();
		await screen.findByRole("button", PROVE);
		accountLinkAPI.getStatus.mockResolvedValue({ data: status() });
		act(() => {
			focusManager.setFocused(false);
			focusManager.setFocused(true);
		});
		expect(await screen.findByText("Visa ending 4242")).toBeInTheDocument();
		focusManager.setFocused(undefined);
	});

	it("keeps the usual Connect for somebody who never connected", async () => {
		accountLinkAPI.getStatus.mockResolvedValue({ data: unlinked });
		renderPage();
		expect(await screen.findByRole("button", CONNECT)).toBeInTheDocument();
		expect(screen.queryByText("Show that it's you")).toBeNull();
	});
});

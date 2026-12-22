import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const auth = vi.hoisted(() => ({ permissions: [] }));
const settings = vi.hoisted(() => ({ value: {} }));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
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
import { accountLinkAPI, formatDate, licenseAPI } from "../../utils/api";
import { LICENSE_QUERY_KEY } from "../../utils/license";

const PORTAL = "https://portal.example.invalid";
const MARKER = "account_link_started";
const CONNECT = { name: "Connect" };

const status = ({ me, server, ...rest } = {}) => ({
	available: true,
	reason: null,
	deployment: "cloud",
	server: { status: "active", company: "Example Ltd", ...server },
	me: {
		status: "linked",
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
	as_of: "2026-12-22T14:05:00Z",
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
	render(
		<QueryClientProvider client={client}>
			<MemoryRouter>
				<SettingsBilling />
			</MemoryRouter>
		</QueryClientProvider>,
	);
	return client;
};

const expectPartA = () => {
	expect(screen.getByRole("link", { name: /^Open in portal/ })).toHaveAttribute(
		"href",
		PORTAL,
	);
	for (const name of [/^Payment methods/, /^Invoices/]) {
		expect(screen.getByRole("link", { name })).toBeInTheDocument();
	}
};
const expectOnlyPartA = () => {
	expectPartA();
	expect(screen.queryByRole("button")).toBeNull();
	expect(screen.queryByRole("heading")).toBeNull();
	expect(screen.queryByRole("alert")).toBeNull();
};

const settle = async (mock) => {
	await waitFor(() => expect(mock).toHaveBeenCalled());
	await screen.findByRole("link", { name: /^Open in portal/ });
	await new Promise((r) => setTimeout(r, 20));
};

const originalLocation = window.location;
const assign = vi.fn();

beforeEach(() => {
	vi.resetAllMocks();
	sessionStorage.clear();
	auth.permissions = ["can_manage_billing"];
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
	it("shows the plan, the card, the invoices and the portal buttons", async () => {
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
		expect(rows.getByText("£120.00")).toBeInTheDocument();
		expect(rows.getByText("Issued")).toHaveClass("badge-primary");
		expect(screen.queryByText(/As of/)).toBeNull();
		expect(screen.queryByRole("button", CONNECT)).toBeNull();
		expectPartA();
	});

	it("shows Direct Debit, with and without a card", async () => {
		accountLinkAPI.getBilling.mockResolvedValue({
			data: billing({ card: null, direct_debit: true }),
		});
		renderPage();
		expect(await screen.findByText("Direct Debit")).toBeInTheDocument();
	});

	it("handles every null", async () => {
		accountLinkAPI.getStatus.mockResolvedValue({
			data: status({ server: { company: null }, me: { as: null } }),
		});
		accountLinkAPI.getBilling.mockResolvedValue({
			data: billing({ card: null, plan: null, invoices: null, total: 0 }),
		});
		renderPage();
		expect(await screen.findByText("No paid plan")).toBeInTheDocument();
		expect(screen.getByText("None on file")).toBeInTheDocument();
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
		expect(await screen.findByText("Renews on")).toBeInTheDocument();
		await waitFor(() => expect(licenseAPI.getStatus).toHaveBeenCalled());
		expect(screen.getByText("1 Mar 2027")).toBeInTheDocument();
		expect(screen.queryByText(/Cancelled|End date/)).toBeNull();
	});

	it("shows a cancelled plan with the licence's end date", async () => {
		auth.permissions = ["can_manage_billing", "can_manage_license"];
		licenceEnds("2027-06-15T12:00:00Z");
		cancelled();
		renderPage();
		expect(
			await screen.findByText("End date: 15 Jun 2027"),
		).toBeInTheDocument();
		expect(screen.getByText("Cancelled, will not renew")).toBeInTheDocument();
		expect(screen.queryByText("Renews on")).toBeNull();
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
			await screen.findByRole("link", { name: /^Invoices/ });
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
		expect(await screen.findByText("Not available")).toBeInTheDocument();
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
		expect(rows.getByText("£40.00 left to pay")).toBeInTheDocument();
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
		accountLinkAPI.getBilling.mockResolvedValue({
			data: billing({
				page: 2,
				total: 45,
				invoices: [invoice({ id: "2", number: "INV-2" })],
			}),
		});
		fireEvent.click(screen.getByRole("button", { name: "Try again" }));
		expect((await table()).getByText("INV-2")).toBeInTheDocument();
		fireEvent.click(screen.getByRole("button", { name: "Previous" }));
		expect((await table()).getByText("INV-1042")).toBeInTheDocument();
	});
});

describe("portal slow or down", () => {
	it("dates old figures", async () => {
		accountLinkAPI.getBilling.mockResolvedValue({
			data: billing({ stale: true }),
		});
		renderPage();
		expect(await screen.findByText(/^As of/)).toHaveTextContent(
			`As of ${formatDate("2026-12-22T14:05:00Z")}.`,
		);
		expect(screen.getByText("Visa ending 4242")).toBeInTheDocument();
	});

	it("keeps and dates the figures on screen when a refresh fails", async () => {
		const client = renderPage();
		await screen.findByText("PatchMon Cloud");
		accountLinkAPI.getBilling.mockRejectedValue(new Error("Network Error"));
		await client.refetchQueries({
			queryKey: ["license", "account-link", "billing"],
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
			expectPartA();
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
		"falls back to the portal buttons when the status fails (%#)",
		async (error) => {
			accountLinkAPI.getStatus.mockRejectedValue(error);
			renderPage();
			await settle(accountLinkAPI.getStatus);
			expectOnlyPartA();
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
		"%s shows the portal buttons alone, even for a linked user",
		async (reason) => {
			accountLinkAPI.getStatus.mockResolvedValue({
				data: status({ available: false, reason, me: { can_connect: true } }),
			});
			renderPage();
			await settle(accountLinkAPI.getStatus);
			expectOnlyPartA();
			expect(accountLinkAPI.getBilling).not.toHaveBeenCalled();
		},
	);

	it.each(["portal_off", "weak_key", "no_licence", "offline_licence"])(
		"falls back when billing answers %s",
		async (code) => {
			accountLinkAPI.getBilling.mockRejectedValue(httpError(code, 409));
			renderPage();
			await settle(accountLinkAPI.getBilling);
			expectOnlyPartA();
			expect(accountLinkAPI.getStatus).toHaveBeenCalledTimes(2);
		},
	);

	it("asks nothing on self-hosted", async () => {
		settings.value = { admin_mode: false, client_portal_url: PORTAL };
		renderPage({ state: "active", plan: "pro" });
		await screen.findByRole("link", { name: /^Open in portal/ });
		expectOnlyPartA();
		expect(accountLinkAPI.getStatus).not.toHaveBeenCalled();
	});

	it("asks nothing without can_manage_billing", async () => {
		auth.permissions = [];
		renderPage();
		await screen.findByRole("link", { name: /^Open in portal/ });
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
		expectOnlyPartA();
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
		expectPartA();
	});

	it("hides figures already on screen after billing_role_required", async () => {
		const client = renderPage();
		await screen.findByText("Visa ending 4242");
		accountLinkAPI.getBilling.mockRejectedValue(
			httpError("billing_role_required", 403),
		);
		await client.refetchQueries({
			queryKey: ["license", "account-link", "billing"],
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

	it.each(["not_linked", "insufficient_scope"])(
		"offers Connect after billing answers %s",
		async (code) => {
			accountLinkAPI.getBilling.mockRejectedValue(httpError(code, 409));
			accountLinkAPI.getStatus
				.mockResolvedValueOnce({ data: status() })
				.mockResolvedValue({ data: unlinked });
			renderPage();
			expect(await screen.findByRole("button", CONNECT)).toBeEnabled();
		},
	);

	it("explains a copied server, from the status or from billing", async () => {
		accountLinkAPI.getBilling.mockRejectedValue(httpError("copied", 409));
		renderPage();
		expect(
			await screen.findByText(/copy of another PatchMon server/),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", CONNECT)).toBeNull();
		expectPartA();
	});

	it("explains access_denied", async () => {
		accountLinkAPI.getBilling.mockRejectedValue(
			httpError("access_denied", 403),
		);
		renderPage();
		expect(
			await screen.findByText(/did not allow PatchMon to show them/),
		).toBeInTheDocument();
		expectPartA();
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
		expect(JSON.parse(sessionStorage.getItem(MARKER))).toEqual({
			state: "state-1",
			returnPath: "/settings/billing",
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
		expect(sessionStorage.getItem(MARKER)).toBeNull();
		expectPartA();
	});

	it.each([
		["weak_key", 409, /encryption key is too weak/],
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
		expectPartA();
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

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	cleanup,
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const auth = vi.hoisted(() => ({ permissions: [], user: { id: "u1" } }));
const settings = vi.hoisted(() => ({ value: {} }));

const userChanged = vi.hoisted(() => vi.fn());

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: auth.user,
		hasPermission: (p) => auth.permissions.includes(p),
		userChanged,
		tenant: { host: "a.example.test" },
	}),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: settings.value }),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => null,
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));
vi.mock("../../components/CommunityLinks", () => ({
	useCommunityLinks: () => ({ links: [] }),
}));
vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));
vi.mock("../../utils/api", async (orig) => ({
	...(await orig()),
	licenseAPI: {
		getEntitlements: vi.fn(),
		getStatus: vi.fn(),
		getSupport: vi.fn(),
	},
	accountLinkAPI: {
		getStatus: vi.fn(),
		getBilling: vi.fn(),
		portalLink: vi.fn(),
	},
	supportTicketsAPI: { getCover: vi.fn(), list: vi.fn(), get: vi.fn() },
}));

import SettingsBilling from "../../pages/settings/SettingsBilling";
import SettingsLicence from "../../pages/settings/SettingsLicence";
import SettingsSupport from "../../pages/settings/SettingsSupport";
import { accountLinkAPI, licenseAPI, supportTicketsAPI } from "../../utils/api";
import ticketAnswer from "../fixtures/account-link/ticket.response.json";
import listAnswer from "../fixtures/account-link/tickets.response.json";
import known from "../fixtures/browser-proof/status-known.json";
import linkOff from "../fixtures/browser-proof/status-link-off.json";
import otherAddress from "../fixtures/browser-proof/status-other-address.json";
import unknown from "../fixtures/browser-proof/status-unknown.json";
import joinedByCode from "../fixtures/first-ticket/status-linked.json";
import notJoined from "../fixtures/first-ticket/status-none.json";
import refusal from "../fixtures/portal-links/error-insufficient-scope.json";
import answer from "../fixtures/portal-links/portal-link.json";
import status from "../fixtures/portal-links/status.json";
import { blankTab } from "../portalTab";

const PORTAL = "https://portal.example.com";
const go = (screen) =>
	`${PORTAL}/patchmon/go/${screen}?workspace=a.example.test`;
const REFERENCE = ticketAnswer.ticket.reference;
const NOW = "2026-12-22T14:05:00Z";
const ok = (data) => ({ data, headers: { date: NOW } });

const invoice = {
	id: "1042",
	number: "INV-1042",
	status: "issued",
	issue_date: "2026-12-01",
	due_date: "2026-12-31",
	currency: "GBP",
	amount: 12000,
	mixed: false,
	balance: 12000,
};
const billing = {
	card: null,
	direct_debit: false,
	plan: { name: "PatchMon Cloud", renews_on: "2027-03-01", cycle: "annual" },
	invoices: [invoice, { ...invoice, id: "x/1", number: "INV-ODD" }],
	page: 1,
	per_page: 20,
	total: 2,
	as_of: NOW,
	stale: false,
};

let tabs;
let client;
const show = (
	Page,
	{ plan = "cloud_paid", cloud = true, search = "", state = "active" } = {},
) => {
	licenseAPI.getEntitlements.mockResolvedValue({
		data: { state, cloud, plan },
	});
	if (plan === "cloud_free") {
		accountLinkAPI.getBilling.mockResolvedValue(ok({ ...billing, plan: null }));
	}
	client = new QueryClient();
	return render(
		<QueryClientProvider client={client}>
			<MemoryRouter initialEntries={[`/${search}`]}>
				<Page />
			</MemoryRouter>
		</QueryClientProvider>,
	);
};
const link = (name) => screen.findByRole("link", { name });
const settled = () => new Promise((resolve) => setTimeout(resolve, 30));
const paymentLink = async () => {
	await screen.findByRole("link", { name: /payment method/i });
	await settled();
	return link(/^(Add payment method|Payment methods)/);
};

// fireEvent.click returns false when the page took the click over from the link.
const click = async (element, init) => {
	await settled();
	return fireEvent.click(element, init);
};
const wentTo = async (tab = 0) => {
	await waitFor(() => expect(tabs[tab]?.went).toHaveLength(1));
	return tabs[tab].went[0].href;
};

beforeEach(() => {
	vi.clearAllMocks();
	tabs = [];
	auth.permissions = ["can_manage_billing", "can_use_support"];
	settings.value = {
		admin_mode: true,
		billing_portal: true,
		client_portal_url: PORTAL,
		portal_links: true,
	};
	vi.spyOn(window, "open").mockImplementation(() => {
		tabs.push(blankTab());
		return tabs.at(-1);
	});
	licenseAPI.getStatus.mockResolvedValue({ data: {} });
	licenseAPI.getSupport.mockResolvedValue({
		data: { support_tier: "community" },
	});
	accountLinkAPI.getStatus.mockResolvedValue({ data: status });
	accountLinkAPI.getBilling.mockResolvedValue(ok(billing));
	accountLinkAPI.portalLink.mockResolvedValue({ data: answer });
	supportTicketsAPI.getCover.mockResolvedValue(
		ok({ ...listAnswer.support, unknown: false, as_of: NOW, stale: false }),
	);
	supportTicketsAPI.list.mockResolvedValue(
		ok({ ...listAnswer, as_of: NOW, stale: false }),
	);
	supportTicketsAPI.get.mockResolvedValue(ok(ticketAnswer));
});
afterEach(() => vi.restoreAllMocks());

const asked = () =>
	accountLinkAPI.portalLink.mock.calls.map(([screen, reference]) => [
		screen,
		reference,
	]);

describe("signed-in links", () => {
	it.each([
		[
			"Add payment method",
			SettingsBilling,
			{},
			/^Add payment method/,
			"payment_methods",
		],
		["Invoices", SettingsBilling, {}, /^View invoices/, "invoices"],
		["Change plan", SettingsBilling, {}, /^Change plan/, "add_packs"],
		[
			"Add packs on Billing",
			SettingsBilling,
			{ plan: "cloud_free" },
			/^Add packs/,
			"add_packs",
		],
		[
			"Add packs on Licence",
			SettingsLicence,
			{ plan: "cloud_free" },
			/^Add packs/,
			"add_packs",
		],
	])("%s", async (_, Page, options, name, portalScreen) => {
		show(Page, options);
		const button = await link(name);
		expect(await click(button)).toBe(false);
		expect(await wentTo()).toBe(answer.url);
		expect(asked()).toEqual([[portalScreen, undefined]]);
	});

	it("opens one invoice, and offers none without a usable number", async () => {
		show(SettingsBilling);
		const rows = within(await screen.findByRole("table"));
		const links = await rows.findAllByRole("link");
		expect(links).toHaveLength(1);
		expect(links[0]).toHaveAccessibleName(
			"Open in portal for invoice INV-1042 (opens in a new tab)",
		);
		expect(links[0]).toHaveAttribute("href", go("invoices"));
		await click(links[0]);
		await wentTo();
		expect(asked()).toEqual([["invoice", "1042"]]);
	});

	it("opens one ticket", async () => {
		show(SettingsSupport, {
			plan: "cloud_free",
			search: `?ticket=${REFERENCE}`,
		});
		await screen.findByRole("textbox", { name: "Reply" });
		const buttons = await screen.findAllByRole("link", {
			name: /^Open in portal/,
		});
		expect(buttons).toHaveLength(1);
		await click(buttons[0]);
		await wentTo();
		expect(asked()).toEqual([["ticket", REFERENCE]]);
	});

	it("opens the request form when tickets are not shown here", async () => {
		accountLinkAPI.getStatus.mockResolvedValue({
			data: {
				...status,
				me: { ...status.me, scopes: ["plan", "billing", "portal_link"] },
			},
		});
		show(SettingsSupport, { plan: "cloud_free" });
		await click(await link(/^Raise a request/));
		await wentTo();
		expect(asked()).toEqual([["raise_request", undefined]]);
	});

	it("asks only on a click, and again for every click", async () => {
		show(SettingsBilling);
		const button = await paymentLink();
		fireEvent.mouseOver(button);
		fireEvent.focus(button);
		await settled();
		expect(accountLinkAPI.portalLink).not.toHaveBeenCalled();
		await click(button);
		await click(button);
		await wentTo(1);
		expect(accountLinkAPI.portalLink).toHaveBeenCalledTimes(2);
	});

	it("keeps the address out of the page, the cache, storage and history", async () => {
		const before = window.history.length;
		const { container } = show(SettingsBilling);
		await click(await paymentLink());
		await wentTo();
		const cached = JSON.stringify([
			client
				.getQueryCache()
				.getAll()
				.map((q) => q.state),
			client
				.getMutationCache()
				.getAll()
				.map((m) => m.state),
		]);
		for (const text of [
			container.innerHTML,
			cached,
			JSON.stringify(sessionStorage),
			JSON.stringify(localStorage.setItem.mock?.calls ?? []),
			window.location.href,
		]) {
			expect(text).not.toContain("pmlo1_");
		}
		expect(window.history.length).toBe(before);
	});

	it("leaves other kinds of click to the browser", async () => {
		show(SettingsBilling);
		const button = await paymentLink();
		for (const init of [
			{ metaKey: true },
			{ ctrlKey: true },
			{ shiftKey: true },
			{ altKey: true },
			{ button: 1 },
		]) {
			expect(await click(button, init)).toBe(true);
		}
		expect(window.open).not.toHaveBeenCalled();
	});
});

describe("when it cannot be used", () => {
	it("follows the plain link when the browser blocks the tab", async () => {
		window.open.mockReturnValue(null);
		show(SettingsBilling);
		const button = await paymentLink();
		expect(await click(button)).toBe(true);
		expect(button).toHaveAttribute("href", go("payment-methods"));
		expect(accountLinkAPI.portalLink).not.toHaveBeenCalled();
	});

	it("sends the tab to the plain page after a refusal, and looks at the link again", async () => {
		accountLinkAPI.portalLink.mockRejectedValue(
			Object.assign(new Error("409"), {
				response: { status: 409, data: refusal, headers: {} },
			}),
		);
		show(SettingsBilling);
		const button = await paymentLink();
		await settled();
		accountLinkAPI.getStatus.mockResolvedValue({ data: known });
		await click(button);
		expect(await wentTo()).toBe(go("payment-methods"));
		await waitFor(() =>
			expect(accountLinkAPI.getStatus).toHaveBeenCalledTimes(2),
		);
		await waitFor(() =>
			expect(screen.queryByRole("link", { name: /invoice INV/ })).toBeNull(),
		);
		expect(await click(button)).toBe(true);
	});

	it.each([
		["linked before portal links", known],
		["an unknown browser", unknown],
		["the customer's own domain", otherAddress],
		["the link switched off", linkOff],
		["joined with an emailed code", joinedByCode],
	])("shows the plain links only: %s", async (_, data) => {
		accountLinkAPI.getStatus.mockResolvedValue({ data });
		show(SettingsBilling);
		const button = await paymentLink();
		expect(await click(button)).toBe(true);
		expect(button).toHaveAttribute("href", go("payment-methods"));
		expect(screen.queryByRole("link", { name: /invoice INV/ })).toBeNull();
		expect(window.open).not.toHaveBeenCalled();
	});

	it("shows no button of its own on a ticket", async () => {
		accountLinkAPI.getStatus.mockResolvedValue({ data: known });
		show(SettingsSupport, {
			plan: "cloud_free",
			search: `?ticket=${REFERENCE}`,
		});
		await screen.findByRole("textbox", { name: "Reply" });
		await settled();
		expect(screen.queryByRole("link", { name: /^Open in portal/ })).toBeNull();
		expect(screen.getByRole("link", { name: /^Open portal/ })).toBeVisible();
	});

	it.each([
		["the list", ""],
		["a ticket", `?ticket=${REFERENCE}`],
	])(
		"keeps %s plain for somebody who joined with a code",
		async (_, search) => {
			accountLinkAPI.getStatus.mockResolvedValue({ data: joinedByCode });
			show(SettingsSupport, { plan: "cloud_free", search });
			await screen.findByText(
				search ? "The agent on web01 is offline." : "Your tickets",
			);
			const links = await portalLinks();
			expect(Object.keys(links).length).toBeGreaterThan(0);
			expect(new Set(Object.values(links))).toEqual(new Set(["plain"]));
			expect(window.open).not.toHaveBeenCalled();
		},
	);

	it("keeps the buttons plain while somebody is joining with a code", async () => {
		accountLinkAPI.getStatus.mockResolvedValue({ data: notJoined });
		show(SettingsSupport, { plan: "cloud_free" });
		expect(await click(await link(/^Raise a request/))).toBe(true);
		expect(window.open).not.toHaveBeenCalled();
	});

	it("needs the permission behind the page it opens", async () => {
		auth.permissions = ["can_manage_license", "can_use_support"];
		supportTicketsAPI.getCover.mockResolvedValue(
			ok({
				...listAnswer.support,
				unknown: false,
				used: 9,
				over: 3,
				as_of: NOW,
				stale: false,
			}),
		);
		show(SettingsSupport, { plan: "cloud_free" });
		const plans = await link(/^See support plans/);
		expect(await click(plans)).toBe(true);
		expect(plans).toHaveAttribute("href", go("support-plans"));
		expect(window.open).not.toHaveBeenCalled();
	});

	it("looks for nobody when it is switched off", async () => {
		delete settings.value.portal_links;
		auth.permissions = ["can_manage_billing"];
		show(SettingsLicence, { plan: "cloud_free" });
		expect(await click(await link(/^Add packs/))).toBe(true);
		expect(accountLinkAPI.getStatus).not.toHaveBeenCalled();
		cleanup();
		show(SettingsBilling);
		const button = await paymentLink();
		expect(await click(button)).toBe(true);
		expect(screen.queryByRole("link", { name: /invoice INV/ })).toBeNull();
		expect(window.open).not.toHaveBeenCalled();
	});

	it("follows the plain link when the blocked tab comes back closed", async () => {
		window.open.mockReturnValue({ ...blankTab(), closed: true });
		show(SettingsBilling);
		expect(await click(await paymentLink())).toBe(true);
		expect(accountLinkAPI.portalLink).not.toHaveBeenCalled();
	});

	it("goes to the plain page and reads the user again when somebody else has signed in", async () => {
		accountLinkAPI.portalLink.mockRejectedValue(
			Object.assign(new Error("409"), {
				response: { status: 409, data: { code: "user_changed" }, headers: {} },
			}),
		);
		show(SettingsBilling);
		await click(await paymentLink());
		expect(await wentTo()).toBe(go("payment-methods"));
		expect(accountLinkAPI.portalLink.mock.calls[0][2]).toMatchObject({
			expectedUser: "u1",
		});
		expect(userChanged).toHaveBeenCalled();
	});

	it("asks nothing on a self-hosted server", async () => {
		settings.value = { client_portal_url: PORTAL, portal_links: true };
		show(SettingsBilling, { cloud: false, plan: "pro" });
		expect(await click(await paymentLink())).toBe(true);
		expect(accountLinkAPI.getStatus).not.toHaveBeenCalled();
		expect(window.open).not.toHaveBeenCalled();
	});
});

// Every link to the portal on the page, with the screen it opens signed in, or "plain".
const portalLinks = async () => {
	await settled();
	const found = {};
	for (const anchor of screen.queryAllByRole("link")) {
		if (!anchor.href.startsWith(PORTAL)) continue;
		accountLinkAPI.portalLink.mockClear();
		const name = anchor.textContent.replace(/\s*\(opens in a new tab\)$/, "");
		found[name] = fireEvent.click(anchor)
			? "plain"
			: accountLinkAPI.portalLink.mock.calls[0]
					.slice(0, 2)
					.filter(Boolean)
					.join(" ");
	}
	return found;
};

const BILL = "can_manage_billing";
const HELP = "can_use_support";
const LICENCE = "can_manage_license";
const TICKET = `?ticket=${REFERENCE}`;
const managed = {
	state: "active",
	managed: true,
	actions: {},
	modules: [],
	seats: { max_hosts: 10 },
	licence: { plan: "cloud_free", licence_id: "l1" },
};
const suspended = {
	...managed,
	refused_renewal: { reason: "suspended", features_active: true },
};
const noBillingRole = { scopes: ["plan", "tickets", "portal_link"] };
const noTickets = { scopes: ["plan", "billing", "portal_link"] };

describe("every portal button, by plan and permission", () => {
	const paidBilling = {
		"Open portal": "plain",
		"Change plan": "add_packs",
		"Add payment method": "payment_methods",
		"View invoices in portal": "invoices",
		"Open in portal for invoice INV-1042": "invoice 1042",
	};
	it.each([
		["Billing, paid", SettingsBilling, { may: [BILL] }, paidBilling],
		[
			"Billing, paid, every permission",
			SettingsBilling,
			{ may: [BILL, HELP, LICENCE] },
			paidBilling,
		],
		[
			"Billing, paid, no billing role at the portal",
			SettingsBilling,
			{ may: [BILL], me: noBillingRole },
			{
				"Open portal": "plain",
				"Change plan": "plain",
				"Payment methods": "plain",
				Invoices: "plain",
			},
		],
		[
			"Billing, Cloud Free",
			SettingsBilling,
			{ may: [BILL], plan: "cloud_free" },
			{
				"Open portal": "plain",
				"Add packs": "add_packs",
				"Add payment method": "payment_methods",
				"View invoices in portal": "invoices",
				"Open in portal for invoice INV-1042": "invoice 1042",
			},
		],
		[
			"Billing, Cloud Free, no billing role at the portal",
			SettingsBilling,
			{ may: [BILL], plan: "cloud_free", me: noBillingRole },
			{
				"Open portal": "plain",
				"Add packs": "plain",
				"Payment methods": "plain",
				Invoices: "plain",
			},
		],
		[
			"Licence, Cloud Free, billing only",
			SettingsLicence,
			{ may: [BILL], plan: "cloud_free" },
			{ "Add packs": "add_packs" },
		],
		[
			"Licence, Cloud Free, administrator",
			SettingsLicence,
			{ may: [BILL, HELP, LICENCE], plan: "cloud_free", licence: managed },
			{ "Add packs": "add_packs" },
		],
		[
			"Licence, Cloud Free, licence only",
			SettingsLicence,
			{ may: [LICENCE], plan: "cloud_free", licence: managed },
			{ "Add packs": "plain" },
		],
		[
			"Support, tickets here",
			SettingsSupport,
			{ may: [HELP], plan: "cloud_free" },
			{ "Open portal": "plain" },
		],
		[
			"Support, one ticket",
			SettingsSupport,
			{ may: [HELP], plan: "cloud_free", search: TICKET, one: true },
			{ "Open portal": "plain", "Open in portal": `ticket ${REFERENCE}` },
		],
		[
			"Support, no tickets here",
			SettingsSupport,
			{ may: [HELP], plan: "cloud_free", me: noTickets },
			{ "Open portal": "plain", "Raise a request": "raise_request" },
		],
		[
			"Support, over the allowance",
			SettingsSupport,
			{ may: [HELP, BILL], plan: "cloud_free", over: true },
			{ "See support plans": "support_plans", "Open portal": "plain" },
		],
		[
			"Support, over the allowance, no billing role at the portal",
			SettingsSupport,
			{ may: [HELP, BILL], plan: "cloud_free", over: true, me: noBillingRole },
			{ "See support plans": "plain", "Open portal": "plain" },
		],
	])(
		"%s",
		async (_, Page, { may, me, licence, over, one, ...options }, expected) => {
			auth.permissions = may;
			if (me) {
				accountLinkAPI.getStatus.mockResolvedValue({
					data: { ...status, me: { ...status.me, ...me } },
				});
			}
			if (licence) licenseAPI.getStatus.mockResolvedValue({ data: licence });
			if (over) {
				supportTicketsAPI.getCover.mockResolvedValue(
					ok({
						...listAnswer.support,
						unknown: false,
						used: 9,
						over: 3,
						as_of: NOW,
						stale: false,
					}),
				);
			}
			show(Page, options);
			await screen.findAllByRole("link");
			if (one) await screen.findByRole("textbox", { name: "Reply" });
			if (may.some((p) => p !== LICENCE)) {
				await waitFor(() =>
					expect(accountLinkAPI.getStatus).toHaveBeenCalled(),
				);
			}
			await settled();
			expect(await portalLinks()).toEqual(expected);
		},
	);

	it.each([
		["Billing, billing only", SettingsBilling, [BILL], {}],
		[
			"Billing, no billing role at the portal",
			SettingsBilling,
			[BILL],
			noBillingRole,
		],
		["Support, support only", SettingsSupport, [HELP], {}],
		["Support, tickets not shown here", SettingsSupport, [HELP], noTickets],
	])(
		"opens the start page signed in where the portal has it: %s",
		async (_, Page, may, me) => {
			auth.permissions = may;
			accountLinkAPI.getStatus.mockResolvedValue({
				data: { ...status, portal_home: true, me: { ...status.me, ...me } },
			});
			show(Page, { plan: "cloud_free" });
			await waitFor(() => expect(accountLinkAPI.getStatus).toHaveBeenCalled());
			await settled();
			expect(
				screen.getByRole("link", { name: /^Open portal/ }),
			).toHaveAttribute("href", PORTAL);
			expect(await portalLinks()).toMatchObject({ "Open portal": "home" });
		},
	);

	it.each([
		["an unknown browser", unknown],
		["the customer's own domain", otherAddress],
		["joined with an emailed code", joinedByCode],
		["nobody connected", notJoined],
	])("keeps Open portal plain for %s", async (_, data) => {
		accountLinkAPI.getStatus.mockResolvedValue({
			data: { ...data, portal_home: true },
		});
		show(SettingsBilling);
		expect(await portalLinks()).toMatchObject({ "Open portal": "plain" });
	});

	it.each([
		["Billing", SettingsBilling],
		["Licence", SettingsLicence],
		["Support", SettingsSupport],
	])("the notice of a suspended licence on %s", async (_, Page) => {
		auth.permissions = [BILL, HELP, LICENCE];
		settings.value.billing_portal = false;
		licenseAPI.getStatus.mockResolvedValue({ data: suspended });
		show(Page, { plan: "cloud_paid" });
		await screen.findByText("Your licence is suspended");
		const found = await portalLinks();
		expect(found["Raise a request"]).toBe("raise_request");
	});
});

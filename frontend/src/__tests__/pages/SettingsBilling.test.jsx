import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const auth = vi.hoisted(() => ({ permissions: [], host: "" }));
const settings = vi.hoisted(() => ({ value: {} }));

vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: { id: "u1" },
		hasPermission: (p) => auth.permissions.includes(p),
		tenant: { host: auth.host },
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
	accountLinkAPI: {
		getStatus: vi.fn(() => Promise.resolve({ data: { available: false } })),
		getBilling: vi.fn(),
	},
	licenseAPI: { getEntitlements: vi.fn(), getStatus: vi.fn() },
	billingAPI: { createPortalSession: vi.fn() },
}));

import SettingsBilling from "../../pages/settings/SettingsBilling";
import { accountLinkAPI, billingAPI, licenseAPI } from "../../utils/api";
import { formatLicenceDate } from "../../utils/licenceDisplay";
import { SIGNUP_STATE_KEY } from "../../utils/licenceSignup";

const PORTAL = "https://portal.example.invalid";
const GO = `${PORTAL}/patchmon/go`;

const renderPage = (entitlements) => {
	licenseAPI.getEntitlements.mockResolvedValue({ data: entitlements });
	return render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<SettingsBilling />
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

const expectPortalLink = (name, href) => {
	const link = screen.getByRole("link", { name });
	expect(link).toHaveAttribute("href", href);
	expect(link).toHaveAttribute("target", "_blank");
	expect(link).toHaveAttribute("rel", "noopener noreferrer");
};

const card = async (title) =>
	within(
		(await screen.findByRole("heading", { level: 2, name: title })).closest(
			"section",
		),
	);

const withAssign = async (run) => {
	const assign = vi.fn();
	const original = window.location;
	Object.defineProperty(window, "location", {
		configurable: true,
		value: { ...original, origin: "https://pm.example.invalid", assign },
	});
	try {
		await run(assign);
	} finally {
		Object.defineProperty(window, "location", {
			configurable: true,
			value: original,
		});
	}
};

describe("SettingsBilling", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		auth.host = "acme.cloud.example.invalid";
		auth.permissions = ["can_manage_billing"];
		settings.value = { admin_mode: false, client_portal_url: PORTAL };
		licenseAPI.getStatus.mockResolvedValue({
			data: {
				state: "active",
				licence: { licence_id: "lic_1" },
				install: { install_id: "inst-1" },
				seats: {},
			},
		});
	});

	it("opens the portal for a paid self-hosted licence, without reading the status or naming a licence", async () => {
		renderPage({ state: "active", plan: "pro", label: "Pro" });
		expect((await card("Plan")).getByText("Pro")).toBeInTheDocument();
		expectPortalLink(/^Open portal/, PORTAL);
		expectPortalLink(/^Payment methods/, `${GO}/payment-methods`);
		expectPortalLink(/^Invoices/, `${GO}/invoices`);
		expect(licenseAPI.getStatus).not.toHaveBeenCalled();
		expect(screen.queryByText(/£|\$|€/)).toBeNull();
	});

	it("names the licence in the links for a licence manager", async () => {
		auth.permissions = ["can_manage_billing", "can_manage_license"];
		renderPage({ state: "active", plan: "msp" });
		await screen.findByRole("link", { name: /^Invoices/ });
		await waitFor(() =>
			expectPortalLink(/^Invoices/, `${GO}/invoices?licence=lic_1`),
		);
	});

	it("offers packs to Community Registered and waits for confirmation", async () => {
		renderPage({ state: "active", plan: "community" });
		const link = await screen.findByRole("link", { name: /^Buy packs/ });
		expect(link).toHaveAttribute("href", `${GO}/add-packs`);
		fireEvent.click(link);
		expect(screen.getByText("Waiting for confirmation")).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Check now" })).toBeEnabled();
		fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
		expect(screen.queryByText("Waiting for confirmation")).toBeNull();
	});

	it("starts the signup from Register to connect for a licence manager", async () => {
		auth.permissions = ["can_manage_billing", "can_manage_license"];
		await withAssign(async (assign) => {
			renderPage({ state: "unlicensed" });
			const button = await screen.findByRole("button", {
				name: "Register to connect",
			});
			await waitFor(() => expect(button).toBeEnabled());
			fireEvent.click(button);
			await waitFor(() => expect(assign).toHaveBeenCalled());
			const url = new URL(assign.mock.calls[0][0]);
			expect(url.origin + url.pathname).toBe(`${PORTAL}/customer-signup`);
			expect(url.searchParams.get("install")).toBe("inst-1");
			expect(url.searchParams.get("state")).toBeTruthy();
		});
		sessionStorage.removeItem(SIGNUP_STATE_KEY);
	});

	it("opens the same signup from See prices", async () => {
		auth.permissions = ["can_manage_billing", "can_manage_license"];
		await withAssign(async (assign) => {
			renderPage({ state: "unlicensed" });
			const button = await screen.findByRole("button", { name: "See prices" });
			await waitFor(() => expect(button).toBeEnabled());
			fireEvent.click(button);
			await waitFor(() => expect(assign).toHaveBeenCalled());
			const url = new URL(assign.mock.calls[0][0]);
			expect(url.origin + url.pathname).toBe(`${PORTAL}/customer-signup`);
			expect(url.searchParams.get("install")).toBe("inst-1");
		});
		sessionStorage.removeItem(SIGNUP_STATE_KEY);
	});

	it("titles the page once, with the plan beside it", async () => {
		renderPage({ state: "active", plan: "pro", label: "Pro" });
		const title = await screen.findByRole("heading", { level: 1 });
		expect(title).toHaveTextContent("Billing");
		expect(title).toHaveClass("sr-only", "lg:not-sr-only");
		expect(
			await within(title.parentElement).findByText("Pro"),
		).toBeInTheDocument();
	});

	it("tells a billing-only user who can register the server, with no dead button", async () => {
		renderPage({ state: "unlicensed" });
		expect(
			await screen.findByText(
				"Someone who can manage the licence needs to register this server first.",
			),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Register to connect" }),
		).toBeNull();
		expect(screen.queryByRole("link")).toBeNull();
		expect(licenseAPI.getStatus).not.toHaveBeenCalled();
	});

	it.each(["read_only", "invalid"])(
		"never shows a %s licence as unregistered",
		async (state) => {
			auth.permissions = ["can_manage_billing", "can_manage_license"];
			renderPage({ state, edition: "community" });
			expect(await screen.findByText("Licence not active")).toBeInTheDocument();
			expectPortalLink(/^Open portal/, PORTAL);
			expect(
				screen.queryByRole("button", { name: "Register to connect" }),
			).toBeNull();
			expect(screen.queryByText(/Community|Register this server/)).toBeNull();
		},
	);

	const endedTrial = {
		state: "read_only",
		trial: true,
		licence: {
			licence_id: "lic_1",
			plan: "pro",
			term_end: "2020-01-01T00:00:00Z",
		},
		install: { install_id: "inst-1" },
		seats: {},
	};

	it("offers Buy PRO to a licence manager when a trial has ended", async () => {
		auth.permissions = ["can_manage_billing", "can_manage_license"];
		licenseAPI.getStatus.mockResolvedValue({ data: endedTrial });
		await withAssign(async (assign) => {
			renderPage({ state: "read_only", trial: true });
			fireEvent.click(await screen.findByRole("button", { name: "Buy PRO" }));
			await waitFor(() => expect(assign).toHaveBeenCalled());
			const url = new URL(assign.mock.calls[0][0]);
			expect(url.origin + url.pathname).toBe(`${PORTAL}/customer-signup`);
			expect(url.searchParams.get("install")).toBe("inst-1");
		});
		expectPortalLink(/^Open portal/, PORTAL);
		sessionStorage.removeItem(SIGNUP_STATE_KEY);
	});

	it("names a running trial and offers Buy PRO to a licence manager", async () => {
		auth.permissions = ["can_manage_billing", "can_manage_license"];
		licenseAPI.getStatus.mockResolvedValue({
			data: { ...endedTrial, state: "active" },
		});
		await withAssign(async (assign) => {
			renderPage({ state: "active", trial: true, plan: "pro", edition: "pro" });
			fireEvent.click(await screen.findByRole("button", { name: "Buy PRO" }));
			await waitFor(() => expect(assign).toHaveBeenCalled());
			const url = new URL(assign.mock.calls[0][0]);
			expect(url.pathname).toBe("/customer-signup");
		});
		expect(screen.getByText("PRO trial")).toBeInTheDocument();
		sessionStorage.removeItem(SIGNUP_STATE_KEY);
	});

	it("names a running trial without Buy PRO for a billing-only user", async () => {
		renderPage({ state: "active", trial: true, plan: "pro", edition: "pro" });
		expect(await screen.findByText("PRO trial")).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Buy PRO" })).toBeNull();
	});

	it.each([
		["Community Registered", { state: "active", plan: "community" }],
		["active PRO", { state: "active", plan: "pro" }],
		["an active trial", { state: "active", trial: true, plan: "pro" }],
		["an ended licence", { state: "read_only" }],
	])("offers no free registration with %s", async (_name, entitlements) => {
		auth.permissions = ["can_manage_billing", "can_manage_license"];
		renderPage(entitlements);
		await waitFor(() =>
			expect(screen.getAllByRole("link").length).toBeGreaterThan(0),
		);
		expect(screen.queryByRole("button", { name: /^Register/ })).toBeNull();
		expect(screen.queryByText(/for free/)).toBeNull();
	});

	it("keeps the full name for Community Registered", async () => {
		renderPage({ state: "active", plan: "community" });
		expect(
			(await card("Plan")).getByText("Community Registered"),
		).toBeInTheDocument();
	});

	it("does not offer Buy PRO on an ended trial without the licence permission", async () => {
		renderPage({ state: "read_only", trial: true });
		expect(
			await screen.findByRole("link", { name: /^Open portal/ }),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Buy PRO" })).toBeNull();
		expect(licenseAPI.getStatus).not.toHaveBeenCalled();
	});

	it.each(["2999-01-01T00:00:00Z", "0001-01-01T00:00:00Z", undefined])(
		"does not offer Buy PRO on a read-only trial with term end %s",
		async (term_end) => {
			auth.permissions = ["can_manage_billing", "can_manage_license"];
			licenseAPI.getStatus.mockResolvedValue({
				data: { ...endedTrial, licence: { ...endedTrial.licence, term_end } },
			});
			renderPage({ state: "read_only", trial: true });
			await waitFor(() =>
				expectPortalLink(/^Invoices/, `${GO}/invoices?licence=lic_1`),
			);
			expect(screen.queryByRole("button", { name: "Buy PRO" })).toBeNull();
		},
	);

	it("does not offer Buy PRO on an expired paid licence", async () => {
		auth.permissions = ["can_manage_billing", "can_manage_license"];
		licenseAPI.getStatus.mockResolvedValue({
			data: { ...endedTrial, trial: false },
		});
		renderPage({ state: "read_only" });
		await waitFor(() =>
			expectPortalLink(/^Invoices/, `${GO}/invoices?licence=lic_1`),
		);
		expect(screen.queryByRole("button", { name: "Buy PRO" })).toBeNull();
	});

	it("names the Cloud workspace, not the custom domain the page is opened on", async () => {
		settings.value = {
			admin_mode: true,
			billing_portal: true,
			client_portal_url: PORTAL,
		};
		const original = window.location;
		Object.defineProperty(window, "location", {
			configurable: true,
			value: { ...original, hostname: "patching.customer.example" },
		});
		try {
			renderPage({ state: "active", cloud: true, plan: "cloud_free" });
			await screen.findByRole("link", { name: /^Add packs/ });
			expectPortalLink(/^Add packs/, `${GO}/add-packs?workspace=${auth.host}`);
		} finally {
			Object.defineProperty(window, "location", {
				configurable: true,
				value: original,
			});
		}
	});

	it("offers Add packs on Cloud Free", async () => {
		settings.value = {
			admin_mode: true,
			billing_portal: true,
			client_portal_url: PORTAL,
		};
		renderPage({ state: "active", cloud: true, plan: "cloud_free" });
		await screen.findByRole("link", { name: /^Add packs/ });
		expectPortalLink(
			/^Add packs/,
			`${GO}/add-packs?workspace=acme.cloud.example.invalid`,
		);
	});

	it("opens the portal on paid Cloud, not the payment provider", async () => {
		settings.value = {
			admin_mode: true,
			billing_portal: true,
			client_portal_url: PORTAL,
		};
		renderPage({ state: "active", cloud: true, plan: "cloud_paid" });
		await screen.findByRole("link", { name: /^Open portal/ });
		expectPortalLink(/^Open portal/, PORTAL);
		expectPortalLink(
			/^Invoices/,
			`${GO}/invoices?workspace=acme.cloud.example.invalid`,
		);
		expect(
			screen.queryByRole("button", { name: "Manage payment details" }),
		).toBeNull();
	});

	it("opens the payment provider's portal when billing is not in the client portal", async () => {
		settings.value = { admin_mode: true, billing_portal: false };
		billingAPI.createPortalSession.mockResolvedValueOnce({
			data: { url: "https://billing.example.invalid/session" },
		});
		await withAssign(async (assign) => {
			renderPage({ state: "active", cloud: true, plan: "cloud_paid" });
			fireEvent.click(
				await screen.findByRole("button", { name: "Manage payment details" }),
			);
			await waitFor(() =>
				expect(assign).toHaveBeenCalledWith(
					"https://billing.example.invalid/session",
				),
			);
		});
		expect(screen.queryByRole("link")).toBeNull();
	});

	describe("the plan card", () => {
		const DAY = 24 * 60 * 60 * 1000;
		const inDays = (n) => new Date(Date.now() + n * DAY).toISOString();
		const cloudEnt = (over) => ({
			state: "active",
			cloud: true,
			plan: "cloud_paid",
			label: "Cloud Pro",
			...over,
		});
		const licence = (term_end, over) => ({
			data: {
				state: "active",
				managed: true,
				licence: { licence_id: "lic_1", plan: "cloud_paid", term_end },
				days_left: { term: 9, document: 2 },
				install: { install_id: "inst-1" },
				seats: { active_hosts_30d: 12, max_hosts: 50, over: false },
				...over,
			},
		});
		const cloud = (
			permissions = ["can_manage_billing", "can_manage_license"],
		) => {
			auth.permissions = permissions;
			settings.value = {
				admin_mode: true,
				billing_portal: true,
				client_portal_url: PORTAL,
			};
		};
		const CLOUD_PACKS = `${GO}/add-packs?workspace=acme.cloud.example.invalid`;

		it("says how long a Cloud trial runs and what follows it", async () => {
			cloud();
			const end = inDays(9);
			licenseAPI.getStatus.mockResolvedValue(licence(end));
			renderPage(cloudEnt({ trial: true }));
			const plan = await card("Plan");
			expect(plan.getByText("Trial in progress")).toBeInTheDocument();
			expect(
				await plan.findByText(`9 days left, ends on ${formatLicenceDate(end)}`),
			).toBeInTheDocument();
			expect(
				plan.getByText("Then Cloud Free, unless you choose a plan."),
			).toBeInTheDocument();
			expect(plan.getByText("12 of 50")).toBeInTheDocument();
			expectPortalLink(/^Choose a plan/, CLOUD_PACKS);
			expect(screen.queryByText(/No paid plan|Primary or Billing/)).toBeNull();
			fireEvent.click(screen.getByRole("link", { name: /^Choose a plan/ }));
			expect(screen.getByText("Waiting for confirmation")).toBeInTheDocument();
		});

		it("gives no date or host count to somebody who cannot read the licence", async () => {
			cloud(["can_manage_billing"]);
			renderPage(cloudEnt({ trial: true }));
			const plan = await card("Plan");
			expect(plan.getByText("Trial in progress")).toBeInTheDocument();
			expect(
				plan.getByText(
					"After the trial: Cloud Free, unless you choose a plan.",
				),
			).toBeInTheDocument();
			expect(plan.queryByText(/left|ends on|Hosts used/)).toBeNull();
			expect(licenseAPI.getStatus).not.toHaveBeenCalled();
		});

		it.each([
			["the term is over", inDays(-1), "Trial ended", /^Ended on /],
			["the licence stopped early", inDays(5), "Trial not active", null],
		])("does not call a trial running when %s", async (_n, end, name, line) => {
			cloud();
			licenseAPI.getStatus.mockResolvedValue(
				licence(end, { state: "read_only" }),
			);
			renderPage(
				cloudEnt({
					trial: true,
					state: "read_only",
					plan: undefined,
					label: undefined,
				}),
			);
			const plan = await card("Plan");
			expect(await plan.findByText("12 of 50")).toBeInTheDocument();
			expect(plan.getByText(name)).toBeInTheDocument();
			expect(plan.queryAllByText(/^Ended on /)).toHaveLength(line ? 1 : 0);
			expect(plan.queryByText(/Cloud Free|left/)).toBeNull();
			expectPortalLink(/^Choose a plan/, CLOUD_PACKS);
		});

		it("names Cloud Free and marks hosts over its limit", async () => {
			cloud();
			licenseAPI.getStatus.mockResolvedValue(
				licence(inDays(900), {
					seats: { active_hosts_30d: 14, max_hosts: 10, over: true },
				}),
			);
			renderPage(cloudEnt({ plan: "cloud_free", label: "Cloud Free" }));
			const plan = await card("Plan");
			expect(plan.getByText("Cloud Free")).toBeInTheDocument();
			expect(await plan.findByText("14 of 10")).toHaveClass("text-danger-600");
			expectPortalLink(/^Add packs/, CLOUD_PACKS);
		});

		it("gives no renewal date for a paid Cloud plan the portal has not described", async () => {
			cloud();
			licenseAPI.getStatus.mockResolvedValue(licence(inDays(40)));
			renderPage(cloudEnt());
			const plan = await card("Plan");
			expect(plan.getByText("Cloud Pro")).toBeInTheDocument();
			expect(await plan.findByText("12 of 50")).toBeInTheDocument();
			expect(plan.queryByText(/ends|Renew|Billed/)).toBeNull();
			expectPortalLink(/^Change plan/, CLOUD_PACKS);
		});

		it("shows the licence term and no limit on a self-hosted server", async () => {
			auth.permissions = ["can_manage_billing", "can_manage_license"];
			const end = inDays(200);
			licenseAPI.getStatus.mockResolvedValue(
				licence(end, {
					managed: false,
					seats: { active_hosts_30d: 34, max_hosts: null },
				}),
			);
			renderPage({ state: "active", plan: "pro", label: "PRO" });
			const plan = await card("Plan");
			expect(
				await plan.findByText(`Licence term ends ${formatLicenceDate(end)}`),
			).toBeInTheDocument();
			expect(plan.getByText("34")).toBeInTheDocument();
			expect(plan.queryByRole("link")).toBeNull();
			expect(plan.queryByText(/Cloud/)).toBeNull();
		});

		it("says that a self-hosted licence term is over during the grace period", async () => {
			auth.permissions = ["can_manage_billing", "can_manage_license"];
			const end = inDays(-3);
			licenseAPI.getStatus.mockResolvedValue(licence(end, { managed: false }));
			renderPage({ state: "grace", plan: "pro", label: "PRO" });
			const plan = await card("Plan");
			expect(
				await plan.findByText(`Licence term ended ${formatLicenceDate(end)}`),
			).toBeInTheDocument();
		});

		it("does not promise Cloud Free after a self-hosted trial", async () => {
			auth.permissions = ["can_manage_billing", "can_manage_license"];
			licenseAPI.getStatus.mockResolvedValue(
				licence(inDays(9), { managed: false, trial: true }),
			);
			renderPage({ state: "active", trial: true, plan: "pro" });
			const plan = await card("Plan");
			expect(await plan.findByText(/^9 days left/)).toBeInTheDocument();
			expect(plan.getByRole("button", { name: "Buy PRO" })).toBeEnabled();
			expect(plan.queryByText(/Cloud Free/)).toBeNull();
		});

		it("offers no purchase while the licence is suspended", async () => {
			cloud();
			licenseAPI.getStatus.mockResolvedValue(
				licence(inDays(40), {
					licence: { licence_id: "lic_1", plan: "cloud_paid" },
					refused_renewal: { reason: "suspended", features_active: true },
				}),
			);
			renderPage(cloudEnt());
			await screen.findByText("Your licence is suspended");
			const plan = await card("Plan");
			expect(plan.getByText("Cloud")).toBeInTheDocument();
			expect(plan.queryByRole("link")).toBeNull();
		});

		const linked = (billing) => {
			cloud();
			licenseAPI.getStatus.mockResolvedValue(licence(inDays(9)));
			accountLinkAPI.getStatus.mockResolvedValueOnce({
				data: {
					available: true,
					server: { status: "active" },
					me: {
						status: "linked",
						browser: "known",
						available: ["billing"],
						as: "ana@example.com",
						scopes: ["plan", "billing"],
					},
				},
			});
			accountLinkAPI.getBilling.mockResolvedValue({
				data: {
					card: null,
					direct_debit: false,
					plan: null,
					invoices: [],
					page: 1,
					per_page: 20,
					total: 0,
					as_of: new Date().toISOString(),
					stale: false,
					...billing,
				},
			});
		};

		it("needs no payment method during a trial, and says when invoices start", async () => {
			linked();
			renderPage(cloudEnt({ trial: true }));
			const payment = await card("Payment method");
			expect(payment.getByText("None yet")).toBeInTheDocument();
			expect(
				payment.getByText("You don't need one during the trial."),
			).toBeInTheDocument();
			expect(
				screen.getByText(
					"No invoices yet. Your first one appears here after you buy a plan.",
				),
			).toBeInTheDocument();
			expect((await card("Plan")).getByText("Trial in progress")).toBeVisible();
		});

		it("shows the bought plan as soon as billing names it, trial or not", async () => {
			linked({
				plan: {
					name: "PatchMon Cloud",
					renews_on: "2027-03-01",
					cycle: "monthly",
				},
			});
			renderPage(cloudEnt({ trial: true }));
			await card("Payment method");
			const plan = await card("Plan");
			expect(plan.getByText("PatchMon Cloud")).toBeInTheDocument();
			expect(plan.getByText("Billed monthly")).toBeInTheDocument();
			expect(plan.queryByText(/Trial|Cloud Free/)).toBeNull();
			expect(screen.queryByText(/during the trial|buy a plan/)).toBeNull();
			expect(screen.getByText("No invoices yet.")).toBeInTheDocument();
		});

		it("offers no plan change when our team manages the plan", async () => {
			linked({ direct_debit: true });
			renderPage(cloudEnt());
			await card("Payment method");
			const plan = await card("Plan");
			expect(plan.getByText("Cloud Pro")).toBeInTheDocument();
			expect(plan.queryByRole("link")).toBeNull();
			expect(screen.getByText("No invoices yet.")).toBeInTheDocument();
		});
	});

	it("shows an error with retry when the plan cannot be loaded", async () => {
		licenseAPI.getEntitlements.mockRejectedValueOnce(new Error("500"));
		render(
			<QueryClientProvider
				client={
					new QueryClient({ defaultOptions: { queries: { retry: false } } })
				}
			>
				<SettingsBilling />
			</QueryClientProvider>,
		);
		expect(
			await screen.findByText("Error loading billing"),
		).toBeInTheDocument();
		licenseAPI.getEntitlements.mockResolvedValue({
			data: { state: "active", plan: "pro" },
		});
		fireEvent.click(screen.getByRole("button", { name: "Try again" }));
		expect(
			await screen.findByRole("link", { name: /^Open portal/ }),
		).toBeInTheDocument();
	});
});

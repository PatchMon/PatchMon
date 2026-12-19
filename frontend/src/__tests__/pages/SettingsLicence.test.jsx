import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import SettingsLicence, {
	claimConfirmOptions,
	claimFromHash,
	installUsage,
	MAX_LICENCE_FILE_BYTES,
	newSignupState,
	SIGNUP_STATE_KEY,
	signupURL,
} from "../../pages/settings/SettingsLicence";
import { billingAPI, licenseAPI } from "../../utils/api";

const toast = vi.hoisted(() => ({
	success: vi.fn(),
	error: vi.fn(),
	warning: vi.fn(),
	info: vi.fn(),
}));
const confirm = vi.hoisted(() => vi.fn());
const auth = vi.hoisted(() => ({ hasPermission: () => false }));
const publicSettings = vi.hoisted(() => ({ value: { admin_mode: false } }));

vi.mock("../../contexts/ToastContext", () => ({ useToast: () => toast }));
vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => confirm }));
vi.mock("../../contexts/AuthContext", () => ({ useAuth: () => auth }));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: publicSettings.value }),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => null,
}));
vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	licenseAPI: {
		getStatus: vi.fn(),
		getEntitlements: vi.fn(() =>
			Promise.resolve({ data: { state: "unlicensed", modules: {} } }),
		),
		activate: vi.fn(),
		upload: vi.fn(),
		refresh: vi.fn(),
		release: vi.fn(),
		startTrial: vi.fn(),
		verifyTrial: vi.fn(),
		cancelTrial: vi.fn(),
		redeemClaim: vi.fn(),
		inspectClaim: vi.fn(),
		downloadRequestFile: vi.fn(),
	},
	billingAPI: { createPortalSession: vi.fn() },
}));

const ALL_ACTIONS = {
	activate: true,
	trial: true,
	upload: true,
	refresh: true,
	release: true,
	request_file: true,
};
const NO_ACTIONS = Object.fromEntries(
	Object.keys(ALL_ACTIONS).map((k) => [k, false]),
);

const base = {
	state: "unlicensed",
	reason: null,
	trial: false,
	source: "none",
	managed: false,
	flags: [],
	licence: null,
	days_left: { term: null, document: null, grace: null },
	install: { install_id: "6b1d2f0e-8c4a-4e57-9a1b-3c2d4e5f6a7b" },
	seats: {
		active_hosts_30d: 12,
		macos_agents: 2,
		max_hosts: null,
		registry_max_hosts: null,
		over: false,
	},
	limits: [],
	modules: [
		{
			key: "core",
			label: "Core",
			ee: false,
			state: "active",
			from: ["core"],
		},
		{
			key: "eeone",
			label: "Server label one",
			ee: true,
			state: "absent",
			from: [],
		},
	],
	online: {
		enabled: true,
		last_ok: null,
		next: null,
		last_error: null,
		notices: [],
	},
	pending_trial: null,
	env_file_path: null,
	actions: { ...ALL_ACTIONS, release: false, refresh: false },
};

const licence = {
	licence_id: "lic_1",
	customer: "Example Ltd",
	plan: "pro",
	mode: "online",
	issued: "2026-11-01T00:00:00Z",
	not_before: "2026-11-01T00:00:00Z",
	expires: "2026-12-09T00:00:00Z",
	grace_ends: "2027-01-08T00:00:00Z",
	term_end: "2027-11-09T00:00:00Z",
	kid: "on-2026a",
	key_hint: "7KQ2",
	over_limit: "warn",
};

const LocationProbe = () => {
	const location = useLocation();
	return (
		<span data-testid="location" data-pathname={location.pathname}>
			{`${location.search}${location.hash}`}
		</span>
	);
};

const renderPage = (status, url = "/settings/licence") => {
	licenseAPI.getStatus.mockResolvedValue({ data: status });
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	const utils = render(
		<QueryClientProvider client={queryClient}>
			<MemoryRouter initialEntries={[url]}>
				<SettingsLicence />
				<LocationProbe />
			</MemoryRouter>
		</QueryClientProvider>,
	);
	return { ...utils, queryClient };
};

describe("SettingsLicence states", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		auth.hasPermission = (p) => p === "can_manage_license";
		publicSettings.value = { admin_mode: false };
		licenseAPI.getEntitlements.mockResolvedValue({
			data: { state: "unlicensed", modules: {} },
		});
	});

	it("renders unlicensed as Community with add, trial and modules", async () => {
		renderPage(base);
		expect(await screen.findByText("Community")).toBeInTheDocument();
		expect(
			screen.getByText(
				"Every core feature is free. A licence adds PRO modules.",
			),
		).toBeInTheDocument();
		expect(screen.getByText("Add or change licence")).toBeInTheDocument();
		expect(
			screen.getByText("Or start a 14-day PRO trial here"),
		).toBeInTheDocument();
		expect(screen.getAllByText("Server label one").length).toBeGreaterThan(0);
		expect(screen.getAllByText("Locked").length).toBeGreaterThan(0);
		expect(screen.getAllByText("Needs a licence").length).toBeGreaterThan(0);
		expect(
			screen.queryByRole("button", { name: "Remove licence" }),
		).not.toBeInTheDocument();
	});

	it("leads a Community install with Get a licence, then the trial and Buy PRO, above key entry", async () => {
		publicSettings.value = {
			admin_mode: false,
			client_portal_url: "https://portal.example.invalid/",
		};
		renderPage(base);
		const getLicence = await screen.findByRole("button", {
			name: "Get a licence",
		});
		const trial = screen.getByText("Or start a 14-day PRO trial here");
		const buy = screen.getByRole("link", { name: "Buy PRO" });
		const add = screen.getByText("Add or change licence");
		expect(buy).toHaveAttribute(
			"href",
			"https://portal.example.invalid/patchmon/pricing",
		);
		expect(
			getLicence.compareDocumentPosition(trial) &
				Node.DOCUMENT_POSITION_FOLLOWING,
		).toBeTruthy();
		expect(buy).toHaveAttribute("target", "_blank");
		expect(buy).toHaveAttribute("rel", "noopener noreferrer");
		expect(
			trial.compareDocumentPosition(buy) & Node.DOCUMENT_POSITION_FOLLOWING,
		).toBeTruthy();
		expect(
			buy.compareDocumentPosition(add) & Node.DOCUMENT_POSITION_FOLLOWING,
		).toBeTruthy();
	});

	it("falls back to the default portal when the configured URL is not https", async () => {
		publicSettings.value = {
			admin_mode: false,
			client_portal_url: "http://portal.example.invalid",
		};
		renderPage(base);
		expect(
			await screen.findByRole("link", { name: "Buy PRO" }),
		).toHaveAttribute("href", "https://portal.patchmon.net/patchmon/pricing");
	});

	it("lists what a licence unlocks from the module catalogue", async () => {
		licenseAPI.getEntitlements.mockResolvedValue({
			data: {
				state: "unlicensed",
				modules: {},
				catalogue: [
					{
						key: "core",
						label: "Core",
						description: "Core features",
						ee: false,
					},
					{
						key: "eeone",
						label: "Server label one",
						description: "Does one thing",
						ee: true,
					},
					{ key: "eetwo", label: "Server label two", ee: true },
				],
			},
		});
		renderPage(base);
		expect(
			await screen.findByText("What a licence unlocks"),
		).toBeInTheDocument();
		expect(screen.getByText("Does one thing")).toBeInTheDocument();
		expect(screen.queryByText("Core features")).toBeNull();
		expect(screen.queryByText("Server label two")).toBeNull();
	});

	it("leaves out the unlocks list when the catalogue has no descriptions", async () => {
		renderPage(base);
		await screen.findByRole("link", { name: "Buy PRO" });
		expect(screen.queryByText("What a licence unlocks")).toBeNull();
	});

	it("opens the portal signup in the same tab with the install, return URL and a stored state", async () => {
		const assign = vi.fn();
		const original = window.location;
		Object.defineProperty(window, "location", {
			configurable: true,
			value: {
				...original,
				origin: "https://patchmon.example.invalid",
				assign,
			},
		});
		try {
			publicSettings.value = {
				admin_mode: false,
				client_portal_url: "https://portal.example.invalid",
			};
			renderPage(base);
			fireEvent.click(
				await screen.findByRole("button", { name: "Get a licence" }),
			);
			expect(assign).toHaveBeenCalledTimes(1);
			const url = new URL(assign.mock.calls[0][0]);
			expect(url.origin + url.pathname).toBe(
				"https://portal.example.invalid/customer-signup",
			);
			expect(url.searchParams.get("product")).toBe("patchmon");
			expect(url.searchParams.get("intent")).toBe("selfhosted");
			expect(url.searchParams.get("hosts")).toBe("12");
			expect(url.searchParams.get("macs")).toBe("2");
			expect(url.searchParams.get("install")).toBe(base.install.install_id);
			expect(url.searchParams.get("return")).toBe(
				"https://patchmon.example.invalid",
			);
			const state = url.searchParams.get("state");
			expect(state).toMatch(/^[A-Za-z0-9_-]{43}$/);
			expect(sessionStorage.getItem(SIGNUP_STATE_KEY)).toBe(state);
		} finally {
			Object.defineProperty(window, "location", {
				configurable: true,
				value: original,
			});
			sessionStorage.removeItem(SIGNUP_STATE_KEY);
		}
	});

	it("does not offer Get a licence on a managed install", async () => {
		renderPage({ ...base, managed: true });
		await screen.findByText("Modules");
		expect(screen.queryByRole("button", { name: "Get a licence" })).toBeNull();
	});

	it("offers no Buy PRO link once a licence is installed or managed", async () => {
		renderPage({ ...base, state: "active", source: "online", licence });
		await screen.findByText("Active");
		expect(screen.queryByRole("link", { name: "Buy PRO" })).toBeNull();
	});

	it("renders an active online licence with plan and term", async () => {
		renderPage({
			...base,
			state: "active",
			source: "online",
			licence,
			days_left: { term: 364, document: 29, grace: null },
			seats: { ...base.seats, max_hosts: 250 },
			actions: { ...ALL_ACTIONS, trial: false },
		});
		expect(await screen.findByText("Active")).toBeInTheDocument();
		expect(
			screen.getByText("Online", { selector: ".badge-primary" }),
		).toBeInTheDocument();
		expect(screen.getByText("pro plan · Example Ltd")).toBeInTheDocument();
		expect(screen.getByText(/364 days left/)).toBeInTheDocument();
		expect(screen.queryByText(/Hosts over the limit/)).toBeNull();
		expect(screen.getByText("Ending 7KQ2")).toBeInTheDocument();
		expect(
			screen.queryByText("Or start a 14-day PRO trial here"),
		).not.toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Remove licence" }),
		).toBeInTheDocument();
	});

	it("shows the licence label as a coloured badge in place of the plan key", async () => {
		renderPage({
			...base,
			state: "active",
			source: "online",
			licence: { ...licence, label: "Cloud Pro", label_colour: "teal" },
		});
		const badge = await screen.findByText("Cloud Pro");
		expect(badge).toHaveClass("badge", "bg-teal-100", "dark:bg-teal-900");
		expect(screen.getByText("Example Ltd")).toBeInTheDocument();
		expect(screen.queryByText(/pro plan/)).not.toBeInTheDocument();
	});

	it("shows a label without a known colour as a neutral badge", async () => {
		const { unmount } = renderPage({
			...base,
			state: "active",
			licence: { ...licence, label: "Home Lab", label_colour: "constructor" },
		});
		expect(await screen.findByText("Home Lab")).toHaveClass("badge-secondary");
		unmount();

		renderPage({
			...base,
			state: "active",
			licence: { ...licence, label: "Charity", label_colour: "grey" },
		});
		expect(await screen.findByText("Charity")).toHaveClass("badge-secondary");
	});

	it("shows no over-limit mode line on a self-hosted licence", async () => {
		renderPage({
			...base,
			state: "active",
			licence: { ...licence, over_limit: "block" },
		});
		await screen.findByText("Active");
		expect(screen.queryByText(/Hosts over the limit/)).toBeNull();
		expect(screen.queryByText(/refused/)).toBeNull();
	});

	it("says new hosts are refused when a managed licence is over its limit", async () => {
		renderPage({
			...base,
			state: "active",
			source: "provisioned",
			managed: true,
			licence: { ...licence, over_limit: "warn" },
			seats: { ...base.seats, active_hosts_30d: 30, max_hosts: 25, over: true },
		});
		expect(
			await screen.findByText(
				"You are over a licence limit. New hosts are refused until you remove hosts or raise the limit. Hosts above the limit are read-only.",
			),
		).toBeInTheDocument();
		expect(screen.queryByText(/New hosts are still accepted/)).toBeNull();
		expect(screen.queryByText(/Existing hosts keep working/)).toBeNull();
	});

	it("names the module limit on a self-hosted licence, without refused or read-only wording", async () => {
		renderPage({
			...base,
			state: "active",
			source: "online",
			licence: { ...licence, over_limit: "block" },
			limits: [
				{
					key: "macos",
					label: "macOS agents",
					module: "macos",
					limit: 3,
					used: 4,
					over: true,
					enforced: true,
				},
			],
		});
		expect(
			await screen.findByText(
				"You are over a licence limit: macOS agents. Remove hosts that use it, or raise the limit.",
			),
		).toBeInTheDocument();
		expect(screen.queryByText(/refused/)).toBeNull();
		expect(screen.queryByText(/read-only\./)).toBeNull();
	});

	it("uses the refused wording for an unmanaged context over its host cap", async () => {
		renderPage({
			...base,
			managed: false,
			seats: { ...base.seats, active_hosts_30d: 30, max_hosts: 25, over: true },
		});
		expect(
			await screen.findByText(/New hosts are refused until you remove hosts/),
		).toBeInTheDocument();
		expect(screen.queryByText(/limit: \./)).toBeNull();
	});

	it("shows the support tier for a licensed install, and nothing when the server sends none", async () => {
		const { unmount } = renderPage({
			...base,
			state: "active",
			source: "online",
			licence,
			support_tier: "priority",
		});
		expect(await screen.findByText("Support: Priority")).toBeInTheDocument();
		unmount();
		renderPage({ ...base, state: "active", source: "online", licence });
		await screen.findByText("Active");
		expect(screen.queryByText(/^Support:/)).toBeNull();
	});

	it("labels the free licence Community Registered and an unlicensed install Community", async () => {
		const { unmount } = renderPage({
			...base,
			state: "active",
			source: "online",
			licence: { ...licence, plan: "community", label: undefined },
		});
		expect(await screen.findByText("Community Registered")).toBeInTheDocument();
		expect(screen.getByText("Example Ltd")).toBeInTheDocument();
		expect(screen.queryByText(/community plan/)).toBeNull();
		unmount();
		renderPage(base);
		expect(await screen.findByText("Community")).toBeInTheDocument();
		expect(screen.queryByText("Community Registered")).toBeNull();
	});

	it("keeps the licence's own label on the free plan", async () => {
		renderPage({
			...base,
			state: "active",
			source: "online",
			licence: { ...licence, plan: "community", label: "Community Registered" },
		});
		expect(await screen.findByText("Community Registered")).toBeInTheDocument();
	});

	it("shows no support tier on a Community install", async () => {
		renderPage({ ...base, support_tier: "community" });
		await screen.findByText("Modules");
		expect(screen.queryByText(/^Support:/)).toBeNull();
	});

	it("notes the free daily scan allowance when the licence gives one scan a day", async () => {
		const scans = (limit) => ({
			key: "pmvas_scans_day",
			label: "CVE scans per host per day",
			module: "pmvas",
			limit,
			used: null,
			enforced: true,
		});
		const { unmount } = renderPage({
			...base,
			state: "active",
			source: "online",
			licence: { ...licence, plan: "community" },
			limits: [scans(1)],
		});
		expect(
			await screen.findByText("Free: one scan per host a day"),
		).toBeInTheDocument();
		unmount();
		renderPage({
			...base,
			state: "active",
			source: "online",
			licence,
			limits: [scans(4)],
		});
		await screen.findByText("Active");
		expect(screen.queryByText("Free: one scan per host a day")).toBeNull();
	});

	it("does not call a paid licence with one scan a day free", async () => {
		renderPage({
			...base,
			state: "active",
			source: "online",
			licence: { ...licence, plan: "pro" },
			limits: [
				{
					key: "pmvas_scans_day",
					label: "CVE scans per host per day",
					module: "pmvas",
					limit: 1,
					used: null,
					enforced: true,
				},
			],
		});
		await screen.findByText("Active");
		expect(screen.queryByText("Free: one scan per host a day")).toBeNull();
	});

	it("words a CVE scanning overage on a managed licence without the seat sentence", async () => {
		renderPage({
			...base,
			state: "active",
			source: "provisioned",
			managed: true,
			licence,
			limits: [
				{
					key: "pmvas",
					label: "Hosts with CVE scanning or macOS",
					module: "pmvas",
					limit: 25,
					used: 30,
					over: true,
					enforced: true,
					external: true,
				},
			],
		});
		expect(
			await screen.findByText(
				/Hosts with CVE scanning or macOS are over your licence/,
			),
		).toBeInTheDocument();
		expect(screen.queryByText(/New hosts are refused/)).toBeNull();
		expect(
			screen.getByRole("link", { name: "Open the PatchMon portal" }),
		).toBeInTheDocument();
	});

	it("shows the register card above Get a licence on a Community install", async () => {
		renderPage(base);
		const card = await screen.findByText(
			"Register for free to unlock CVE scanning and macOS on 25 hosts in total",
		);
		const getLicence = screen.getByRole("button", { name: "Get a licence" });
		expect(
			card.compareDocumentPosition(getLicence) &
				Node.DOCUMENT_POSITION_FOLLOWING,
		).toBeTruthy();
		expect(
			screen.getByRole("button", { name: "Register for free" }),
		).toBeEnabled();
	});

	it("hides the over-limit line on a managed licence", async () => {
		renderPage({
			...base,
			state: "active",
			source: "provisioned",
			managed: true,
			licence: { ...licence, over_limit: "block" },
		});
		await screen.findByText("Your licence is managed by PatchMon Cloud.");
		expect(screen.queryByText(/Hosts over the limit/)).toBeNull();
		expect(screen.queryByText(/When over a limit/)).toBeNull();
	});

	it("leaves out limit rows with no limit and no usage, and shows an uncounted limit as its allowance", async () => {
		renderPage({
			...base,
			state: "active",
			licence,
			limits: [
				{
					key: "a",
					label: "Counted label",
					module: "m",
					limit: null,
					used: 3,
					enforced: true,
				},
				{
					key: "b",
					label: "Empty label",
					module: "m",
					limit: null,
					used: null,
					enforced: false,
				},
				{
					key: "c",
					label: "Allowance label",
					module: "m",
					limit: 25,
					used: null,
					enforced: false,
				},
				{ key: "d", label: "", module: "m", limit: 5, used: 1, enforced: true },
			],
		});
		await screen.findByText("Counted label");
		expect(screen.queryByText(/Empty label/)).toBeNull();
		const allowance = screen
			.getByText("Allowance label (not enforced yet)")
			.closest(".card");
		expect(within(allowance).getByText("25")).toBeInTheDocument();
		expect(allowance).not.toHaveTextContent("0 / 25");
		expect(screen.queryByText("1 / 5")).toBeNull();
	});

	it("shows a trial with days left and a warning style near the end", async () => {
		renderPage({
			...base,
			state: "active",
			trial: true,
			licence: { ...licence, plan: "trial" },
			days_left: { term: 5, document: 5, grace: null },
		});
		const badge = await screen.findByText("Trial, 5 days left");
		expect(badge).toHaveClass("badge-warning");
	});

	it("renders grace with dates and the refresh error", async () => {
		renderPage({
			...base,
			state: "grace",
			licence,
			flags: ["refresh_failing"],
			online: { ...base.online, last_error: "connection refused" },
			days_left: { term: null, document: null, grace: 20 },
		});
		expect(await screen.findByText("Grace period")).toBeInTheDocument();
		expect(screen.getByText(/Your licence expired on/)).toBeInTheDocument();
		expect(screen.getByText("connection refused")).toBeInTheDocument();
		expect(screen.getByText("20 days")).toBeInTheDocument();
	});

	it("renders read-only", async () => {
		renderPage({ ...base, state: "read_only", licence });
		expect(await screen.findByText("Read-only")).toBeInTheDocument();
		expect(
			screen.getByText(
				"PRO modules are read-only. Nothing has been deleted. Core features are unaffected.",
			),
		).toBeInTheDocument();
	});

	it("renders invalid with the mapped reason", async () => {
		renderPage({ ...base, state: "invalid", reason: "wrong_install" });
		expect(await screen.findByText("Not valid")).toBeInTheDocument();
		expect(
			screen.getByText(/issued for a different server/),
		).toBeInTheDocument();
	});

	it("marks a host pill and limit pill as over", async () => {
		renderPage({
			...base,
			state: "active",
			licence,
			seats: {
				...base.seats,
				active_hosts_30d: 260,
				max_hosts: 250,
				over: true,
			},
			limits: [
				{
					key: "eeone",
					label: "Server limit label",
					module: "eeone",
					limit: 3,
					used: 4,
					over: true,
					enforced: true,
				},
				{
					key: "eetwo",
					label: "Second limit label",
					module: "eetwo",
					limit: 2,
					used: null,
					over: false,
					enforced: false,
				},
				{
					key: "eeflag",
					label: "Flag limit label",
					module: "eeone",
					limit: 1,
					used: null,
					over: false,
					enforced: false,
					flag: true,
				},
			],
		});
		expect(
			await screen.findByText(/You are over a licence limit/),
		).toBeInTheDocument();
		expect(screen.getByText("Server limit label")).toBeInTheDocument();
		expect(
			screen.getByText("Second limit label (not enforced yet)"),
		).toBeInTheDocument();
		const flagPill = screen
			.getAllByText("Flag limit label")
			.map((el) => el.closest(".card, button, [class*='rounded']"))
			.find(Boolean);
		expect(within(flagPill).getByText("On")).toBeInTheDocument();
		expect(flagPill).not.toHaveTextContent("not enforced");
	});

	it("shows included usage, with no usage reported and with overage", async () => {
		renderPage({
			...base,
			state: "active",
			licence,
			pools: [
				{
					key: "poolone",
					label: "Pooled lookups",
					module: "eeone",
					included: 30,
					used: null,
					reset_at: null,
					reported_at: null,
					over_by: 0,
				},
				{
					key: "pooltwo",
					label: "Second pool",
					module: "eeone",
					included: 30,
					used: 42,
					reset_at: "2026-12-01T00:00:00Z",
					reported_at: "2026-11-11T00:00:00Z",
					over_by: 12,
				},
				{
					key: "poolthree",
					label: "Uncapped pool",
					module: "eeone",
					included: null,
					used: 7,
					reset_at: null,
					reported_at: "2026-11-11T00:00:00Z",
					over_by: 0,
					unlimited: true,
				},
			],
		});
		expect(await screen.findByText("Included usage")).toBeInTheDocument();
		expect(screen.getByText("No usage reported yet")).toBeInTheDocument();
		expect(screen.getByText(/42 used, resets/)).toBeInTheDocument();
		expect(screen.getByText("Over by 12")).toBeInTheDocument();
		expect(screen.getByText("No monthly limit")).toBeInTheDocument();
		expect(screen.getByText("7 used")).toBeInTheDocument();
	});

	it("shows the env-managed path and no action buttons", async () => {
		renderPage({
			...base,
			state: "active",
			source: "env_file",
			licence: { ...licence, mode: "offline" },
			env_file_path: "/etc/patchmon/licence.pmlic",
			actions: NO_ACTIONS,
		});
		expect(
			await screen.findByText("/etc/patchmon/licence.pmlic"),
		).toBeInTheDocument();
		expect(screen.queryByText("Add or change licence")).not.toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Remove licence" }),
		).not.toBeInTheDocument();
	});

	it("replaces the online form when online activation is off", async () => {
		renderPage({
			...base,
			online: { ...base.online, enabled: false },
			actions: { ...base.actions, activate: false },
		});
		await screen.findByText("Add or change licence");
		fireEvent.click(screen.getByRole("button", { name: "Online" }));
		expect(
			screen.getByText("Online activation is turned off on this server."),
		).toBeInTheDocument();
	});

	it("shows managed text, a payment-details button and no actions in admin mode", async () => {
		auth.hasPermission = (p) =>
			p === "can_manage_billing" || p === "can_manage_license";
		publicSettings.value = { admin_mode: true };
		renderPage({
			...base,
			state: "active",
			source: "provisioned",
			managed: true,
			licence,
			actions: ALL_ACTIONS,
		});
		expect(
			await screen.findByText("Your licence is managed by PatchMon Cloud."),
		).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Manage payment details" }),
		).toBeInTheDocument();
		expect(screen.queryByRole("link", { name: /Billing/ })).toBeNull();
		expect(screen.queryByText("Add or change licence")).not.toBeInTheDocument();
		expect(
			screen.queryByText("Or start a 14-day PRO trial here"),
		).not.toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Remove licence" }),
		).not.toBeInTheDocument();
	});

	it("links to the client portal, not the payment provider, when billing is in the portal", async () => {
		auth.hasPermission = (p) => p === "can_manage_billing";
		publicSettings.value = { admin_mode: true, billing_portal: true };
		renderPage({
			...base,
			state: "active",
			source: "provisioned",
			managed: true,
			licence,
			actions: {},
		});
		expect(
			await screen.findByRole("link", { name: "Manage billing and licence" }),
		).toHaveAttribute("href", "https://portal.patchmon.net");
		expect(
			screen.queryByRole("button", { name: "Manage payment details" }),
		).toBeNull();
	});

	it("links to the server's own client portal when one is configured", async () => {
		auth.hasPermission = () => true;
		publicSettings.value = {
			admin_mode: true,
			billing_portal: true,
			client_portal_url: "https://portal.dev.example.test",
		};
		renderPage({
			...base,
			state: "active",
			source: "provisioned",
			managed: true,
			licence,
			actions: {},
		});
		expect(
			await screen.findByRole("link", { name: "Manage billing and licence" }),
		).toHaveAttribute("href", "https://portal.dev.example.test");
	});

	it("opens the payment provider's portal from Manage payment details", async () => {
		auth.hasPermission = (p) => p === "can_manage_billing";
		publicSettings.value = { admin_mode: true };
		billingAPI.createPortalSession.mockResolvedValueOnce({
			data: { url: "https://billing.example.invalid/session" },
		});
		const assign = vi.fn();
		const original = window.location;
		Object.defineProperty(window, "location", {
			configurable: true,
			value: { ...original, assign },
		});
		try {
			renderPage({
				...base,
				state: "active",
				source: "provisioned",
				managed: true,
				licence,
				actions: {},
			});
			fireEvent.click(
				await screen.findByRole("button", { name: "Manage payment details" }),
			);
			await waitFor(() =>
				expect(assign).toHaveBeenCalledWith(
					"https://billing.example.invalid/session",
				),
			);
		} finally {
			Object.defineProperty(window, "location", {
				configurable: true,
				value: original,
			});
		}
	});

	it("shows a billing-only role the billing pointer and nothing that needs the licence", async () => {
		auth.hasPermission = (p) => p === "can_manage_billing";
		publicSettings.value = { admin_mode: true };
		renderPage({ ...base, actions: ALL_ACTIONS });
		expect(
			await screen.findByRole("button", { name: "Manage payment details" }),
		).toBeInTheDocument();
		expect(licenseAPI.getStatus).not.toHaveBeenCalled();
		expect(screen.queryByText("Add or change licence")).toBeNull();
		expect(screen.queryByText("Or start a 14-day PRO trial here")).toBeNull();
		expect(screen.queryByText("Error loading licence")).toBeNull();
	});

	it("hides billing pointers from a licence-only role in admin mode", async () => {
		auth.hasPermission = (p) => p === "can_manage_license";
		publicSettings.value = { admin_mode: true };
		renderPage({ ...base, state: "active", licence, actions: {} });
		expect(await screen.findByText("Modules")).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Manage payment details" }),
		).toBeNull();
	});

	it("refetches entitlements only when they disagree with the status", async () => {
		const cached = {
			data: { state: "active", licence_id: "lic_1", modules: {} },
		};
		licenseAPI.getEntitlements
			.mockResolvedValueOnce(cached)
			.mockResolvedValueOnce(cached)
			.mockResolvedValueOnce(cached);
		renderPage({ ...base, state: "active", licence, actions: {} });
		expect(await screen.findByText("Modules")).toBeInTheDocument();
		await waitFor(() =>
			expect(licenseAPI.getEntitlements).toHaveBeenCalledTimes(1),
		);
		licenseAPI.getEntitlements.mockClear();
		renderPage({
			...base,
			state: "active",
			licence: { ...licence, licence_id: "lic_2" },
			actions: {},
		});
		await waitFor(() =>
			expect(licenseAPI.getEntitlements).toHaveBeenCalledTimes(2),
		);
	});

	it("shows no billing pointer on a self-hosted install", async () => {
		auth.hasPermission = () => true;
		publicSettings.value = { admin_mode: false };
		renderPage({
			...base,
			state: "active",
			source: "online",
			licence,
			actions: {},
		});
		await waitFor(() => expect(licenseAPI.getStatus).toHaveBeenCalled());
		expect(await screen.findByText("Modules")).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Manage payment details" }),
		).toBeNull();
		expect(
			screen.queryByRole("link", { name: "Manage billing and licence" }),
		).toBeNull();
	});

	it("shows the error panel and retries", async () => {
		licenseAPI.getStatus.mockRejectedValueOnce({
			response: { status: 500, data: { error: "boom" } },
		});
		const queryClient = new QueryClient({
			defaultOptions: { queries: { retry: false } },
		});
		render(
			<QueryClientProvider client={queryClient}>
				<MemoryRouter>
					<SettingsLicence />
				</MemoryRouter>
			</QueryClientProvider>,
		);
		expect(
			await screen.findByText("Error loading licence"),
		).toBeInTheDocument();
		licenseAPI.getStatus.mockResolvedValue({ data: base });
		fireEvent.click(screen.getByRole("button", { name: "Try again" }));
		expect(await screen.findByText("Community")).toBeInTheDocument();
	});

	it("wraps the install ID instead of truncating it", async () => {
		renderPage(base);
		const id = await screen.findByText(base.install.install_id);
		expect(id).toHaveClass("break-all");
		expect(id.className).not.toMatch(/truncate/);
	});
});

describe("SettingsLicence actions", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		auth.hasPermission = (p) => p === "can_manage_license";
		publicSettings.value = { admin_mode: false };
	});

	it("activates a key, toasts and invalidates the licence queries", async () => {
		licenseAPI.activate.mockResolvedValue({ data: base });
		const { queryClient } = renderPage(base);
		const spy = vi.spyOn(queryClient, "invalidateQueries");
		fireEvent.change(await screen.findByLabelText("Licence key"), {
			target: { value: "  PMK1-AAAA  " },
		});
		fireEvent.click(screen.getByRole("button", { name: "Activate" }));
		await waitFor(() =>
			expect(toast.success).toHaveBeenCalledWith("Licence activated"),
		);
		expect(licenseAPI.activate).toHaveBeenCalledWith("PMK1-AAAA");
		expect(spy).toHaveBeenCalledWith({ queryKey: ["license"] });
	});

	it("maps an activation error code to friendly text", async () => {
		licenseAPI.activate.mockRejectedValue({
			response: {
				status: 409,
				data: { error: "raw", code: "licence_bound_elsewhere" },
			},
		});
		renderPage(base);
		fireEvent.change(await screen.findByLabelText("Licence key"), {
			target: { value: "PMK1-AAAA" },
		});
		fireEvent.click(screen.getByRole("button", { name: "Activate" }));
		await waitFor(() =>
			expect(toast.error).toHaveBeenCalledWith(
				expect.stringMatching(/already in use on another server/),
			),
		);
	});

	it("uploads a licence file read in the browser", async () => {
		licenseAPI.upload.mockResolvedValue({ data: base });
		renderPage(base);
		await screen.findByText("Add or change licence");
		fireEvent.click(screen.getByRole("button", { name: "Offline" }));
		const file = new File(['{"licence":"x"}'], "a.pmlic", {
			type: "application/json",
		});
		fireEvent.change(screen.getByTestId("licence-file-input"), {
			target: { files: [file] },
		});
		await waitFor(() =>
			expect(licenseAPI.upload).toHaveBeenCalledWith('{"licence":"x"}'),
		);
	});

	it("refuses a licence file over 16 KiB without uploading", async () => {
		renderPage(base);
		await screen.findByText("Add or change licence");
		fireEvent.click(screen.getByRole("button", { name: "Offline" }));
		const file = new File(["x".repeat(MAX_LICENCE_FILE_BYTES + 1)], "a.pmlic");
		fireEvent.change(screen.getByTestId("licence-file-input"), {
			target: { files: [file] },
		});
		await waitFor(() => expect(toast.error).toHaveBeenCalled());
		expect(licenseAPI.upload).not.toHaveBeenCalled();
	});

	it("removes the licence only after a danger confirm", async () => {
		confirm.mockResolvedValueOnce(false);
		renderPage({ ...base, state: "active", licence, actions: ALL_ACTIONS });
		fireEvent.click(
			await screen.findByRole("button", { name: "Remove licence" }),
		);
		await waitFor(() => expect(confirm).toHaveBeenCalled());
		expect(confirm.mock.calls[0][0]).toMatchObject({
			variant: "danger",
			confirmLabel: "Remove licence",
		});
		expect(licenseAPI.release).not.toHaveBeenCalled();
	});

	it("offers a local-only removal when the licence service is unreachable", async () => {
		confirm.mockResolvedValue(true);
		licenseAPI.release
			.mockRejectedValueOnce({
				response: {
					status: 502,
					data: { error: "x", code: "license_server_unreachable" },
				},
			})
			.mockResolvedValueOnce({ data: base });
		renderPage({ ...base, state: "active", licence, actions: ALL_ACTIONS });
		fireEvent.click(
			await screen.findByRole("button", { name: "Remove licence" }),
		);
		await waitFor(() =>
			expect(toast.success).toHaveBeenCalledWith(
				"Licence removed from this server",
			),
		);
		expect(confirm).toHaveBeenCalledTimes(2);
		expect(confirm.mock.calls[1][0]).toMatchObject({
			confirmLabel: "Remove from this server only",
			variant: "danger",
		});
		expect(licenseAPI.release).toHaveBeenNthCalledWith(1, false);
		expect(licenseAPI.release).toHaveBeenNthCalledWith(2, true);
	});

	it("runs the trial email then code flow", async () => {
		licenseAPI.startTrial.mockResolvedValue({
			data: {
				trial_request_id: "t1",
				verification_expires_at: new Date(Date.now() + 900000).toISOString(),
				code_length: 6,
			},
		});
		licenseAPI.verifyTrial.mockResolvedValue({ data: base });
		renderPage(base);
		fireEvent.change(await screen.findByLabelText("Email"), {
			target: { value: "admin@example.com" },
		});
		fireEvent.click(screen.getByRole("button", { name: "Send code" }));
		const codeInput = await screen.findByLabelText("Verification code");
		expect(screen.getByText("Enter the code we emailed")).toBeInTheDocument();
		expect(screen.getByText("admin@example.com")).toBeInTheDocument();
		const start = screen.getByRole("button", { name: "Start trial" });
		expect(start).toBeDisabled();
		fireEvent.change(codeInput, { target: { value: "12a3456" } });
		expect(codeInput).toHaveValue("123456");
		fireEvent.click(start);
		await waitFor(() =>
			expect(licenseAPI.verifyTrial).toHaveBeenCalledWith("123456"),
		);
		await waitFor(() =>
			expect(toast.success).toHaveBeenCalledWith("Trial started"),
		);
	});

	it("goes back to the email step when the code has expired", async () => {
		licenseAPI.verifyTrial.mockRejectedValue({
			response: { status: 410, data: { code: "verification_expired" } },
		});
		renderPage({
			...base,
			pending_trial: {
				email: "admin@example.com",
				expires_at: new Date(Date.now() + 60000).toISOString(),
			},
		});
		fireEvent.change(await screen.findByLabelText("Verification code"), {
			target: { value: "123456" },
		});
		fireEvent.click(screen.getByRole("button", { name: "Start trial" }));
		expect(await screen.findByLabelText("Email")).toHaveValue(
			"admin@example.com",
		);
	});

	const pendingStatus = {
		...base,
		actions: { ...base.actions, trial: false },
		pending_trial: {
			email: "admin@example.com",
			expires_at: new Date(Date.now() + 600000).toISOString(),
			code_length: 6,
		},
	};

	it("shows the code step for a pending trial even though a new trial is not offered", async () => {
		renderPage(pendingStatus);
		expect(
			await screen.findByText("Enter the code we emailed"),
		).toBeInTheDocument();
		expect(screen.getByText("admin@example.com")).toBeInTheDocument();
		expect(screen.getByText(/It expires in \d+ min, at /)).toBeInTheDocument();
		expect(screen.getByLabelText("Verification code")).toBeInTheDocument();
	});

	it("hides a pending trial when online activation is not available", async () => {
		renderPage({ ...pendingStatus, actions: NO_ACTIONS });
		await screen.findByText("Modules");
		expect(screen.queryByText("Enter the code we emailed")).toBeNull();
	});

	it("resends the code to the same address", async () => {
		licenseAPI.startTrial.mockResolvedValue({
			data: {
				trial_request_id: "t2",
				verification_expires_at: new Date(Date.now() + 900000).toISOString(),
				code_length: 6,
			},
		});
		renderPage(pendingStatus);
		fireEvent.click(await screen.findByRole("button", { name: "Resend code" }));
		await waitFor(() =>
			expect(licenseAPI.startTrial).toHaveBeenCalledWith("admin@example.com"),
		);
		await waitFor(() =>
			expect(toast.success).toHaveBeenCalledWith(
				"Code sent to admin@example.com",
			),
		);
	});

	it("cancels a pending trial and returns to the email step", async () => {
		licenseAPI.cancelTrial.mockResolvedValue({ data: base });
		renderPage(pendingStatus);
		fireEvent.click(await screen.findByRole("button", { name: "Cancel" }));
		await waitFor(() => expect(licenseAPI.cancelTrial).toHaveBeenCalled());
		expect(await screen.findByLabelText("Email")).toHaveValue(
			"admin@example.com",
		);
	});

	it("follows a refetch that clears the pending trial", async () => {
		const { queryClient } = renderPage(pendingStatus);
		await screen.findByText("Enter the code we emailed");
		act(() => {
			queryClient.setQueryData(["license", "status"], base);
		});
		expect(await screen.findByLabelText("Email")).toBeInTheDocument();
		expect(screen.queryByText("Enter the code we emailed")).toBeNull();
	});

	it("reports a failed cancel through a toast", async () => {
		licenseAPI.cancelTrial.mockRejectedValue({
			response: {
				status: 403,
				data: { code: "license_managed", error: "Managed elsewhere" },
			},
		});
		renderPage(pendingStatus);
		fireEvent.click(await screen.findByRole("button", { name: "Cancel" }));
		await waitFor(() => expect(toast.error).toHaveBeenCalled());
		expect(screen.getByLabelText("Verification code")).toBeInTheDocument();
	});

	it("renders module rows as a desktop table and mobile cards", async () => {
		const { container } = renderPage(base);
		await screen.findByText("Modules");
		const table = container.querySelector("table");
		const headers = within(table)
			.getAllByRole("columnheader")
			.map((th) => th.textContent);
		expect(headers).toEqual(["Module", "Edition", "Status", "Source"]);
		expect(container.querySelector(".md\\:hidden")).not.toBeNull();
	});
});

describe("licence signup link", () => {
	it("makes a 43-character base64url state with no padding", () => {
		const a = newSignupState();
		const b = newSignupState();
		expect(a).toMatch(/^[A-Za-z0-9_-]{43}$/);
		expect(a).not.toBe(b);
	});

	it("adds hosts and macs only when they are whole numbers", () => {
		const base =
			"https://portal.example.invalid/customer-signup?product=patchmon&intent=selfhosted&install=i&return=r&state=s";
		expect(
			signupURL("https://portal.example.invalid", "i", "r", "s", {
				hosts: 12,
				macs: 3,
			}),
		).toBe(`${base}&hosts=12&macs=3`);
		expect(
			signupURL("https://portal.example.invalid", "i", "r", "s", { hosts: 0 }),
		).toBe(`${base}&hosts=0`);
		expect(
			signupURL("https://portal.example.invalid", "i", "r", "s", {
				hosts: 1.5,
				macs: "4",
			}),
		).toBe(base);
		expect(
			signupURL("https://portal.example.invalid", "i", "r", "s", {
				hosts: undefined,
				macs: null,
			}),
		).toBe(base);
		expect(signupURL("https://portal.example.invalid", "i", "r", "s")).toBe(
			base,
		);
	});

	it("clamps hosts and macs to 0..100000", () => {
		const url = new URL(
			signupURL("https://portal.example.invalid", "i", "r", "s", {
				hosts: 250000,
				macs: -2,
			}),
		);
		expect(url.searchParams.get("hosts")).toBe("100000");
		expect(url.searchParams.get("macs")).toBe("0");
		expect(
			new URL(
				signupURL("https://portal.example.invalid", "i", "r", "s", {
					hosts: 100000,
				}),
			).searchParams.get("hosts"),
		).toBe("100000");
	});

	it("takes hosts from the 30-day seats and macs from the enrolled macOS agents", () => {
		expect(
			installUsage({
				seats: { active_hosts_30d: 12, macos_agents: 3 },
				limits: [{ key: "macos", used: 9 }],
			}),
		).toEqual({ hosts: 12, macs: 3 });
		expect(
			installUsage({ seats: { active_hosts_30d: 12, macos_agents: 0 } }),
		).toEqual({ hosts: 12, macs: 0 });
		expect(installUsage({ seats: {}, limits: [] })).toEqual({
			hosts: undefined,
			macs: undefined,
		});
	});

	it("URL-encodes every value", () => {
		const href = signupURL(
			"https://portal.example.invalid",
			"id with space&x=1",
			"https://pm.example.invalid/a?b=c&d",
			"s_t-ate",
		);
		expect(href).toBe(
			"https://portal.example.invalid/customer-signup?product=patchmon&intent=selfhosted&install=id+with+space%26x%3D1&return=https%3A%2F%2Fpm.example.invalid%2Fa%3Fb%3Dc%26d&state=s_t-ate",
		);
	});
});

describe("licence claim links", () => {
	const CODE = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB";
	const STATE = "CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC";
	const INFO = {
		licence_id_hint: "0001",
		licensee: "Example Ltd",
		plan_key: "pro",
		plan_label: "Pro",
		term_end: "2027-12-19T00:00:00Z",
		code_expires_at: "2026-12-19T18:00:00Z",
	};

	beforeEach(() => {
		vi.clearAllMocks();
		auth.hasPermission = (p) => p === "can_manage_license";
		publicSettings.value = { admin_mode: false };
		licenseAPI.getEntitlements.mockResolvedValue({
			data: { state: "unlicensed", modules: {} },
		});
		licenseAPI.redeemClaim.mockResolvedValue({ data: base });
		licenseAPI.inspectClaim.mockResolvedValue({ data: INFO });
		confirm.mockReset();
		sessionStorage.clear();
	});

	it("redeems a fragment claim with a matching state without asking, and clears the fragment", async () => {
		sessionStorage.setItem(SIGNUP_STATE_KEY, STATE);
		renderPage(base, `/settings/licence?tab=x#claim=${CODE}&state=${STATE}`);
		await waitFor(() =>
			expect(licenseAPI.redeemClaim).toHaveBeenCalledWith(CODE, false),
		);
		expect(licenseAPI.inspectClaim).not.toHaveBeenCalled();
		expect(confirm).not.toHaveBeenCalled();
		expect(screen.getByTestId("location").textContent).toBe("?tab=x");
		await waitFor(() =>
			expect(toast.success).toHaveBeenCalledWith("Licence installed"),
		);
		expect(sessionStorage.getItem(SIGNUP_STATE_KEY)).toBeNull();
	});

	it("inspects and asks with the plan and licensee when the state does not match", async () => {
		sessionStorage.setItem(SIGNUP_STATE_KEY, STATE);
		confirm.mockResolvedValue(true);
		renderPage(base, `/settings/licence#claim=${CODE}&state=other`);
		await waitFor(() => expect(confirm).toHaveBeenCalledTimes(1));
		expect(licenseAPI.inspectClaim).toHaveBeenCalledWith(CODE, false);
		const options = confirm.mock.calls[0][0];
		expect(options).toMatchObject({
			title: "Install the Pro licence for Example Ltd?",
			confirmLabel: "Install",
			cancelLabel: "Cancel",
		});
		expect(options.message).toMatch(
			/^Licence ending 0001\. Term ends .*2027\. /,
		);
		expect(options.message).toMatch(
			/Only continue if you started this from the PatchMon portal just now\.$/,
		);
		expect(options.warning).toBeUndefined();
		await waitFor(() =>
			expect(licenseAPI.redeemClaim).toHaveBeenCalledWith(CODE, false),
		);
		expect(screen.getByTestId("location")).toBeEmptyDOMElement();
		expect(sessionStorage.getItem(SIGNUP_STATE_KEY)).toBeNull();
	});

	it("asks for a reconnect fragment with no state, and does nothing on Cancel", async () => {
		sessionStorage.setItem(SIGNUP_STATE_KEY, STATE);
		confirm.mockResolvedValue(false);
		renderPage(base, `/settings/licence#claim=${CODE}`);
		await waitFor(() => expect(confirm).toHaveBeenCalledTimes(1));
		expect(sessionStorage.getItem(SIGNUP_STATE_KEY)).toBeNull();
		expect(licenseAPI.redeemClaim).not.toHaveBeenCalled();
	});

	it("goes to the dashboard after a claim that started in the setup wizard", async () => {
		sessionStorage.setItem(SIGNUP_STATE_KEY, STATE);
		sessionStorage.setItem("patchmon.licence.signup_from_wizard", "1");
		renderPage(base, `/settings/licence#claim=${CODE}&state=${STATE}`);
		await waitFor(() =>
			expect(screen.getByTestId("location")).toHaveAttribute(
				"data-pathname",
				"/",
			),
		);
		expect(
			sessionStorage.getItem("patchmon.licence.signup_from_wizard"),
		).toBeNull();
	});

	it("stays on the Licence page after a claim without the wizard flag", async () => {
		sessionStorage.setItem(SIGNUP_STATE_KEY, STATE);
		renderPage(base, `/settings/licence#claim=${CODE}&state=${STATE}`);
		await waitFor(() =>
			expect(toast.success).toHaveBeenCalledWith("Licence installed"),
		);
		expect(screen.getByTestId("location")).toHaveAttribute(
			"data-pathname",
			"/settings/licence",
		);
	});

	it("asks when nothing was stored", async () => {
		confirm.mockResolvedValue(false);
		renderPage(base, `/settings/licence#claim=${CODE}&state=${STATE}`);
		await waitFor(() => expect(confirm).toHaveBeenCalledTimes(1));
		expect(licenseAPI.redeemClaim).not.toHaveBeenCalled();
	});

	it("warns that a held licence will be replaced", async () => {
		confirm.mockResolvedValue(false);
		renderPage(
			{
				...base,
				state: "active",
				source: "online",
				licence: { ...licence, label: "Cloud Pro" },
			},
			`/settings/licence#claim=${CODE}`,
		);
		await waitFor(() => expect(confirm).toHaveBeenCalledTimes(1));
		expect(confirm.mock.calls[0][0].warning).toBe(
			"This replaces your current licence (Cloud Pro, Example Ltd).",
		);
	});

	it("shows the inspect error and no Install when the link is not usable", async () => {
		licenseAPI.inspectClaim.mockRejectedValue({
			response: {
				status: 410,
				data: {
					code: "claim_used",
					error: "This link has expired or was already used.",
				},
			},
		});
		renderPage(base, `/settings/licence#claim=${CODE}`);
		await waitFor(() => expect(toast.error).toHaveBeenCalled());
		expect(confirm).not.toHaveBeenCalled();
		expect(licenseAPI.redeemClaim).not.toHaveBeenCalled();
	});

	it("ignores a claim in the query string", async () => {
		sessionStorage.setItem(SIGNUP_STATE_KEY, STATE);
		renderPage(base, `/settings/licence?claim=${CODE}&state=${STATE}`);
		await screen.findByText("Modules");
		expect(licenseAPI.inspectClaim).not.toHaveBeenCalled();
		expect(licenseAPI.redeemClaim).not.toHaveBeenCalled();
		expect(sessionStorage.getItem(SIGNUP_STATE_KEY)).toBe(STATE);
	});

	it("clears the stored state before the redeem answers", async () => {
		sessionStorage.setItem(SIGNUP_STATE_KEY, STATE);
		let resolve;
		licenseAPI.redeemClaim.mockReturnValue(
			new Promise((r) => {
				resolve = r;
			}),
		);
		renderPage(base, `/settings/licence#claim=${CODE}&state=${STATE}`);
		await waitFor(() => expect(licenseAPI.redeemClaim).toHaveBeenCalled());
		expect(sessionStorage.getItem(SIGNUP_STATE_KEY)).toBeNull();
		await act(async () => resolve({ data: base }));
	});

	it("reports a used link through a toast", async () => {
		sessionStorage.setItem(SIGNUP_STATE_KEY, STATE);
		licenseAPI.redeemClaim.mockRejectedValue({
			response: {
				status: 410,
				data: {
					code: "claim_used",
					error:
						"This link has expired or was already used. Go back to the PatchMon portal and choose Connect my server again.",
				},
			},
		});
		renderPage(base, `/settings/licence#claim=${CODE}&state=${STATE}`);
		await waitFor(() => expect(toast.error).toHaveBeenCalled());
		expect(sessionStorage.getItem(SIGNUP_STATE_KEY)).toBeNull();
	});

	it("does not install on paste alone", async () => {
		renderPage(base);
		const input = await screen.findByLabelText("Enter claim code");
		fireEvent.paste(input, { clipboardData: { getData: () => CODE } });
		fireEvent.change(input, { target: { value: CODE } });
		expect(licenseAPI.inspectClaim).not.toHaveBeenCalled();
		expect(licenseAPI.redeemClaim).not.toHaveBeenCalled();
	});

	it("inspects and confirms an entered claim code before installing", async () => {
		confirm.mockResolvedValue(true);
		renderPage(base);
		const input = await screen.findByLabelText("Enter claim code");
		fireEvent.change(input, { target: { value: ` ${CODE} ` } });
		fireEvent.click(screen.getByRole("button", { name: "Install" }));
		await waitFor(() =>
			expect(licenseAPI.redeemClaim).toHaveBeenCalledWith(CODE, true),
		);
		expect(licenseAPI.inspectClaim).toHaveBeenCalledWith(CODE, true);
		expect(confirm.mock.calls[0][0].title).toBe(
			"Install the Pro licence for Example Ltd?",
		);
		await waitFor(() => expect(input).toHaveValue(""));
	});

	it("labels the button Checking during inspect and Installing during the redeem", async () => {
		let inspected;
		licenseAPI.inspectClaim.mockReturnValue(
			new Promise((r) => {
				inspected = r;
			}),
		);
		let redeemed;
		licenseAPI.redeemClaim.mockReturnValue(
			new Promise((r) => {
				redeemed = r;
			}),
		);
		confirm.mockResolvedValue(true);
		renderPage(base);
		const input = await screen.findByLabelText("Enter claim code");
		fireEvent.change(input, { target: { value: CODE } });
		fireEvent.click(screen.getByRole("button", { name: "Install" }));
		expect(
			await screen.findByRole("button", { name: "Checking..." }),
		).toBeDisabled();
		await act(async () => inspected({ data: INFO }));
		expect(
			await screen.findByRole("button", { name: "Installing..." }),
		).toBeDisabled();
		await act(async () => redeemed({ data: base }));
		expect(
			await screen.findByRole("button", { name: "Install" }),
		).toBeDisabled();
	});

	it("keeps an entered code when the admin cancels", async () => {
		confirm.mockResolvedValue(false);
		renderPage(base);
		const input = await screen.findByLabelText("Enter claim code");
		fireEvent.change(input, { target: { value: CODE } });
		fireEvent.click(screen.getByRole("button", { name: "Install" }));
		await waitFor(() => expect(confirm).toHaveBeenCalledTimes(1));
		expect(licenseAPI.redeemClaim).not.toHaveBeenCalled();
		expect(input).toHaveValue(CODE);
	});

	it("hides the term countdown on a Community plan licence", async () => {
		renderPage({
			...base,
			state: "active",
			source: "online",
			licence: {
				...licence,
				plan: "community",
				term_end: "2126-12-19T00:00:00Z",
			},
			days_left: { term: 36524, document: 29, grace: null },
		});
		await screen.findByText("Active");
		expect(screen.queryByText(/Licence term ends/)).toBeNull();
		expect(screen.queryByText(/36524 days/)).toBeNull();
	});
});

describe("claim helpers", () => {
	it("reads the claim only from the fragment", () => {
		expect(claimFromHash("#claim=h&state=hs")).toEqual({
			code: "h",
			state: "hs",
		});
		expect(claimFromHash("#claim=h")).toEqual({ code: "h", state: null });
		expect(claimFromHash("#top")).toBeNull();
		expect(claimFromHash("")).toBeNull();
	});

	it("leaves out the term on a Community plan", () => {
		const { message } = claimConfirmOptions(
			{
				licence_id_hint: "7ZQ4",
				licensee: "Example Ltd",
				plan_key: "community",
				plan_label: "Community",
				term_end: "2126-12-19T00:00:00Z",
			},
			{ source: "none" },
		);
		expect(message).toBe(
			"Licence ending 7ZQ4. Only continue if you started this from the PatchMon portal just now.",
		);
	});

	it("falls back to the plan key when there is no plan label", () => {
		expect(
			claimConfirmOptions(
				{ licensee: "Example Ltd", plan_key: "custom", plan_label: null },
				{ source: "none" },
			).title,
		).toBe("Install the Custom licence for Example Ltd?");
		expect(
			claimConfirmOptions(
				{ licensee: "Example Ltd", plan_key: "pro", plan_label: null },
				{ source: "none" },
			).title,
		).toBe("Install the pro licence for Example Ltd?");
	});

	it("falls back to a generic title without plan or licensee", () => {
		expect(claimConfirmOptions({}, { source: "none" }).title).toBe(
			"Install the licence from the PatchMon portal?",
		);
	});
});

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
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import SettingsLicence, {
	claimConfirmOptions,
	claimFromHash,
	installUsage,
	MAX_LICENCE_FILE_BYTES,
	newSignupState,
	SIGNUP_STATE_KEY,
	signupURL,
} from "../../pages/settings/SettingsLicence";
import { licenseAPI } from "../../utils/api";

const toast = vi.hoisted(() => ({
	success: vi.fn(),
	error: vi.fn(),
	warning: vi.fn(),
	info: vi.fn(),
}));
const confirm = vi.hoisted(() => vi.fn());
const auth = vi.hoisted(() => ({
	hasPermission: () => false,
	tenant: { host: "acme.cloud.example.invalid" },
}));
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
	offline_files: true,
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

const openApply = async (tab) => {
	fireEvent.click(await screen.findByRole("button", { name: "Apply licence" }));
	if (tab) fireEvent.click(screen.getByRole("radio", { name: tab }));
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

	it("renders unlicensed as a status bar and the plan comparison", async () => {
		renderPage(base);
		expect(await screen.findByText("Compare plans")).toBeInTheDocument();
		expect(
			screen.getByText(
				"Every core feature is free. A licence adds PRO modules.",
			),
		).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Apply licence" })).toBeEnabled();
		expect(screen.getByRole("button", { name: "Buy PRO" })).toBeEnabled();
		expect(screen.getAllByText("Community (you)").length).toBeGreaterThan(0);
		expect(screen.getByText("hosts, last 30 days")).toBeInTheDocument();
		expect(screen.queryByText("Add or change licence")).toBeNull();
		expect(screen.queryByText(/14-day/)).toBeNull();
		expect(screen.queryByText("Modules")).toBeNull();
		expect(
			screen.queryByRole("button", { name: "Remove licence" }),
		).not.toBeInTheDocument();
	});

	it("puts the plan rows and actions in one table", async () => {
		renderPage(base);
		await screen.findByText("Compare plans");
		for (const text of [
			"Patching and automation",
			"CVE scanning",
			"macOS agent",
			"Support",
			"Unlocked on 25 hosts, 1 scan a day",
			"Packs of 10 hosts, unlimited scans",
			"Standard or Priority",
		]) {
			expect(screen.getAllByText(text).length).toBeGreaterThan(0);
		}
		expect(screen.queryByText(/MSP/)).toBeNull();
		expect(
			screen.getAllByRole("button", { name: "Register free" }).length,
		).toBeGreaterThan(0);
		expect(
			screen.getAllByRole("button", { name: "See prices" }).length,
		).toBeGreaterThan(0);
		expect(screen.queryByText(/£|\$|€/)).toBeNull();
	});

	it("starts the portal signup from Buy PRO, Register free and See prices", async () => {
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
			for (const [index, name] of [
				"Buy PRO",
				"Register free",
				"See prices",
			].entries()) {
				fireEvent.click((await screen.findAllByRole("button", { name }))[0]);
				await waitFor(() => expect(assign).toHaveBeenCalledTimes(index + 1));
			}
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
			const state = new URL(assign.mock.calls[2][0]).searchParams.get("state");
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

	it("offers Manage in portal on a licensed install, falling back to the default portal", async () => {
		publicSettings.value = {
			admin_mode: false,
			client_portal_url: "http://portal.example.invalid",
		};
		renderPage({ ...base, state: "active", source: "online", licence });
		const link = await screen.findByRole("link", { name: "Manage in portal" });
		expect(link).toHaveAttribute("href", "https://portal.patchmon.net");
		expect(link).toHaveAttribute("target", "_blank");
		expect(link).toHaveAttribute("rel", "noopener noreferrer");
		expect(screen.queryByRole("button", { name: "Buy PRO" })).toBeNull();
		expect(screen.getAllByText("PRO (you)").length).toBeGreaterThan(0);
	});

	it("keeps the simpler view on a managed install", async () => {
		renderPage({ ...base, managed: true });
		await screen.findByText("Modules");
		expect(screen.queryByText("Compare plans")).toBeNull();
		expect(screen.queryByRole("button", { name: "Apply licence" })).toBeNull();
		expect(screen.queryByRole("button", { name: "Buy PRO" })).toBeNull();
	});

	it("leaves MSP mode out of the module list, even when the licence carries it", async () => {
		renderPage({
			...base,
			state: "active",
			managed: true,
			licence: { ...licence, plan: "msp", label: undefined },
			modules: [
				...base.modules,
				{
					key: "msp",
					label: "MSP mode",
					ee: true,
					state: "active",
					from: ["licence"],
				},
			],
		});
		await screen.findByText("Modules");
		expect(screen.getAllByText("Server label one").length).toBeGreaterThan(0);
		expect(screen.queryByText("MSP mode")).toBeNull();
		expect(screen.getAllByText(/MSP plan/).length).toBeGreaterThan(0);
	});

	it("shows usage and the free note in the current column", async () => {
		renderPage({
			...base,
			state: "active",
			source: "online",
			licence: { ...licence, plan: "community", label: undefined },
			limits: [
				{
					key: "pmvas",
					label: "Hosts with CVE scanning or macOS",
					module: "pmvas",
					limit: 25,
					used: 18,
					enforced: true,
					external: true,
				},
				{
					key: "pmvas_scans_day",
					label: "CVE scans per host per day",
					module: "pmvas",
					limit: 1,
					used: null,
					enforced: true,
					external: true,
				},
			],
		});
		expect(
			(await screen.findAllByText("18 of 25 hosts used")).length,
		).toBeGreaterThan(0);
		expect(
			screen.getAllByText("Free: one scan per host a day").length,
		).toBeGreaterThan(0);
		expect(
			screen.getAllByText("Community Registered (you)").length,
		).toBeGreaterThan(0);
		expect(screen.queryByRole("button", { name: "Register free" })).toBeNull();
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
		expect(screen.getByText("PRO plan · Example Ltd")).toBeInTheDocument();
		expect(screen.getByText(/364 days left/)).toBeInTheDocument();
		expect(screen.queryByText(/Hosts over the limit/)).toBeNull();
		expect(screen.getByText("Licence key ending 7KQ2")).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Remove licence" }),
		).not.toBeInTheDocument();
		await openApply();
		const remove = within(
			screen.getByRole("dialog", { name: "Apply licence" }),
		).getByRole("button", { name: "Remove licence" });
		expect(remove.className).toContain("text-danger-600");
		expect(remove).toHaveClass("min-h-[44px]", "text-xs");
		expect(remove.className).not.toContain("btn-danger");
	});

	it("hides Remove licence in the dialog when release is not allowed", async () => {
		renderPage({
			...base,
			state: "active",
			licence,
			actions: { ...ALL_ACTIONS, release: false },
		});
		await openApply();
		expect(
			screen.queryByRole("button", { name: "Remove licence" }),
		).not.toBeInTheDocument();
	});

	it("puts CVE live updates and monthly lookups in the plan table, not the status bar", async () => {
		renderPage({
			...base,
			state: "active",
			licence,
			limits: [
				{
					key: "pmvas_live",
					label: "CVE live updates",
					module: "pmvas",
					limit: 0,
					used: null,
					over: false,
					enforced: true,
					flag: true,
				},
			],
			pools: [
				{
					key: "pmvas_lookups_month",
					label: "CVE lookups a month",
					module: "pmvas",
					included: 100000,
					used: 0,
					reset_at: null,
					reported_at: "2026-11-11T00:00:00Z",
					over_by: 0,
				},
				{
					key: "pooltwo",
					label: "Second pool",
					module: "eeone",
					included: 30,
					used: 42,
					reset_at: null,
					reported_at: "2026-11-11T00:00:00Z",
					over_by: 12,
				},
			],
		});
		await screen.findByText("Compare plans");
		expect(screen.getAllByText("CVE live updates").length).toBeGreaterThan(0);
		expect(screen.getAllByText("Off").length).toBeGreaterThan(0);
		expect(screen.getAllByText("0 of 100,000 used").length).toBeGreaterThan(0);
		expect(screen.queryByText("CVE live updates: Off")).toBeNull();
		expect(screen.getByText("Included usage")).toBeInTheDocument();
		expect(screen.getByText("Second pool")).toBeInTheDocument();
		expect(screen.queryByText("100,000 included each month")).toBeNull();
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
		expect(screen.queryByText(/pro plan/i)).not.toBeInTheDocument();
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
		expect(
			await screen.findByText(
				"Priority Support, unlimited tickets, 4-hour response in business hours",
				{ selector: "p" },
			),
		).toBeInTheDocument();
		unmount();
		renderPage({ ...base, state: "active", source: "online", licence });
		await screen.findByText("Active");
		expect(
			screen.queryByText(
				/support tickets|^Priority Support,|^Standard Support,|^Community support$/,
				{ selector: "p" },
			),
		).toBeNull();
	});

	it("states no support allowance for an MSP licence that has ended", async () => {
		renderPage({
			...base,
			state: "read_only",
			source: "online",
			licence: { ...licence, plan: "msp" },
			support_tier: null,
		});
		await screen.findByText("Read-only");
		expect(screen.queryByText(/support tickets/)).toBeNull();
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
		expect(
			(
				await screen.findAllByText("Community", {
					selector: ".badge-secondary",
				})
			).length,
		).toBeGreaterThan(0);
		expect(
			screen.queryByText("Community Registered", {
				selector: "span[class*=badge]",
			}),
		).toBeNull();
	});

	it("replaces the licence service's trial warning with the date and what stops", async () => {
		renderPage({
			...base,
			state: "active",
			trial: true,
			licence: { ...licence, term_end: "2999-01-01T00:00:00Z" },
			online: {
				...base.online,
				notices: [
					{ code: "term_ending", message: "The licence term ends soon." },
				],
			},
		});
		expect(
			await screen.findByText(/^Your PRO trial ends on/),
		).toBeInTheDocument();
		expect(screen.queryByText("The licence term ends soon.")).toBeNull();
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
		await screen.findByText("Compare plans");
		expect(
			screen.queryByText(
				/support tickets|^Priority Support,|^Standard Support,|^Community support$/,
			),
		).toBeNull();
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
			online: { ...base.online, last_error: "unreachable" },
			days_left: { term: null, document: null, grace: 20 },
		});
		expect(await screen.findByText("Grace period")).toBeInTheDocument();
		expect(screen.getByText(/Your licence expired on/)).toBeInTheDocument();
		expect(
			screen.getByText(/The licence service could not be reached/),
		).toBeInTheDocument();
		expect(screen.queryByText("unreachable")).toBeNull();
		expect(screen.getByText("Grace left: 20 days")).toBeInTheDocument();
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

	const PAST = "2020-01-01T00:00:00Z";
	const ZERO = "0001-01-01T00:00:00Z";
	const FUTURE = "2999-01-01T00:00:00Z";

	const expectNoOffers = ({ except } = {}) => {
		for (const name of [
			/^Buy PRO/,
			/^Pay or renew/,
			/^Register free/,
			/^See prices/,
			/^Add packs/,
		]) {
			if (except?.source === name.source) continue;
			expect(screen.queryByRole("button", { name })).toBeNull();
			expect(screen.queryByRole("link", { name })).toBeNull();
		}
		expect(screen.queryByText(/Unlock security on 25 hosts/)).toBeNull();
		expect(screen.queryByText("Waiting for confirmation")).toBeNull();
		expect(
			screen.getByRole("link", { name: "Manage in portal" }),
		).toBeVisible();
		expect(screen.getByRole("button", { name: "Apply licence" })).toBeEnabled();
		expect(
			screen.getByRole("button", { name: "Refresh licence now" }),
		).toBeEnabled();
	};

	it("offers nothing to buy and marks no plan when the licence is not valid", async () => {
		renderPage({
			...base,
			state: "invalid",
			reason: "wrong_install",
			licence: null,
			actions: ALL_ACTIONS,
		});
		expect(await screen.findByText("Not valid")).toBeInTheDocument();
		expectNoOffers();
		expect(screen.queryByText(/\(you\)/)).toBeNull();
		expect(screen.queryByText("Current")).toBeNull();
		fireEvent.click(screen.getByRole("button", { name: "Apply licence" }));
		expect(
			screen.getByRole("button", { name: "Remove licence" }),
		).toBeInTheDocument();
	});

	it.each([
		["Community Registered", { plan: "community" }, {}, "Community Registered"],
		["PRO with paid term left", { term_end: FUTURE }, {}, "PRO"],
		["PRO with no term end", { term_end: undefined }, {}, "PRO"],
		["PRO with a zero term end", { term_end: ZERO }, {}, "PRO"],
		[
			"a trial with a zero term end",
			{ term_end: ZERO },
			{ trial: true },
			"PRO",
		],
		["a trial with term left", { term_end: FUTURE }, { trial: true }, "PRO"],
		[
			"a trial with no term end",
			{ term_end: undefined },
			{ trial: true },
			"PRO",
		],
		[
			"PRO with no licence ID",
			{ plan: "pro", licence_id: undefined, term_end: PAST },
			{},
			"PRO",
		],
		[
			"PRO on a server whose clock went back",
			{ plan: "pro", term_end: PAST },
			{ flags: ["clock_rollback"] },
			"PRO",
		],
	])(
		"offers nothing to buy when %s is read-only",
		async (_n, plan, extra, column) => {
			renderPage({
				...base,
				state: "read_only",
				licence: { ...licence, ...plan },
				actions: ALL_ACTIONS,
				...extra,
			});
			expect(await screen.findByText("Read-only")).toBeInTheDocument();
			expectNoOffers();
			expect(screen.getAllByText(`${column} (you)`).length).toBeGreaterThan(0);
			expect(screen.queryByText("Unlimited hosts, unlimited scans")).toBeNull();
		},
	);

	it.each(["pro", "msp"])(
		"offers Pay or renew for this licence when %s has expired, and waits",
		async (plan) => {
			renderPage({
				...base,
				state: "read_only",
				licence: { ...licence, plan, term_end: PAST },
				actions: ALL_ACTIONS,
			});
			const link = await screen.findByRole("link", { name: /^Pay or renew/ });
			expect(link).toHaveAttribute(
				"href",
				"https://portal.patchmon.net/patchmon/go/invoices?licence=lic_1",
			);
			expect(link).toHaveAttribute("target", "_blank");
			expectNoOffers({ except: /^Pay or renew/ });
			expect(screen.getAllByText("PRO (you)").length).toBeGreaterThan(0);
			expect(screen.queryByText("Unlimited hosts, unlimited scans")).toBeNull();
			fireEvent.click(link);
			expect(screen.getByText("Waiting for confirmation")).toBeInTheDocument();
		},
	);

	it("offers no Buy PRO on a running trial managed by Cloud", async () => {
		publicSettings.value = { admin_mode: true, billing_portal: true };
		renderPage({
			...base,
			state: "active",
			trial: true,
			managed: true,
			licence,
			actions: {},
		});
		expect(
			await screen.findByText("Your licence is managed by PatchMon Cloud."),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Buy PRO" })).toBeNull();
	});

	it("offers no Buy PRO on an active paid licence", async () => {
		renderPage({ ...base, state: "active", licence });
		await screen.findByRole("link", { name: "Manage in portal" });
		expect(screen.queryByRole("button", { name: "Buy PRO" })).toBeNull();
	});

	it.each([
		["ended", "read_only", PAST],
		["is running", "active", FUTURE],
		["is in its grace period", "grace", PAST],
	])(
		"offers Buy PRO, through the signup, when a trial %s",
		async (_n, state, term_end) => {
			const assign = vi.fn();
			const original = window.location;
			Object.defineProperty(window, "location", {
				configurable: true,
				value: { ...original, origin: "https://pm.example.invalid", assign },
			});
			try {
				renderPage({
					...base,
					state,
					trial: true,
					licence: { ...licence, term_end },
					actions: ALL_ACTIONS,
				});
				const button = await screen.findByRole("button", { name: "Buy PRO" });
				fireEvent.click(button);
				await waitFor(() => expect(assign).toHaveBeenCalledTimes(1));
				if (state === "read_only") {
					fireEvent.click(
						screen.getByRole("button", { name: "Register free" }),
					);
					await waitFor(() => expect(assign).toHaveBeenCalledTimes(2));
					const [buy, register] = assign.mock.calls.map(([u]) => new URL(u));
					expect(register.pathname).toBe(buy.pathname);
					expect(register.searchParams.get("install")).toBe(
						buy.searchParams.get("install"),
					);
				} else {
					expectNoOffers({ except: /^Buy PRO/ });
				}
				const url = new URL(assign.mock.calls[0][0]);
				expect(url.pathname).toBe("/customer-signup");
				expect(url.searchParams.get("install")).toBe(base.install.install_id);
				expect(screen.queryByText("Waiting for confirmation")).toBeNull();
			} finally {
				Object.defineProperty(window, "location", {
					configurable: true,
					value: original,
				});
				sessionStorage.clear();
			}
		},
	);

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
		await openApply("Licence key");
		expect(
			screen.getByText("Online activation is turned off on this server."),
		).toBeInTheDocument();
		fireEvent.click(screen.getByRole("radio", { name: "Claim code" }));
		expect(
			screen.getByText("Online activation is turned off on this server."),
		).toBeInTheDocument();
	});

	it("shows managed text, no billing card and no actions in admin mode", async () => {
		auth.hasPermission = (p) =>
			p === "can_manage_billing" || p === "can_manage_license";
		publicSettings.value = { admin_mode: true, billing_portal: false };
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
			screen.queryByRole("button", { name: "Manage payment details" }),
		).toBeNull();
		expect(screen.queryByText("Add or change licence")).not.toBeInTheDocument();
		expect(
			screen.queryByText("Or start a 14-day PRO trial here"),
		).not.toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Remove licence" }),
		).not.toBeInTheDocument();
	});

	describe("on Cloud, with no room beside the values", () => {
		const cloudStatus = (extra = {}) => ({
			...base,
			state: "active",
			source: "provisioned",
			managed: true,
			licence: { ...licence, plan: "cloud_free" },
			seats: { ...base.seats, active_hosts_30d: 0, max_hosts: 10 },
			...extra,
		});
		const limit = (key, label, value, used, extra) => ({
			key,
			label,
			module: "pmvas",
			limit: value,
			used,
			over: false,
			enforced: true,
			...extra,
		});

		beforeEach(() => {
			publicSettings.value = { admin_mode: true, billing_portal: true };
			vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(5);
			vi.spyOn(
				HTMLElement.prototype,
				"getBoundingClientRect",
			).mockImplementation(function () {
				const width = this.textContent.length * 7;
				return { width, height: 20, top: 0, left: 0, right: width, bottom: 20 };
			});
		});
		afterEach(() => vi.restoreAllMocks());

		const figures = {
			unshared: [
				limit("pmvas", "Hosts with CVE scanning", null, 3),
				limit("macos", "macOS agents", null, 2),
			],
			shared: [
				limit("pmvas", "Hosts with CVE scanning or macOS", 25, 4, {
					parts: [
						{ key: "pmvas", label: "Hosts with CVE scanning", used: 3 },
						{ key: "macos", label: "macOS agents", used: 2 },
					],
				}),
			],
		};

		it("shows two separate figures and no shared allowance on a licence without one", async () => {
			renderPage(cloudStatus({ limits: figures.unshared }));
			for (const [label, value] of [
				["Hosts with CVE scanning", "3"],
				["macOS agents", "2"],
			]) {
				const tile = (await screen.findByText(label)).parentElement;
				expect(within(tile).getByText(value)).toBeInTheDocument();
			}
			expect(screen.queryByText("Hosts with CVE scanning or macOS")).toBeNull();
			expect(
				screen.getByText("A Mac with CVE scanning is in both figures."),
			).toBeInTheDocument();
		});

		it("shows the shared allowance with both figures and says what counts once", async () => {
			renderPage(cloudStatus({ limits: figures.shared }));
			for (const [label, value] of [
				["Hosts with CVE scanning or macOS", "4 / 25"],
				["Hosts with CVE scanning", "3"],
				["macOS agents", "2"],
			]) {
				const tile = (await screen.findByText(label)).parentElement;
				expect(within(tile).getByText(value)).toBeInTheDocument();
			}
			expect(
				screen.getByText(
					"A Mac with CVE scanning is in both figures, but uses one place of the shared allowance.",
				),
			).toBeInTheDocument();
		});

		it("explains nothing while there are no Macs", async () => {
			renderPage(
				cloudStatus({
					limits: [
						figures.unshared[0],
						limit("macos", "macOS agents", null, 0),
					],
				}),
			);
			await screen.findByText("macOS agents");
			expect(screen.queryByText(/is in both figures/)).toBeNull();
		});

		it.each([
			[true, "Coming soon"],
			[undefined, "On"],
		])(
			"shows live updates, feed not answering: %s, as %s",
			async (coming_soon, text) => {
				renderPage(
					cloudStatus({
						limits: [
							limit("pmvas_live", "CVE live updates", 1, null, {
								flag: true,
								coming_soon,
							}),
						],
					}),
				);
				const tile = (await screen.findByText("CVE live updates"))
					.parentElement;
				expect(within(tile).getByText(text)).toBeInTheDocument();
			},
		);

		it.each([false, true])(
			"keeps every tile's label, over the limit: %s",
			async (over) => {
				renderPage(
					cloudStatus({
						seats: {
							...base.seats,
							active_hosts_30d: over ? 12 : 0,
							max_hosts: 10,
							over,
						},
						limits: [
							limit(
								"pmvas",
								"Hosts with CVE scanning or macOS",
								10,
								over ? 12 : 0,
								{ over },
							),
							limit("pmvas_scans_day", "CVE scans per host per day", 1, null),
							limit("pmvas_live", "CVE live updates", 0, null, { flag: true }),
							limit("later", "Later limit", 5, 1, { enforced: false }),
						],
						days_left: { term: null, document: null, grace: 3 },
					}),
				);
				await screen.findByText("Hosts, last 30 days");
				for (const label of [
					"Hosts, last 30 days",
					"Hosts with CVE scanning or macOS",
					"CVE scans per host per day",
					"CVE live updates",
					"Later limit (not enforced yet)",
					"Grace left",
				]) {
					const shown = screen.getAllByText(label);
					expect(shown).toHaveLength(1);
					expect(shown[0]).not.toHaveClass("sr-only");
					expect(shown[0].closest("[aria-hidden]")).toBeNull();
				}
			},
		);

		it.each([
			[true, 14, false],
			[true, 4, false],
			[true, 3, true],
			[true, 0, true],
			[true, 0, false, "2020-01-01T00:00:00Z"],
			[true, null, false],
			[false, 14, true],
		])(
			"trial %s with %s days left shows the term notice: %s",
			async (trial, term, shown, term_end = "2999-01-01T00:00:00Z") => {
				renderPage(
					cloudStatus({
						trial,
						licence: { ...licence, plan: "cloud_paid", term_end },
						days_left: { term, document: null, grace: null },
						online: {
							...base.online,
							notices: [
								{ code: "term_ending", message: "The licence term ends soon." },
								{ code: "other", message: "Another notice." },
							],
						},
					}),
				);
				await screen.findByText("Another notice.");
				expect(
					screen.queryAllByText("The licence term ends soon."),
				).toHaveLength(shown ? 1 : 0);
			},
		);

		it("groups the thousands in included usage", async () => {
			renderPage(
				cloudStatus({
					pools: [
						{
							key: "pmvas_lookups_month",
							label: "CVE lookups per month",
							included: 100000,
							used: 123456,
							over_by: 23456,
							reset_at: null,
						},
					],
				}),
			);
			expect(
				await screen.findByText("100,000 included each month"),
			).toBeInTheDocument();
			expect(screen.getByText("123,456 used")).toBeInTheDocument();
			expect(screen.getByText("Over by 23,456")).toBeInTheDocument();
		});
	});

	it("shows a billing-only role on Cloud its plan and a link to Billing, without the licence status", async () => {
		auth.hasPermission = (p) => p === "can_manage_billing";
		publicSettings.value = { admin_mode: true, billing_portal: false };
		licenseAPI.getEntitlements.mockResolvedValue({
			data: {
				state: "active",
				cloud: true,
				plan: "cloud_paid",
				label: "Cloud Pro",
			},
		});
		renderPage({ ...base, actions: ALL_ACTIONS });
		expect(await screen.findByText("Cloud Pro")).toBeInTheDocument();
		expect(screen.getByRole("link", { name: "Open Billing" })).toHaveAttribute(
			"href",
			"/settings/billing",
		);
		expect(licenseAPI.getStatus).not.toHaveBeenCalled();
		expect(screen.queryByRole("link", { name: /Add packs/ })).toBeNull();
		expect(screen.queryByText("Error loading licence")).toBeNull();
	});

	it("shows a billing-only role an error with retry when the plan cannot be loaded", async () => {
		auth.hasPermission = (p) => p === "can_manage_billing";
		publicSettings.value = { admin_mode: true };
		licenseAPI.getEntitlements.mockRejectedValue(new Error("500"));
		renderPage(base);
		expect(
			await screen.findByText("Error loading licence"),
		).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Try again" })).toBeEnabled();
	});

	it("shows 10 hosts and Add packs on Cloud Free", async () => {
		publicSettings.value = { admin_mode: true, billing_portal: true };
		licenseAPI.getEntitlements.mockResolvedValue({
			data: {
				state: "active",
				cloud: true,
				plan: "cloud_free",
				label: "Cloud Free",
			},
		});
		renderPage({
			...base,
			state: "active",
			source: "provisioned",
			managed: true,
			licence: { ...licence, plan: "cloud_free" },
			seats: { ...base.seats, max_hosts: 10 },
			support_tier: "community",
		});
		expect(
			await screen.findByText("6 support tickets a year, best effort"),
		).toBeInTheDocument();
		expect(
			await screen.findByText(
				"Your plan includes 10 hosts. Add packs to cover more.",
			),
		).toBeInTheDocument();
		expect(screen.getByRole("link", { name: /Add packs/ })).toHaveAttribute(
			"href",
			"https://portal.patchmon.net/patchmon/go/add-packs?workspace=acme.cloud.example.invalid",
		);
	});

	it.each([
		[
			"the licence's own number",
			[{ key: "pmvas", label: "Hosts", limit: 40, used: 3 }],
			40,
		],
		["25 when the licence gives none", [], 25],
	])(
		"tells Community Registered what is unlocked, with %s, and opens Add packs",
		async (_name, limits, hosts) => {
			renderPage({
				...base,
				state: "active",
				source: "online",
				licence: { ...licence, plan: "community" },
				limits,
			});
			expect(
				await screen.findByText(`Security is unlocked on ${hosts} hosts`),
			).toBeInTheDocument();
			expect(screen.getByText("Add packs to cover more.")).toBeInTheDocument();
			const link = screen.getByRole("link", { name: /Add packs/ });
			expect(link).toHaveAttribute(
				"href",
				"https://portal.patchmon.net/patchmon/go/add-packs?licence=lic_1",
			);
			fireEvent.click(link);
			expect(screen.getByText("Waiting for confirmation")).toBeInTheDocument();
		},
	);

	it.each([
		["no licence", { state: "unlicensed" }, true],
		["an active trial", { state: "active", trial: true }, false],
		[
			"an ended trial",
			{
				state: "read_only",
				trial: true,
				licence: { ...licence, term_end: "2020-01-01T00:00:00Z" },
			},
			true,
		],
		[
			"a trial that is read-only before its term ends",
			{
				state: "read_only",
				trial: true,
				licence: { ...licence, term_end: "2999-01-01T00:00:00Z" },
			},
			false,
		],
		[
			"Community Registered",
			{ state: "active", licence: { ...licence, plan: "community" } },
			false,
		],
		["active PRO", { state: "active" }, false],
		[
			"an ended PRO licence",
			{
				state: "read_only",
				licence: { ...licence, term_end: "2020-01-01T00:00:00Z" },
			},
			false,
		],
		["a licence that is not valid", { state: "invalid", licence: null }, false],
		[
			"a suspended licence",
			{
				state: "active",
				refused_renewal: {
					reason: "suspended",
					features_active: true,
					features_end: null,
				},
			},
			false,
		],
		[
			"a suspended trial past its term",
			{
				state: "read_only",
				trial: true,
				licence: { ...licence, term_end: "2020-01-01T00:00:00Z" },
				refused_renewal: {
					reason: "suspended",
					features_active: false,
					features_end: null,
				},
			},
			false,
		],
	])(
		"offers free registration with %s only when due",
		async (_name, extra, offered) => {
			renderPage({
				...base,
				...(extra.state === "unlicensed"
					? {}
					: { licence, actions: ALL_ACTIONS }),
				...extra,
			});
			await screen.findByText("Compare plans");
			const buttons = screen.queryAllByRole("button", {
				name: "Register free",
			});
			expect(buttons.length > 0).toBe(offered);
			for (const button of buttons) expect(button).toBeEnabled();
			if (!offered) expect(screen.queryByText(/for free/)).toBeNull();
		},
	);

	it("refetches entitlements only when they disagree with the status", async () => {
		const cached = {
			data: { state: "active", licence_id: "lic_1", modules: {} },
		};
		licenseAPI.getEntitlements
			.mockResolvedValueOnce(cached)
			.mockResolvedValueOnce(cached)
			.mockResolvedValueOnce(cached);
		renderPage({ ...base, state: "active", licence, actions: {} });
		expect(await screen.findByText("Compare plans")).toBeInTheDocument();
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

	it("keeps Refresh licence now disabled while a dismissed wait is still refreshing", async () => {
		let finish;
		licenseAPI.refresh.mockReturnValueOnce(
			new Promise((resolve) => {
				finish = resolve;
			}),
		);
		renderPage({
			...base,
			state: "active",
			source: "online",
			licence: { ...licence, plan: "community" },
			actions: ALL_ACTIONS,
		});
		fireEvent.click(await screen.findByRole("link", { name: /^Add packs/ }));
		const button = screen.getByRole("button", { name: "Refresh licence now" });
		expect(button).toBeEnabled();
		fireEvent.click(screen.getByRole("button", { name: "Check now" }));
		fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
		expect(screen.queryByText("Waiting for confirmation")).toBeNull();
		await waitFor(() => expect(licenseAPI.refresh).toHaveBeenCalledTimes(1));
		expect(button).toBeDisabled();
		await act(async () => finish({ data: {} }));
		await waitFor(() => expect(button).toBeEnabled());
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
		expect(await screen.findByText("Compare plans")).toBeInTheDocument();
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

	it("opens Apply licence as a dialog with three tabs and closes on Escape", async () => {
		renderPage(base);
		await openApply();
		const dialog = screen.getByRole("dialog", { name: "Apply licence" });
		const group = within(dialog).getByRole("radiogroup", {
			name: "How to apply the licence",
		});
		expect(
			within(group)
				.getAllByRole("radio")
				.map((r) => r.textContent),
		).toEqual(["Licence key", "Offline file", "Claim code"]);
		const keyTab = within(group).getByRole("radio", { name: "Licence key" });
		expect(keyTab).toHaveAttribute("aria-checked", "true");
		fireEvent.keyDown(keyTab, { key: "ArrowRight" });
		expect(
			within(group).getByRole("radio", { name: "Offline file" }),
		).toHaveAttribute("aria-checked", "true");
		expect(
			within(dialog).getByRole("button", { name: /Download licence request/ }),
		).toBeInTheDocument();
		fireEvent.keyDown(document, { key: "Escape" });
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
	});

	it("ignores a claim check that finishes after the dialog closed", async () => {
		let inspected;
		licenseAPI.inspectClaim.mockReturnValue(
			new Promise((r) => {
				inspected = r;
			}),
		);
		renderPage(base);
		await openApply("Claim code");
		fireEvent.change(screen.getByLabelText("Enter claim code"), {
			target: { value: "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB" },
		});
		fireEvent.click(screen.getByRole("button", { name: "Install" }));
		fireEvent.keyDown(document, { key: "Escape" });
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
		await act(async () =>
			inspected({ data: { licensee: "Example Ltd", plan_label: "Pro" } }),
		);
		expect(confirm).not.toHaveBeenCalled();
		expect(licenseAPI.redeemClaim).not.toHaveBeenCalled();
	});

	it("sends a licensed install to the portal's self-service for its licence from See prices", async () => {
		publicSettings.value = {
			admin_mode: false,
			client_portal_url: "https://portal.example.invalid/",
		};
		renderPage({
			...base,
			state: "active",
			source: "online",
			licence: { ...licence, plan: "community", label: undefined },
		});
		const links = await screen.findAllByRole("link", { name: "See prices" });
		for (const link of links) {
			expect(link).toHaveAttribute(
				"href",
				"https://portal.example.invalid/patchmon/self-hosted/setup?licence=lic_1",
			);
			expect(link).toHaveAttribute("target", "_blank");
			expect(link).toHaveAttribute("rel", "noopener noreferrer");
		}
		expect(screen.queryByRole("button", { name: "See prices" })).toBeNull();
	});

	it("shows the licence's real CVE numbers when PRO is current and marks an overage", async () => {
		renderPage({
			...base,
			state: "active",
			source: "online",
			licence,
			limits: [
				{
					key: "pmvas",
					label: "Hosts with CVE scanning or macOS",
					module: "pmvas",
					limit: 40,
					used: 44,
					over: true,
					enforced: true,
					external: true,
				},
				{
					key: "pmvas_scans_day",
					label: "CVE scans per host per day",
					module: "pmvas",
					limit: 3,
					used: null,
					enforced: true,
					external: true,
				},
			],
		});
		expect(
			(
				await screen.findAllByText(
					"40 hosts including Macs, 3 scans per host a day",
				)
			).length,
		).toBeGreaterThan(0);
		const used = screen.getAllByText("44 of 40 hosts used");
		expect(used[0]).toHaveClass("text-danger-600");
		expect(
			screen.getAllByText("3 scans per host a day").length,
		).toBeGreaterThan(0);
	});

	it("offers no Apply licence when nothing can be applied", async () => {
		renderPage({ ...base, actions: NO_ACTIONS });
		await screen.findByText("Compare plans");
		expect(screen.queryByRole("button", { name: "Apply licence" })).toBeNull();
	});

	it("activates a key, toasts and invalidates the licence queries", async () => {
		licenseAPI.activate.mockResolvedValue({ data: base });
		const { queryClient } = renderPage(base);
		const spy = vi.spyOn(queryClient, "invalidateQueries");
		await openApply();
		fireEvent.change(await screen.findByLabelText("Licence key"), {
			target: { value: "  PMK1-AAAA  " },
		});
		fireEvent.click(screen.getByRole("button", { name: "Activate" }));
		await waitFor(() =>
			expect(toast.success).toHaveBeenCalledWith("Licence activated"),
		);
		expect(licenseAPI.activate).toHaveBeenCalledWith("PMK1-AAAA");
		expect(spy).toHaveBeenCalledWith({ queryKey: ["license"] });
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
	});

	it("maps an activation error code to friendly text", async () => {
		licenseAPI.activate.mockRejectedValue({
			response: {
				status: 409,
				data: { error: "raw", code: "licence_bound_elsewhere" },
			},
		});
		renderPage(base);
		await openApply();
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

	const offlineStatus = (days, over) => ({
		...base,
		state: "active",
		source: "file",
		licence: {
			...licence,
			mode: "offline",
			expires: new Date(Date.now() + days * 86400000).toISOString(),
			term_end: new Date(Date.now() + 400 * 86400000).toISOString(),
		},
		days_left: { term: 400, document: days, grace: null },
		modules: [
			{ key: "pmvas", label: "CVE scanning", ee: true, state: "active" },
		],
		...over,
	});

	it("warns from 30 days before an offline licence file ends", async () => {
		renderPage(offlineStatus(30));
		expect(
			await screen.findByText(
				/^Your offline licence file ends on .* To get a new one, choose Apply licence/,
			),
		).toBeInTheDocument();
	});

	it("does not warn earlier, or about an online licence", async () => {
		const { unmount } = renderPage(offlineStatus(31));
		await screen.findByText("Compare plans");
		expect(screen.queryByText(/offline licence file ends/)).toBeNull();
		unmount();
		const online = offlineStatus(5);
		renderPage({ ...online, licence: { ...online.licence, mode: "online" } });
		await screen.findByText("Compare plans");
		expect(screen.queryByText(/offline licence file ends/)).toBeNull();
		expect(screen.queryByText(/CVE scanning also needs/)).toBeNull();
	});

	it("says to renew first when the file ends with the licence term", async () => {
		const ending = offlineStatus(20);
		renderPage({
			...ending,
			licence: { ...ending.licence, term_end: ending.licence.expires },
		});
		const notice = await screen.findByText(
			/^Your offline licence file ends on .* renewed the licence yet, renew it first/,
		);
		expect(notice).toHaveTextContent("follow the steps there");
		expect(notice).not.toHaveTextContent("It does not renew by itself");
	});

	it("asks for patience only while the short first file runs", async () => {
		const short = offlineStatus(28);
		const { unmount } = renderPage({
			...short,
			licence: { ...short.licence, not_before: new Date().toISOString() },
		});
		expect(
			await screen.findByText(/^Your offline licence file ends on/),
		).toHaveTextContent(
			/does not renew by itself. If this is the first file after an order, wait for our email/,
		);
		unmount();
		const long = renderPage(short);
		expect(
			await screen.findByText(/^Your offline licence file ends on/),
		).not.toHaveTextContent("wait for our email");
		long.unmount();
		const ended = offlineStatus(-1, { state: "grace" });
		renderPage({
			...ended,
			licence: {
				...ended.licence,
				not_before: new Date(Date.now() - 28 * 86400000).toISOString(),
			},
		});
		expect(
			await screen.findByText(/^Your offline licence file ended on/),
		).not.toHaveTextContent("wait for our email");
	});

	it("goes by the server's grace state, not this browser's clock", async () => {
		renderPage(offlineStatus(1, { state: "grace" }));
		expect(
			await screen.findByText(/^Your offline licence file ended on/),
		).toBeInTheDocument();
	});

	it.each(["grace", "read_only"])(
		"puts a term that is over in the past in state %s",
		async (state) => {
			const ended = offlineStatus(-3, { state });
			renderPage({
				...ended,
				licence: { ...ended.licence, term_end: ended.licence.expires },
			});
			expect(
				await screen.findByText(/^Your offline licence file ended on/),
			).toHaveTextContent(
				/The licence term in it ended on .* If you have not renewed the licence yet, renew it first/,
			);
		},
	);

	it("leaves replacing the file to the operator with PATCHMON_LICENSE_FILE", async () => {
		renderPage(
			offlineStatus(200, {
				source: "env_file",
				actions: { ...ALL_ACTIONS, upload: false },
			}),
		);
		await openApply("Offline file");
		expect(
			screen.getByText(/Your server operator replaces the file/),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: /Upload licence file/ }),
		).toBeNull();
	});

	it("names CVEAPI_URL only for a server without internet once the key is set", async () => {
		renderPage(offlineStatus(200, { cveapi_key_set: true }));
		expect(
			await screen.findByText(
				/^If this server has no internet access, .* CVEAPI_URL/,
			),
		).toBeInTheDocument();
		expect(screen.queryByText(/needs an API key/)).toBeNull();
	});

	it("drops the CVE note once the key and the URL are set", async () => {
		renderPage(
			offlineStatus(200, { cveapi_key_set: true, cveapi_url_set: true }),
		);
		await screen.findByText("Compare plans");
		expect(screen.queryByText(/CVEAPI_|for the CVE service/)).toBeNull();
	});

	it.each([
		[1, /renewed the licence yet, renew it first/],
		[30, /renewed the licence yet, renew it first/],
		[31, /It does not renew by itself/],
	])("with a term ending %i days after the file", async (gap, text) => {
		const status = offlineStatus(20);
		const end = Date.parse(status.licence.expires);
		renderPage({
			...status,
			licence: {
				...status.licence,
				term_end: new Date(end + gap * 86400000).toISOString(),
			},
		});
		expect(
			await screen.findByText(/^Your offline licence file ends on/),
		).toHaveTextContent(text);
	});

	it("says what CVE scanning and support need with an offline licence", async () => {
		renderPage(offlineStatus(200));
		expect(
			await screen.findByText(/CVE scanning also needs an API key/),
		).toBeInTheDocument();
		expect(
			screen.getAllByText(/Also needs an API key for the CVE service/).length,
		).toBeGreaterThan(0);
		expect(
			screen.getAllByText("Not with an offline licence").length,
		).toBeGreaterThan(0);
		expect(
			screen.getAllByText(/not named in an offline licence file/).length,
		).toBeGreaterThan(0);
		expect(screen.queryByText("Community support")).toBeNull();
	});

	it("uploads a licence file read in the browser", async () => {
		licenseAPI.upload.mockResolvedValue({ data: base });
		renderPage(base);
		await openApply("Offline file");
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
		await openApply("Offline file");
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
		await openApply();
		fireEvent.click(
			await screen.findByRole("button", { name: "Remove licence" }),
		);
		await waitFor(() => expect(confirm).toHaveBeenCalled());
		expect(confirm.mock.calls[0][0]).toMatchObject({
			variant: "danger",
			confirmLabel: "Remove licence",
			message:
				"PRO modules stop working on this server. Their data is kept. Core features are unaffected.",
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
		await openApply();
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

	it("renders module rows as a desktop table and mobile cards on a managed install", async () => {
		const { container } = renderPage({ ...base, managed: true });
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
		expect(
			await screen.findByText("This link has expired or was already used."),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
		expect(confirm).not.toHaveBeenCalled();
		expect(licenseAPI.redeemClaim).not.toHaveBeenCalled();
	});

	it("ignores a claim in the query string", async () => {
		sessionStorage.setItem(SIGNUP_STATE_KEY, STATE);
		renderPage(base, `/settings/licence?claim=${CODE}&state=${STATE}`);
		await screen.findByText("Compare plans");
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

	it("says on the page that a link was used", async () => {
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
		expect(
			await screen.findByText(/This link has expired or was already used/),
		).toBeInTheDocument();
		expect(sessionStorage.getItem(SIGNUP_STATE_KEY)).toBeNull();
	});

	it("does not install on paste alone", async () => {
		renderPage(base);
		await openApply("Claim code");
		const input = await screen.findByLabelText("Enter claim code");
		fireEvent.paste(input, { clipboardData: { getData: () => CODE } });
		fireEvent.change(input, { target: { value: CODE } });
		expect(licenseAPI.inspectClaim).not.toHaveBeenCalled();
		expect(licenseAPI.redeemClaim).not.toHaveBeenCalled();
	});

	it("inspects and confirms an entered claim code before installing", async () => {
		confirm.mockResolvedValue(true);
		renderPage(base);
		await openApply("Claim code");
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
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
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
		await openApply("Claim code");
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
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
	});

	it("keeps an entered code when the admin cancels", async () => {
		confirm.mockResolvedValue(false);
		renderPage(base);
		await openApply("Claim code");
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

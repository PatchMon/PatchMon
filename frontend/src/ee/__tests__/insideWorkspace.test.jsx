import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { pageLoaders } from "../../utils/routePrefetch";
import { address, openApp, pageText } from "./mspApp";
import { createWorkspaceServer, STAFF } from "./workspaceServer";

vi.mock("canvas-confetti", () => ({ default: vi.fn() }));
vi.mock("react-chartjs-2", () => ({
	Bar: () => null,
	Doughnut: () => null,
	Line: () => null,
	Pie: () => null,
}));

const EVERYTHING = Object.fromEntries(
	["dashboard", "hosts", "packages", "users", "reports", "fleet"].map(
		(name) => [`can_view_${name}`, true],
	),
);
const MANAGE = Object.fromEntries(
	["hosts", "users", "settings", "license", "billing", "fleet"].map((name) => [
		`can_manage_${name}`,
		true,
	]),
);
const CATALOGUE = [
	{ key: "core", label: "Core" },
	{ key: "macos", label: "macOS agent" },
	{ key: "pmvas", label: "CVE scanning" },
	{ key: "msp", label: "MSP mode" },
	{ key: "msp_clients", label: "Client logins" },
];
const MAIN_ENTITLEMENTS = {
	state: "active",
	plan: "msp",
	cloud: false,
	had_clients: true,
	has_workspaces: true,
	own_workspaces: true,
	modules: {
		core: "active",
		msp: "active",
		msp_clients: "active",
		pmvas: "active",
	},
	catalogue: CATALOGUE,
};
const ENTITLEMENTS = {
	state: "",
	trial: false,
	modules: { core: "active", pmvas: "active" },
	catalogue: CATALOGUE,
	banner: null,
	edition: "pro",
	ui: { mac_agents: "unlicensed" },
	cloud: false,
};

const openInside = (path, { workspace = true, cloud, writes = {} } = {}) => {
	const { mock } = createWorkspaceServer({
		workspaces: null,
		permissions: { ...EVERYTHING, ...MANAGE, can_use_support: true },
		writes: {
			"GET /license/entitlements": {
				status: 200,
				data: workspace
					? ENTITLEMENTS
					: { ...MAIN_ENTITLEMENTS, cloud: cloud === true },
			},
			"GET /me/context": {
				status: 200,
				data: {
					tenant: { modules: "*", multi_context: false },
					admin_mode: cloud === true,
					...(workspace && { workspace: true }),
				},
			},
			"GET /settings/public": {
				status: 200,
				data: {
					timezone: "Europe/London",
					signup_available: !workspace,
					admin_mode: cloud === true,
					...(workspace && { workspace: true }),
				},
			},
			"GET /mcp/status": { status: 200, data: { configured: false } },
			"GET /license/status": {
				status: 200,
				data: workspace
					? { provided_by: "Northgate IT" }
					: { state: "active", licence: { customer: "Northgate IT" } },
			},
			...writes,
		},
	});
	const view = openApp(mock, path);
	return { mock, ...view };
};

const PROVIDED = "Licence provided by Northgate IT";

const settle = () =>
	act(async () => {
		await new Promise((done) => setTimeout(done, 80));
	});
const menu = () => {
	const names = screen
		.getAllByRole("link")
		.map((link) => link.getAttribute("href"));
	return new Set(names);
};

const PROVIDER_PAGES = [
	"/settings/server-url",
	"/settings/server-version",
	"/settings/metrics",
	"/settings/billing",
	"/settings/support",
	"/fleet",
	"/automation",
];

beforeAll(() =>
	Promise.all(
		[
			"SettingsLicence",
			"SettingsMetrics",
			"MspWorkspaces",
			"Fleet",
			"Automation",
			"Profile",
			"McpSettings",
			"OidcSettings",
			"Patching",
			"SettingsAgentConfig",
			"Hosts",
			"Vulnerabilities",
		].map((name) => pageLoaders[name]?.()),
	),
);
afterEach(() => vi.unstubAllGlobals());

describe("inside an own workspace", () => {
	it("the settings menu leaves out what the provider runs", async () => {
		openInside("/settings/licence");
		await screen.findByText(PROVIDED);
		await settle();
		const links = menu();
		for (const page of PROVIDER_PAGES) expect(links).not.toContain(page);
		for (const page of ["/settings/environment", "/settings/branding"]) {
			expect([...links].join(" ")).toContain(page);
		}
	});

	it("on main the same person sees all of it", async () => {
		openInside("/settings/users", { workspace: false });
		await screen.findAllByText("morgan@provider.example");
		await waitFor(() => expect(menu()).toContain("/settings/metrics"));
		const links = [...menu()].join(" ");
		for (const page of PROVIDER_PAGES.filter((page) => page !== "/fleet")) {
			expect(links).toContain(page);
		}
	});

	it.each([
		["named", { status: 200, data: { provided_by: "Northgate IT" } }],
		["not named", { status: 200, data: { provided_by: null } }],
		["not answered", { status: 404, data: { error: "Not found" } }],
	])("the licence page says who provides it: %s", async (_, status) => {
		openInside("/settings/licence", {
			writes: { "GET /license/status": status },
		});
		const name = status.data.provided_by ?? "your IT provider";
		expect(
			await screen.findByText(
				`Licence provided by ${name}`,
				{},
				{ timeout: 4000 },
			),
		).toBeInTheDocument();
		expect(screen.queryByText(/error|could not/i)).toBeNull();
	});

	it("the licence page shows what is included, and nothing to buy", async () => {
		openInside("/settings/licence", {
			writes: {
				"GET /license/entitlements": {
					status: 200,
					data: {
						...ENTITLEMENTS,
						modules: { ...ENTITLEMENTS.modules, msp: "active" },
					},
				},
			},
		});
		await screen.findByText(PROVIDED);
		expect(
			screen.getByText("CVE scanning", { selector: "li" }),
		).toBeInTheDocument();
		for (const other of ["MSP mode", "macOS agent"]) {
			expect(screen.queryByText(other)).toBeNull();
		}
		await settle();
		expect(pageText()).not.toMatch(
			/PatchMon Cloud|portal|licence key|invoice/i,
		);
	});

	it.each([
		"/automation",
		"/fleet",
		"/settings/metrics",
		"/settings/billing",
		"/settings/support",
		"/settings/clients",
		"/settings/clients/workspaces/new",
		"/fleet/workspaces/new",
	])("%s leads to the first page and asks nothing", async (path) => {
		const { mock } = openInside(path);
		await waitFor(() => expect(address()).toBe("/"));
		await settle();
		expect(
			mock.calls.filter((call) =>
				/\/(automation|metrics|billing|account-link|msp)(\/|$)/.test(
					call.split(" ")[1],
				),
			),
		).toEqual([]);
	});

	const OIDC = {
		oidc_auto_create_users: true,
		configured_via_env: false,
		env_preview: {},
		managed_by_server: false,
	};
	const NOT_FOUND = { status: 404, data: { error: "Not found" } };

	it.each([
		["/", "OS Distribution"],
		["/settings/profile", "Profile Information"],
		["/settings/agent-config", /report/i],
		["/settings/oidc-auth", "Configuration"],
		["/settings/licence", PROVIDED],
		["/settings/users", "morgan@provider.example"],
	])("%s offers nothing of the provider's account", async (path, text) => {
		const { mock } = openInside(path, {
			writes: {
				"GET /auth/oidc/settings": { status: 200, data: OIDC },
				"GET /auth/portal/settings": NOT_FOUND,
			},
		});
		expect((await screen.findAllByText(text)).length).toBeGreaterThan(0);
		await settle();
		expect(pageText()).not.toMatch(
			/\bportal\b|PatchMon Cloud|PatchMon account|Buy PRO|Load from \.env|managed by the server|newsletter|User Registration/i,
		);
		expect(
			mock.calls.filter((call) =>
				/\/(account-link|billing|license\/support|support)(\/|$)/.test(
					call.split(" ")[1],
				),
			),
		).toEqual([]);
	});

	const BUY = /add a pack|upgrade your plan|licence settings|portal/i;

	it("hosts over the limit: says who can help, and sells nothing", async () => {
		openInside("/hosts", {
			writes: {
				"GET /hosts/read-only-summary": {
					status: 200,
					data: { read_only_hosts: 3, max_hosts: null, removal_enabled: false },
				},
			},
		});
		expect(await screen.findByText(/3 hosts are read-only/)).toHaveTextContent(
			"3 hosts are read-only because your licence has no room for more hosts. PatchMon keeps their last data but accepts no new reports from them. Remove hosts you no longer need, or ask your provider.",
		);
		expect(pageText()).not.toMatch(BUY);
	});

	it("hosts that are not scanned: says who can help, and sells nothing", async () => {
		const host = { host_id: "h1", hostname: "web1", scanned: false };
		openInside("/vulnerabilities?tab=hosts", {
			writes: {
				"GET /vulnerabilities/hosts": {
					status: 200,
					data: [{ ...host, limit_reason: "host_limit", limit_value: null }],
				},
			},
		});
		expect(await screen.findByText(/1 host is not scanned/)).toHaveTextContent(
			"1 host is not scanned. Your licence has no room for more hosts. Ask your provider.",
		);
		expect(pageText()).not.toMatch(BUY);
	});

	it("setting up two-factor authentication names nobody who did it", async () => {
		openInside("/", {
			writes: {
				"GET /auth/profile": {
					status: 200,
					data: {
						user: { ...STAFF, tfa_enrolment_required: true, workspace: true },
					},
				},
			},
		});
		expect(
			await screen.findByText(
				"morgan needs two-factor authentication. Set it up with your authenticator app to continue.",
			),
		).toBeInTheDocument();
	});

	it("the environment page does not talk about a file only the provider has", async () => {
		openInside("/settings/environment", {
			writes: {
				"GET /settings/environment": {
					status: 200,
					data: {
						variables: [
							{
								key: "TIMEZONE",
								category: "server",
								editable: true,
								effectiveSource: "default",
								effectiveValue: "UTC",
							},
						],
					},
				},
			},
		});
		expect(
			await screen.findByText(/Most changes apply straight away/),
		).toBeInTheDocument();
		expect(pageText()).not.toMatch(/\.env|restart/);
	});

	it("the users page has no sign-up switch and no client column", async () => {
		const { mock } = openInside("/settings/users");
		await screen.findAllByText("morgan@provider.example");
		await settle();
		expect(screen.queryByText("User Registration Settings")).toBeNull();
		expect(screen.queryByRole("columnheader", { name: "Client" })).toBeNull();
		expect(mock.calls.filter((call) => call.includes("/msp/"))).toEqual([]);
	});

	it("roles leave out licence, billing, support and Fleet", async () => {
		openInside("/settings/roles", {
			writes: {
				"GET /permissions/roles": {
					status: 200,
					data: [{ role: "auditor", can_view_reports: true }],
				},
			},
		});
		expect(
			(await screen.findAllByText("Manage Settings")).length,
		).toBeGreaterThan(0);
		for (const label of [
			"Manage licence",
			"Manage billing",
			"View Fleet",
			"Manage Fleet",
		]) {
			expect(screen.queryByText(label)).toBeNull();
		}
		expect(pageText()).not.toMatch(/PatchMon Cloud/i);
	});

	it("the profile does not offer the newsletter", async () => {
		openInside("/settings/profile");
		await screen.findByLabelText("Username");
		await settle();
		expect(screen.queryByText("Email notifications")).toBeNull();
	});
});

describe("while the server upgrades the database", () => {
	const UPGRADING =
		"This workspace is being upgraded and will be back shortly.";
	const ANSWER = {
		status: 503,
		data: { code: "upgrading", error: UPGRADING },
	};
	const WORKSPACE = { workspace: true };
	const CLOUD = { workspace: false, cloud: true };
	const shown = async (path, where, writes, text) => {
		const { unmount } = openInside(path, { ...where, writes });
		await screen.findByText(text, {}, { timeout: 5000 });
		const page = document.querySelector("main") ?? document.body;
		const words = page.textContent;
		unmount();
		return words;
	};

	it.each([
		["/hosts", "GET /dashboard/hosts", "Error loading hosts"],
		["/?tab=patching", "GET /patching/dashboard", UPGRADING],
	])("%s says the same as on Cloud", async (path, route, text) => {
		const writes = { [route]: ANSWER };
		const inside = await shown(path, WORKSPACE, writes, text);
		const cloud = await shown(path, CLOUD, writes, text);
		expect(inside).toBe(cloud);
	});

	it("a page that is opened then says the server is not available, as on Cloud", async () => {
		const writes = { "GET /auth/profile": ANSWER };
		const text = "Server not available";
		const inside = await shown("/hosts", WORKSPACE, writes, text);
		const cloud = await shown("/hosts", CLOUD, writes, text);
		expect(inside).toBe(cloud);
	});

	it("the licence page says so and loads again", async () => {
		const { mock } = openInside("/settings/licence", {
			writes: { "GET /license/entitlements": ANSWER },
		});
		expect(
			await screen.findByText(UPGRADING, {}, { timeout: 5000 }),
		).toBeInTheDocument();
		const busy = mock.state.answer;
		mock.state.answer = (route, body) =>
			route === "GET /license/entitlements"
				? { status: 200, data: ENTITLEMENTS }
				: busy(route, body);
		fireEvent.click(screen.getByRole("button", { name: "Try again" }));
		expect(await screen.findByText(PROVIDED)).toBeInTheDocument();
	});
});

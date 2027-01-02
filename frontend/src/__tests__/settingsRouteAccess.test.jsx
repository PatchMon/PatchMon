import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const auth = vi.hoisted(() => ({ permissions: [], authenticated: true }));
const publicSettings = vi.hoisted(() => ({ value: {} }));

vi.mock("../contexts/SettingsContext", () => ({
	SettingsProvider: ({ children }) => children,
	useSettings: () => ({ settings: publicSettings.value }),
}));

vi.mock("../contexts/AuthContext", () => {
	const has = (p) => auth.permissions.includes(p);
	return {
		AuthProvider: ({ children }) => children,
		useAuth: () => ({
			authPhase: "READY",
			needsFirstTimeSetup: false,
			setupCheckError: null,
			firstTimeWizardActive: false,
			isLoading: false,
			isAuthenticated: () => auth.authenticated,
			hasPermission: has,
			canManageSettings: () => has("can_manage_settings"),
			canViewUsers: () => has("can_view_users"),
			canManageHosts: () => has("can_manage_hosts"),
		}),
	};
});

vi.mock("../hooks/useSessionHeartbeat", () => ({
	useSessionHeartbeat: () => {},
}));

vi.mock("../components/Layout", () => ({
	default: ({ children }) => <div>{children}</div>,
}));

vi.mock("../components/SettingsLayout", () => ({
	default: ({ children }) => <div>{children}</div>,
}));

vi.mock("../pages/settings/SettingsUsers", () => ({
	default: () => <div>page:SettingsUsers</div>,
}));

vi.mock("../pages/Login", () => ({
	default: () => <div>page:Login</div>,
}));

vi.mock("../utils/routePrefetch", async () => {
	const RealRedirect = (await import("../pages/settings/SettingsHomeRedirect"))
		.default;
	return {
		pageLoaders: new Proxy(
			{},
			{
				get: (_t, name) => () =>
					Promise.resolve({
						default:
							name === "SettingsHomeRedirect"
								? RealRedirect
								: () => <div>{`page:${String(name)}`}</div>,
					}),
			},
		),
	};
});

const { AppRoutes } = await import("../App");

const READONLY = [
	"can_view_dashboard",
	"can_view_hosts",
	"can_view_packages",
	"can_view_reports",
];

const ADMIN_ONLY_SETTINGS = [
	"/settings/users",
	"/settings/roles",
	"/settings/host-groups",
	"/settings/agent-config",
	"/settings/agent-config/management",
	"/settings/server-config",
	"/settings/server-config/version",
	"/settings/integrations",
	"/settings/calendar",
	"/settings/server-url",
	"/settings/environment",
	"/settings/server-version",
	"/settings/branding",
	"/settings/agent-version",
	"/settings/metrics",
	"/settings/ai-terminal",
	"/settings/mcp",
	"/settings/licence",
	"/settings/billing",
	"/settings/support",
	"/settings/discord-auth",
	"/settings/oidc-auth",
];

const renderAt = (path) =>
	render(
		<MemoryRouter initialEntries={[path]}>
			<AppRoutes />
		</MemoryRouter>,
	);

describe("settings routes for a role with no admin permissions", () => {
	beforeEach(() => {
		auth.permissions = READONLY;
		auth.authenticated = true;
		publicSettings.value = {};
	});

	it("opens the licences without any permission", async () => {
		auth.permissions = [];
		renderAt("/licences");
		expect(await screen.findByText("page:Licences")).toBeInTheDocument();
	});

	it("opens My Profile", async () => {
		renderAt("/settings/profile");
		expect(await screen.findByText("page:Profile")).toBeTruthy();
		expect(screen.queryByText("Access Denied")).toBeNull();
	});

	it("sends /settings to My Profile", async () => {
		renderAt("/settings");
		expect(await screen.findByText("page:Profile")).toBeTruthy();
	});

	it.each(ADMIN_ONLY_SETTINGS)("still denies %s", async (path) => {
		renderAt(path);
		expect(await screen.findByText("Access Denied")).toBeTruthy();
		expect(screen.queryByText(/^page:/)).toBeNull();
	});

	it("sends a signed-out visitor to the login page", async () => {
		auth.authenticated = false;
		renderAt("/settings/profile");
		expect(await screen.findByText("page:Login")).toBeTruthy();
	});
});

describe("the licence route", () => {
	beforeEach(() => {
		auth.authenticated = true;
		publicSettings.value = {};
	});

	it("opens for a billing-only role on Cloud", async () => {
		auth.permissions = [...READONLY, "can_manage_billing"];
		publicSettings.value = { admin_mode: true };
		renderAt("/settings/licence");
		expect(await screen.findByText("page:SettingsLicence")).toBeTruthy();
	});

	it("denies a billing-only role on a self-hosted install", async () => {
		auth.permissions = [...READONLY, "can_manage_billing"];
		renderAt("/settings/licence");
		expect(await screen.findByText("Access Denied")).toBeTruthy();
	});

	it("opens for a licence manager", async () => {
		auth.permissions = [...READONLY, "can_manage_license"];
		renderAt("/settings/licence");
		expect(await screen.findByText("page:SettingsLicence")).toBeTruthy();
	});
});

describe("the billing and support routes", () => {
	beforeEach(() => {
		auth.authenticated = true;
		publicSettings.value = {};
	});

	it.each([{}, { admin_mode: true }])(
		"opens Billing for can_manage_billing with settings %o",
		async (settings) => {
			publicSettings.value = settings;
			auth.permissions = ["can_manage_billing"];
			renderAt("/settings/billing");
			expect(await screen.findByText("page:SettingsBilling")).toBeTruthy();
		},
	);

	it("denies Billing to a licence manager without the billing permission", async () => {
		auth.permissions = ["can_manage_license"];
		renderAt("/settings/billing");
		expect(await screen.findByText("Access Denied")).toBeTruthy();
	});

	it("sends /billing to the Billing page", async () => {
		auth.permissions = ["can_manage_billing"];
		renderAt("/billing");
		expect(await screen.findByText("page:SettingsBilling")).toBeTruthy();
	});

	it("opens Support for can_use_support alone", async () => {
		auth.permissions = ["can_use_support"];
		renderAt("/settings/support");
		expect(await screen.findByText("page:SettingsSupport")).toBeTruthy();
	});

	it("still sends /settings to My Profile for a support-only role", async () => {
		auth.permissions = ["can_use_support"];
		renderAt("/settings");
		expect(await screen.findByText("page:Profile")).toBeTruthy();
	});
});

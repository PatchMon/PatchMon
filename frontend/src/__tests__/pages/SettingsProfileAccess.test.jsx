import { render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

import App from "../../App";

const auth = vi.hoisted(() => ({ permissions: [] }));

// Routes, ProtectedRoute, SettingsLayout and SettingsHomeRedirect stay real.
// Only the session, the app shell and the pages themselves are replaced.
vi.mock("../../contexts/AuthContext", () => ({
	AuthProvider: ({ children }) => children,
	useAuth: () => {
		const has = (permission) => auth.permissions.includes(permission);
		return {
			authPhase: "READY",
			needsFirstTimeSetup: false,
			setupCheckError: null,
			firstTimeWizardActive: false,
			isLoading: false,
			isAuthenticated: () => true,
			isAdmin: () => false,
			hasPermission: has,
			hasModule: () => true,
			canViewUsers: () => has("can_view_users"),
			canManageUsers: () => has("can_manage_users"),
			canManageSettings: () => has("can_manage_settings"),
		};
	},
}));
vi.mock("../../contexts/SettingsContext", () => ({
	SettingsProvider: ({ children }) => children,
	useSettings: () => ({ settings: { admin_mode: false } }),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	ThemeProvider: ({ children }) => children,
	useTheme: () => ({}),
}));
vi.mock("../../contexts/ColorThemeContext", () => ({
	ColorThemeProvider: ({ children }) => children,
	useColorTheme: () => ({}),
}));
vi.mock("../../contexts/UpdateNotificationContext", () => ({
	UpdateNotificationProvider: ({ children }) => children,
	useUpdateNotification: () => ({}),
}));
vi.mock("../../hooks/useSessionHeartbeat", () => ({
	useSessionHeartbeat: () => {},
}));
vi.mock("../../components/LogoProvider", () => ({
	default: ({ children }) => children,
}));
vi.mock("../../components/Layout", () => ({
	default: ({ children }) => children,
}));
vi.mock("../../pages/Profile", () => ({
	default: () => <h1>Profile page</h1>,
}));
vi.mock("../../pages/settings/SettingsUsers", () => ({
	default: () => <h1>Users page</h1>,
}));
vi.mock("../../pages/settings/SettingsServerConfig", () => ({
	default: () => <h1>Server config page</h1>,
}));

// The permissions the built-in readonly role is seeded with.
const READONLY = [
	"can_view_dashboard",
	"can_view_hosts",
	"can_view_packages",
	"can_view_reports",
];

const renderAt = (path) =>
	render(
		<MemoryRouter initialEntries={[path]}>
			<App />
		</MemoryRouter>,
	);

const sidebar = () => within(screen.getByRole("navigation"));

beforeEach(() => {
	auth.permissions = READONLY;
});

describe("settings access for a role without management permissions", () => {
	it("opens the user's own profile", async () => {
		renderAt("/settings/profile");

		expect(
			await screen.findByRole("heading", { name: "Profile page" }),
		).toBeInTheDocument();
		expect(screen.queryByText("Access Denied")).not.toBeInTheDocument();
	});

	it("redirects /settings to the profile", async () => {
		renderAt("/settings");

		expect(
			await screen.findByRole("heading", { name: "Profile page" }),
		).toBeInTheDocument();
	});

	it("offers only the account pages in the settings sidebar", async () => {
		renderAt("/settings/profile");
		await screen.findByRole("heading", { name: "Profile page" });

		const links = sidebar().getAllByRole("link");
		expect(links.map((link) => link.textContent)).toEqual([
			"My Profile",
			"API Tokens",
		]);
	});

	it.each([
		"/settings/users",
		"/settings/roles",
		"/settings/host-groups",
		"/settings/agent-config",
		"/settings/agent-config/management",
		"/settings/server-config",
		"/settings/server-config/version",
		"/settings/integrations",
		"/settings/server-url",
		"/settings/environment",
		"/settings/server-version",
		"/settings/branding",
		"/settings/agent-version",
		"/settings/metrics",
		"/settings/ai-terminal",
		"/settings/discord-auth",
		"/settings/oidc-auth",
	])("still denies %s", async (path) => {
		renderAt(path);

		expect(await screen.findByText("Access Denied")).toBeInTheDocument();
	});
});

describe("settings access for roles with management permissions", () => {
	it("redirects /settings to the users page for can_view_users", async () => {
		auth.permissions = [...READONLY, "can_view_users"];
		renderAt("/settings");

		expect(
			await screen.findByRole("heading", { name: "Users page" }),
		).toBeInTheDocument();
		expect(sidebar().getAllByRole("link", { name: "My Profile" })).toHaveLength(
			1,
		);
	});

	it("redirects /settings to the server config for can_manage_settings", async () => {
		auth.permissions = [...READONLY, "can_manage_settings"];
		renderAt("/settings");

		expect(
			await screen.findByRole("heading", { name: "Server config page" }),
		).toBeInTheDocument();
	});
});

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
import { clearTicketDrafts, writeDraft } from "../../utils/ticketDrafts";

const auth = vi.hoisted(() => ({ permissions: [], entitlements: undefined }));
const publicSettings = vi.hoisted(() => ({ value: {} }));
const mocks = vi.hoisted(() => ({ confirm: vi.fn(), logout: vi.fn() }));
const status = vi.hoisted(() => ({ value: null }));

vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => mocks.confirm,
}));
vi.mock("../../contexts/AuthContext", () => {
	const has = (p) => auth.permissions.includes(p);
	return {
		useAuth: () => ({
			user: { id: "u1", username: "admin", role: "admin" },
			logout: mocks.logout,
			entitlements: auth.entitlements,
			hasPermission: has,
			hasModule: () => true,
			canViewDashboard: () => has("can_view_dashboard"),
			canViewHosts: () => has("can_view_hosts"),
			canManageHosts: () => has("can_manage_hosts"),
			canViewPackages: () => has("can_view_packages"),
			canViewUsers: () => has("can_view_users"),
			canManageUsers: () => has("can_manage_users"),
			canViewReports: () => has("can_view_reports"),
			canExportData: () => has("can_export_data"),
			canManageSettings: () => has("can_manage_settings"),
			canManageLicense: () => has("can_manage_license"),
			canManageAutomation: () => has("can_manage_automation"),
			canViewCompliance: () => false,
			canManageCompliance: () => false,
			canManageDocker: () => false,
			canManageAlerts: () => false,
			canViewCalendar: () => false,
			canSubscribeCalendar: () => false,
			canUseRemoteAccess: () => false,
			canManagePatching: () => false,
			canViewPatching: () => false,
		}),
	};
});

vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: publicSettings.value, isLoading: false }),
}));

vi.mock("../../contexts/UpdateNotificationContext", () => ({
	useUpdateNotification: () => ({ updateAvailable: false }),
}));

vi.mock("../../utils/api", async (orig) => {
	const actual = await orig();
	const empty = () => Promise.resolve({ data: {} });
	return {
		...actual,
		dashboardAPI: {
			getNavigationStats: empty,
			getHostCounts: empty,
			getWsStatusSummary: empty,
		},
		settingsAPI: { ...actual.settingsAPI, getPublic: empty },
		versionAPI: { getCurrent: empty },
		alertsAPI: { getAlertStats: () => Promise.resolve({ data: { data: {} } }) },
		communityAPI: { getLinks: () => Promise.resolve({}) },
		readOnlyHostsAPI: { getSummary: () => Promise.resolve({ data: {} }) },
		licenseAPI: {
			...actual.licenseAPI,
			getStatus: () => Promise.resolve({ data: status.value }),
		},
	};
});

vi.mock("../../contexts/ColorThemeContext", async (orig) => {
	const actual = await orig();
	const themeConfig = Object.values(actual.THEME_PRESETS)[0];
	return { ...actual, useColorTheme: () => ({ themeConfig }) };
});

vi.mock("../../contexts/ThemeContext", async (orig) => ({
	...(await orig()),
	useTheme: () => ({ isGlass: false, isDark: false, reduceMotion: true }),
}));

vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn(), info: vi.fn() }),
}));

vi.mock("../../queries/pageQueries", async (orig) => {
	const actual = await orig();
	return {
		...actual,
		mcpStatusQuery: {
			...actual.mcpStatusQuery,
			queryFn: () => Promise.resolve({ configured: false }),
		},
	};
});

vi.mock("../../utils/routePrefetch", () => ({
	prefetchRoute: () => {},
	warmPages: () => {},
}));

const { default: Layout } = await import("../../components/Layout");

const renderAt = (path) =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter initialEntries={[path]}>
				<Layout>
					<div>page</div>
				</Layout>
			</MemoryRouter>
		</QueryClientProvider>,
	);

const FIND = { timeout: 20000 };

const ADMIN = [
	"can_view_dashboard",
	"can_view_hosts",
	"can_view_packages",
	"can_view_reports",
	"can_manage_settings",
	"can_manage_license",
];

describe("Licence in the main menu", { timeout: 30000 }, () => {
	beforeEach(() => {
		vi.stubGlobal(
			"fetch",
			vi.fn(() =>
				Promise.resolve({
					ok: false,
					status: 404,
					json: () => Promise.resolve({}),
				}),
			),
		);
		auth.permissions = ADMIN;
		auth.entitlements = { edition: "ce", ui: {} };
		publicSettings.value = {};
		status.value = { state: "unlicensed", trial: false, seats: {} };
	});

	it("replaces Automation with Licence and shows the edition", async () => {
		renderAt("/");
		const links = await screen.findAllByRole(
			"link",
			{
				name: "Licence: Community",
			},
			FIND,
		);
		expect(links[0]).toHaveAttribute("href", "/settings/licence");
		expect(screen.queryByRole("link", { name: "Automation" })).toBeNull();
	});

	it("shows the licence status only when it matters", async () => {
		auth.entitlements = { edition: "pro", trial: true, ui: {} };
		status.value = {
			state: "active",
			trial: true,
			days_left: { term: 3 },
			seats: {},
		};
		renderAt("/");
		const links = await screen.findAllByRole(
			"link",
			{
				name: "Licence: PRO trial. Trial: 3 days left",
			},
			FIND,
		);
		expect(
			within(links[0]).getByTestId("licence-nav-status"),
		).toHaveTextContent("Trial: 3 days left");
	});

	it("shows the edition as plain text to users who cannot open the licence page", async () => {
		auth.permissions = [
			"can_view_dashboard",
			"can_view_hosts",
			"can_view_reports",
		];
		auth.entitlements = { edition: "pro", ui: {} };
		renderAt("/");
		await screen.findAllByRole("link", { name: "Settings" }, FIND);
		expect(screen.queryByRole("link", { name: /^Licence/ })).toBeNull();
		const items = screen.getAllByTestId("licence-nav-static");
		expect(items.length).toBeGreaterThan(0);
		for (const item of items) {
			expect(item.closest("a, button")).toBeNull();
			expect(item.querySelector("a, button")).toBeNull();
			expect(within(item).getByTestId("licence-nav-edition")).toHaveTextContent(
				"PRO",
			);
			expect(within(item).queryByTestId("licence-nav-status")).toBeNull();
		}
	});

	it("shows the item as text to a host viewer who sees Settings for Automation", async () => {
		auth.permissions = ["can_view_dashboard", "can_view_hosts"];
		renderAt("/");
		await screen.findAllByRole("link", { name: "Settings" }, FIND);
		expect(screen.getAllByTestId("licence-nav-static").length).toBeGreaterThan(
			0,
		);
		expect(screen.queryByRole("link", { name: /^Licence/ })).toBeNull();
	});

	it("offers the licences and the source code without any permission", async () => {
		auth.permissions = [];
		renderAt("/");
		for (const button of await screen.findAllByRole(
			"button",
			{ name: "Links" },
			FIND,
		)) {
			fireEvent.click(button);
			const link = await screen.findByRole("link", {
				name: /Licences and source code/,
			});
			expect(link).toHaveAttribute("href", "/licences");
			fireEvent.click(link);
			await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
		}
	});

	it("shows Settings to a role that only has Support", async () => {
		auth.permissions = ["can_use_support"];
		renderAt("/");
		const links = await screen.findAllByRole(
			"link",
			{ name: "Settings" },
			FIND,
		);
		expect(links[0]).toHaveAttribute("href", "/settings/profile");
	});

	it("titles the Billing page in the settings menu", async () => {
		auth.permissions = ["can_use_support", "can_manage_billing"];
		renderAt("/settings/billing");
		const links = await screen.findAllByRole("link", { name: "Billing" }, FIND);
		expect(links[0]).toHaveAttribute("href", "/settings/billing");
		expect(screen.getAllByRole("link", { name: "Support" })[0]).toHaveAttribute(
			"href",
			"/settings/support",
		);
	});

	it("asks before signing out drops an unsent ticket", async () => {
		auth.permissions = ["can_view_dashboard"];
		writeDraft("d", { content: { subject: "Unsent", files: [] } });
		try {
			renderAt("/");
			const [signOut] = await screen.findAllByTitle("Sign out", {}, FIND);
			mocks.confirm.mockResolvedValue(false);
			fireEvent.click(signOut);
			await waitFor(() =>
				expect(mocks.confirm).toHaveBeenCalledWith(
					expect.objectContaining({ title: "Leave without sending?" }),
				),
			);
			expect(mocks.logout).not.toHaveBeenCalled();
			mocks.confirm.mockResolvedValue(true);
			fireEvent.click(signOut);
			await waitFor(() => expect(mocks.logout).toHaveBeenCalledTimes(1));
		} finally {
			clearTicketDrafts();
		}
		mocks.confirm.mockClear();
		fireEvent.click(screen.getAllByTitle("Sign out")[0]);
		await waitFor(() => expect(mocks.logout).toHaveBeenCalledTimes(2));
		expect(mocks.confirm).not.toHaveBeenCalled();
	});

	it("is not shown when Settings is not shown", async () => {
		auth.permissions = ["can_view_dashboard"];
		renderAt("/");
		await screen.findAllByRole("link", { name: "Dashboard" }, FIND);
		expect(screen.queryByRole("link", { name: "Settings" })).toBeNull();
		expect(screen.queryByTestId("licence-nav-static")).toBeNull();
		expect(screen.queryByRole("link", { name: /^Licence/ })).toBeNull();
	});

	it("shows the Cloud edition to a billing manager on Cloud", async () => {
		auth.permissions = [
			"can_view_dashboard",
			"can_view_reports",
			"can_manage_billing",
		];
		auth.entitlements = {
			edition: "pro",
			cloud: true,
			label: "Cloud Pro",
			ui: {},
		};
		publicSettings.value = { admin_mode: true };
		renderAt("/");
		const links = await screen.findAllByRole(
			"link",
			{
				name: "Licence: Cloud Pro",
			},
			FIND,
		);
		expect(links[0]).toHaveAttribute("href", "/settings/licence");
	});

	it("shows only the logo in the sidebar header, with no edition badge", async () => {
		auth.entitlements = { edition: "pro", ui: {} };
		renderAt("/");
		await screen.findAllByRole("link", { name: /^Licence/ }, FIND);
		expect(screen.queryByRole("img", { name: /PatchMon PRO/ })).toBeNull();
		expect(
			screen.queryByText("PRO", { selector: "span[aria-hidden]" }),
		).toBeNull();
	});

	it("keeps Automation reachable from Settings > Server", async () => {
		renderAt("/automation");
		const links = await screen.findAllByRole(
			"link",
			{ name: "Automation" },
			FIND,
		);
		expect(links[0]).toHaveAttribute("href", "/automation");
		expect(screen.queryByRole("link", { name: /^Licence:/ })).toBeNull();
	});
});

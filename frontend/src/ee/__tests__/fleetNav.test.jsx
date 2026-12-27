import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { serve } from "./fleetServer";

const auth = vi.hoisted(() => ({ permissions: [], entitlements: undefined }));
const prefetchRoute = vi.hoisted(() => vi.fn());

vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => {
		const has = (p) => auth.permissions.includes(p);
		return {
			user: { id: "u1", username: "admin", role: "admin" },
			logout: vi.fn(),
			entitlements: auth.entitlements,
			hasPermission: has,
			hasModule: () => true,
			canViewDashboard: () => has("can_view_dashboard"),
			canViewHosts: () => has("can_view_hosts"),
			canManageHosts: () => false,
			canViewPackages: () => false,
			canViewUsers: () => false,
			canManageUsers: () => false,
			canViewReports: () => false,
			canExportData: () => false,
			canManageSettings: () => false,
			canManageLicense: () => false,
		};
	},
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: {}, isLoading: false }),
}));
vi.mock("../../contexts/UpdateNotificationContext", () => ({
	useUpdateNotification: () => ({ updateAvailable: false }),
}));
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
vi.mock("../../utils/routePrefetch", () => ({
	prefetchRoute,
	warmPages: () => {},
}));

const { default: Layout } = await import("../../components/Layout");

const open = () =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter initialEntries={["/fleet"]}>
				<Layout>
					<div>page</div>
				</Layout>
			</MemoryRouter>
		</QueryClientProvider>,
	);

describe("Fleet in the main menu", () => {
	beforeEach(() => {
		prefetchRoute.mockClear();
		serve({
			"GET /dashboard/navigation-stats": {},
			"GET /dashboard/host-counts": {},
			"GET /ws/status/summary": {},
			"GET /settings/public": {},
			"GET /version/current": {},
			"GET /license/read-only-hosts": {},
		});
	});

	it.each([
		["can_view_fleet", "active"],
		["can_manage_fleet", "active"],
		["can_view_fleet", "read_only"],
	])("shows with %s and the module %s", async (permission, state) => {
		auth.permissions = [permission];
		auth.entitlements = { edition: "pro", ui: {}, modules: { msp: state } };
		open();
		const links = await screen.findAllByRole("link", { name: "Fleet" });
		expect(links.map((link) => link.getAttribute("href"))).toEqual([
			"/fleet",
			"/fleet",
		]);
		expect(links.filter((link) => link.dataset.navActive)).toHaveLength(1);
		for (const link of links) fireEvent.mouseEnter(link);
		expect(prefetchRoute.mock.calls).toEqual([["/fleet"], ["/fleet"]]);
	});

	it.each([
		["no fleet permission", ["can_view_hosts"], { msp: "active" }],
		["no module", ["can_view_fleet", "can_manage_fleet"], { msp: "absent" }],
		["modules not known yet", ["can_view_fleet"], undefined],
	])("is hidden with %s", async (_why, permissions, modules) => {
		auth.permissions = permissions;
		auth.entitlements = modules && { edition: "pro", ui: {}, modules };
		open();
		await screen.findByText("page");
		expect(screen.queryByRole("link", { name: "Fleet" })).toBeNull();
	});

	it("keeps one search button, next to Dashboard", async () => {
		auth.permissions = [
			"can_view_dashboard",
			"can_view_hosts",
			"can_view_fleet",
		];
		auth.entitlements = { edition: "pro", ui: {}, modules: { msp: "active" } };
		open();
		for (const link of await screen.findAllByRole("link", { name: "Fleet" })) {
			expect(
				within(link.parentElement).queryByRole("button", { name: "Search" }),
			).toBeNull();
		}
		for (const link of screen.getAllByRole("link", { name: "Dashboard" })) {
			expect(
				within(link.parentElement).getByRole("button", { name: "Search" }),
			).toBeInTheDocument();
		}
	});
});

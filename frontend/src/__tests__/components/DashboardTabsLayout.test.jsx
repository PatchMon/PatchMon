import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { useState } from "react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import DashboardTabs from "../../components/dashboard/DashboardTabs";
import PatchingStats from "../../components/patching/PatchingStats";
import { PageHeaderContext } from "../../contexts/PageHeaderContext";
import { patchingAPI } from "../../utils/patchingApi";

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		canViewDashboard: () => true,
		canViewHosts: () => true,
		canViewReports: () => true,
		canViewCalendar: () => true,
		canSubscribeCalendar: () => true,
		hasModule: () => true,
	}),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ error: vi.fn() }),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: { alerts_enabled: true } }),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isDark: false, isGlass: false }),
	useThemeOptional: () => null,
}));
vi.mock("../../pages/Dashboard", () => ({
	default: () => <p>Overview grid</p>,
}));
vi.mock("react-chartjs-2", () => ({
	Doughnut: () => null,
	Bar: () => null,
	Line: () => null,
	Pie: () => null,
}));
vi.mock("../../utils/patchingApi", async (importOriginal) => ({
	...(await importOriginal()),
	patchingAPI: { getDashboard: vi.fn() },
}));

const LayoutSlots = ({ children }) => {
	const [statsEl, setStatsEl] = useState(null);
	const [tabsEl, setTabsEl] = useState(null);
	const [toolbarEl, setToolbarEl] = useState(null);
	const [actionsEl, setActionsEl] = useState(null);
	return (
		<PageHeaderContext.Provider
			value={{ statsEl, tabsEl, toolbarEl, actionsEl, setTitle: () => {} }}
		>
			<div data-testid="toolbar-slot" ref={setToolbarEl} />
			<div ref={setActionsEl} />
			<div data-testid="stats-slot" ref={setStatsEl} />
			<div ref={setTabsEl} />
			{children}
		</PageHeaderContext.Provider>
	);
};

describe("Dashboard tab strip position", () => {
	it("puts the dashboard tabs in the top bar and the module stats in the stats slot", async () => {
		patchingAPI.getDashboard.mockResolvedValue({
			summary: { total_runs: 4, completed: 3, failed: 1 },
		});
		render(
			<QueryClientProvider
				client={
					new QueryClient({ defaultOptions: { queries: { retry: false } } })
				}
			>
				<MemoryRouter initialEntries={["/?tab=patching"]}>
					<LayoutSlots>
						<DashboardTabs />
					</LayoutSlots>
				</MemoryRouter>
			</QueryClientProvider>,
		);
		const stats = await screen.findByRole("button", { name: /total runs/i });
		const strip = screen.getByRole("navigation", {
			name: "Dashboard sections",
		});
		expect(screen.getByTestId("toolbar-slot")).toContainElement(strip);
		expect(screen.getByTestId("stats-slot")).toContainElement(stats);
	});

	it("keeps a module page's own strip in the header stats slot", () => {
		render(
			<MemoryRouter>
				<LayoutSlots>
					<PatchingStats summary={{}} />
				</LayoutSlots>
			</MemoryRouter>,
		);
		expect(
			screen.getByTestId("stats-slot").querySelector("[data-page-stats]"),
		).not.toBeNull();
	});
});

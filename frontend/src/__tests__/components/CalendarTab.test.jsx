import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import DashboardTabStrip, {
	useDashboardStripTabs,
} from "../../components/dashboard/DashboardTabStrip";
import DashboardTabs from "../../components/dashboard/DashboardTabs";
import { canSeeCalendar } from "../../components/dashboard/useDashboardTabs";
import { HeaderTabs } from "../../components/layout/PageHeader";

const access = vi.hoisted(() => ({
	dashboard: true,
	hosts: true,
	reports: true,
	calendar: true,
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		canViewDashboard: () => access.dashboard,
		canViewHosts: () => access.hosts,
		canViewReports: () => access.reports,
		canViewCalendar: () => access.calendar,
		canSubscribeCalendar: () => access.calendar,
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
vi.mock("../../components/patching/PatchingOverview", () => ({
	default: () => <p>Patching overview</p>,
}));
vi.mock("../../components/compliance/ComplianceOverview", () => ({
	default: () => <p>Compliance overview</p>,
}));
vi.mock("../../components/alerting/AlertsOverview", () => ({
	default: () => <p>Alerts overview</p>,
}));
vi.mock("../../components/vulnerabilities/VulnerabilitiesOverview", () => ({
	default: () => <p>Vulnerabilities overview</p>,
}));
vi.mock("../../utils/routePrefetch", () => ({
	pageLoaders: {
		Calendar: () => Promise.resolve({}),
		VulnerabilitiesOverview: () =>
			Promise.resolve({ default: () => <p>Vulnerabilities overview</p> }),
	},
	prefetchRoute: vi.fn(),
}));

const CalendarStrip = () => {
	const { stripTabs } = useDashboardStripTabs();
	return (
		<>
			<p>Calendar page</p>
			{stripTabs.length > 0 && (
				<DashboardTabStrip tabs={stripTabs} active="calendar" />
			)}
		</>
	);
};

const Probe = () => {
	const location = useLocation();
	return (
		<output data-testid="location">
			{location.pathname}
			{location.search}
		</output>
	);
};

const renderAt = (url) =>
	render(
		<QueryClientProvider client={new QueryClient()}>
			<MemoryRouter initialEntries={[url]}>
				<Routes>
					<Route path="/" element={<DashboardTabs />} />
					<Route path="/calendar" element={<CalendarStrip />} />
				</Routes>
				<Probe />
			</MemoryRouter>
		</QueryClientProvider>,
	);

const strip = () =>
	screen.getByRole("navigation", { name: "Dashboard sections" });

describe("Calendar tab", () => {
	beforeEach(() => {
		Object.assign(access, { dashboard: true, hosts: true, reports: true });
	});

	it("is an icon-only button named Calendar with a tooltip", async () => {
		render(
			<HeaderTabs
				tabs={[
					{ id: "a", label: "Overview" },
					{
						id: "calendar",
						label: "Calendar",
						icon: () => <svg />,
						iconOnly: true,
					},
				]}
				active="a"
				onChange={() => {}}
			/>,
		);
		const button = screen.getByRole("button", { name: "Calendar" });
		expect(button).toHaveTextContent("");
		fireEvent.mouseEnter(button);
		expect(await screen.findByRole("tooltip")).toHaveTextContent("Calendar");
	});

	it("sits at the end of the dashboard strip and opens /calendar", async () => {
		renderAt("/");
		const buttons = within(strip()).getAllByRole("button");
		expect(buttons.at(-1)).toHaveAccessibleName("Calendar");
		fireEvent.click(buttons.at(-1));
		expect(await screen.findByText("Calendar page")).toBeInTheDocument();
		expect(screen.getByTestId("location")).toHaveTextContent(/^\/calendar$/);
	});

	it("is active on /calendar and leads back to dashboard tabs", async () => {
		renderAt("/calendar");
		expect(
			within(strip()).getByRole("button", { name: "Calendar" }),
		).toHaveAttribute("aria-current", "page");
		fireEvent.click(within(strip()).getByRole("button", { name: /patching/i }));
		expect(await screen.findByText("Patching overview")).toBeInTheDocument();
		expect(screen.getByTestId("location")).toHaveTextContent("/?tab=patching");
	});

	it("sends Overview to the bare dashboard", async () => {
		renderAt("/calendar");
		fireEvent.click(within(strip()).getByRole("button", { name: /overview/i }));
		expect(await screen.findByText("Overview grid")).toBeInTheDocument();
		expect(screen.getByTestId("location")).toHaveTextContent(/^\/$/);
	});

	it("keeps the strip on /calendar without dashboard access, showing only Calendar", () => {
		access.dashboard = false;
		access.hosts = false;
		renderAt("/calendar");
		const labels = within(strip())
			.getAllByRole("button")
			.map((b) => b.getAttribute("aria-label") || b.textContent);
		expect(labels).toEqual(["Calendar"]);
	});

	it("needs can_view_calendar, whatever else the role holds", () => {
		const auth = (calendar) => ({
			canViewHosts: () => true,
			canViewReports: () => true,
			canViewDashboard: () => true,
			canViewCalendar: () => calendar,
		});
		expect(canSeeCalendar(auth(true))).toBe(true);
		expect(canSeeCalendar(auth(false))).toBe(false);
	});
});

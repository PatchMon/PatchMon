import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, within } from "@testing-library/react";
import {
	MemoryRouter,
	Route,
	Routes,
	useLocation,
	useNavigate,
} from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import DashboardTabs from "../../components/dashboard/DashboardTabs";
import OverviewRedirect from "../../components/dashboard/OverviewRedirect";

const access = vi.hoisted(() => ({
	dashboard: true,
	hosts: true,
	reports: true,
	pmvas: true,
	alertsEnabled: true,
	settingsLoaded: true,
	reminder: false,
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: { id: "u1", show_backup_password_reminder: access.reminder },
		setBackupPasswordReminder: vi.fn(),
		canViewDashboard: () => access.dashboard,
		canViewHosts: () => access.hosts,
		canViewReports: () => access.reports,
		canViewCalendar: () => true,
		canSubscribeCalendar: () => true,
		hasModule: () => access.pmvas,
	}),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ error: vi.fn() }),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({
		settings: access.settingsLoaded
			? { alerts_enabled: access.alertsEnabled }
			: undefined,
		isLoading: !access.settingsLoaded,
	}),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isDark: false, isGlass: false }),
	useThemeOptional: () => null,
}));
vi.mock("../../pages/Dashboard", () => ({
	default: ({ onEditModeChange }) => (
		<div>
			<p>Overview grid</p>
			<button type="button" onClick={() => onEditModeChange(true)}>
				Edit dashboard
			</button>
			<button type="button" onClick={() => onEditModeChange(false)}>
				Cancel edit
			</button>
		</div>
	),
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

const LocationProbe = () => {
	const location = useLocation();
	const navigate = useNavigate();
	return (
		<>
			<output data-testid="location">
				{location.pathname}
				{location.search}
			</output>
			<button type="button" onClick={() => navigate(-1)}>
				History back
			</button>
		</>
	);
};

const renderAt = (url) =>
	render(
		<QueryClientProvider client={new QueryClient()}>
			<MemoryRouter initialEntries={[url]}>
				<Routes>
					<Route path="/" element={<DashboardTabs />} />
					<Route
						path="/patching"
						element={
							<OverviewRedirect tab="patching">
								<p>Patching page</p>
							</OverviewRedirect>
						}
					/>
					<Route
						path="/compliance"
						element={
							<OverviewRedirect tab="compliance">
								<p>Compliance page</p>
							</OverviewRedirect>
						}
					/>
					<Route
						path="/vulnerabilities"
						element={
							<OverviewRedirect tab="vulnerabilities">
								<p>Vulnerabilities page</p>
							</OverviewRedirect>
						}
					/>
					<Route
						path="/reporting"
						element={
							<OverviewRedirect tab="alerts">
								<p>Reporting page</p>
							</OverviewRedirect>
						}
					/>
				</Routes>
				<LocationProbe />
			</MemoryRouter>
		</QueryClientProvider>,
	);

const tabStrip = () =>
	screen.queryByRole("navigation", { name: "Dashboard sections" });

const tabButton = (name) =>
	within(tabStrip()).getByRole("button", { name: new RegExp(name, "i") });

describe("Dashboard tabs", () => {
	beforeEach(() => {
		Object.assign(access, {
			dashboard: true,
			hosts: true,
			reports: true,
			pmvas: true,
			alertsEnabled: true,
			settingsLoaded: true,
			reminder: false,
		});
	});

	it("opens the tab named in the URL", async () => {
		renderAt("/?tab=compliance");
		expect(await screen.findByText("Compliance overview")).toBeInTheDocument();
		expect(tabButton("Compliance")).toHaveAttribute("aria-current", "page");
		expect(screen.queryByText("Overview grid")).not.toBeInTheDocument();
	});

	it("falls back to Overview for an unknown tab and drops it from the URL", async () => {
		renderAt("/?tab=bogus");
		expect(await screen.findByText("Overview grid")).toBeInTheDocument();
		expect(tabButton("Overview")).toHaveAttribute("aria-current", "page");
		expect(screen.getByTestId("location")).toHaveTextContent(/^\/$/);
	});

	it("drops a hidden tab from the URL", async () => {
		access.alertsEnabled = false;
		renderAt("/?tab=alerts&x=1");
		expect(await screen.findByText("Overview grid")).toBeInTheDocument();
		expect(screen.getByTestId("location")).toHaveTextContent(/^\/\?x=1$/);
	});

	it("waits for settings before resolving a module tab", () => {
		access.settingsLoaded = false;
		access.alertsEnabled = false;
		renderAt("/?tab=alerts");
		expect(screen.queryByText("Alerts overview")).not.toBeInTheDocument();
		expect(screen.queryByText("Overview grid")).not.toBeInTheDocument();
		expect(tabStrip()).not.toBeInTheDocument();
		expect(screen.getByTestId("location")).toHaveTextContent("/?tab=alerts");
	});

	it("hides the tab strip while the Overview is in edit mode", () => {
		renderAt("/");
		expect(tabStrip()).toBeInTheDocument();
		fireEvent.click(screen.getByRole("button", { name: "Edit dashboard" }));
		expect(tabStrip()).not.toBeInTheDocument();
		fireEvent.click(screen.getByRole("button", { name: "Cancel edit" }));
		expect(tabStrip()).toBeInTheDocument();
	});

	it("shows the backup password reminder except while editing", () => {
		access.reminder = true;
		renderAt("/");
		const name = "Set a backup password, so you can always sign in.";
		expect(screen.getByRole("region", { name })).toBeInTheDocument();
		fireEvent.click(screen.getByRole("button", { name: "Edit dashboard" }));
		expect(screen.queryByRole("region", { name })).not.toBeInTheDocument();
	});

	it("lists the five tabs in order, then the Calendar icon", () => {
		renderAt("/");
		const labels = within(tabStrip())
			.getAllByRole("button")
			.map((b) => b.getAttribute("aria-label") || b.textContent);
		expect(labels).toEqual([
			"Overview",
			"Patching",
			"Compliance",
			"Vulnerabilities",
			"Alerts",
			"Calendar",
		]);
	});

	it("shows Edit dashboard only on the Overview tab", async () => {
		renderAt("/");
		expect(
			screen.getByRole("button", { name: "Edit dashboard" }),
		).toBeInTheDocument();
		fireEvent.click(tabButton("Patching"));
		expect(await screen.findByText("Patching overview")).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Edit dashboard" }),
		).not.toBeInTheDocument();
	});

	it("pushes the tab to the URL so back returns to the previous tab", async () => {
		renderAt("/");
		fireEvent.click(tabButton("Alerts"));
		expect(await screen.findByText("Alerts overview")).toBeInTheDocument();
		expect(screen.getByTestId("location")).toHaveTextContent("/?tab=alerts");
		fireEvent.click(screen.getByRole("button", { name: "History back" }));
		expect(await screen.findByText("Overview grid")).toBeInTheDocument();
		expect(screen.getByTestId("location")).toHaveTextContent(/^\/$/);
	});

	it("hides report tabs without can_view_reports and ignores a deep link to them", async () => {
		access.reports = false;
		renderAt("/?tab=compliance");
		expect(await screen.findByText("Overview grid")).toBeInTheDocument();
		expect(
			within(tabStrip()).queryByRole("button", { name: /compliance/i }),
		).not.toBeInTheDocument();
		expect(
			within(tabStrip()).queryByRole("button", { name: /alerts/i }),
		).not.toBeInTheDocument();
		expect(tabButton("Patching")).toBeInTheDocument();
	});

	it("hides host tabs without can_view_hosts", () => {
		access.hosts = false;
		renderAt("/?tab=patching");
		expect(screen.getByText("Overview grid")).toBeInTheDocument();
		expect(
			within(tabStrip()).queryByRole("button", { name: /patching/i }),
		).not.toBeInTheDocument();
		expect(
			within(tabStrip()).queryByRole("button", { name: /vulnerabilities/i }),
		).not.toBeInTheDocument();
	});

	it("hides Alerts when alerting is disabled", () => {
		access.alertsEnabled = false;
		renderAt("/");
		expect(
			within(tabStrip()).queryByRole("button", { name: /alerts/i }),
		).not.toBeInTheDocument();
	});

	it("keeps Vulnerabilities visible without the licence", () => {
		access.pmvas = false;
		renderAt("/");
		expect(tabButton("Vulnerabilities")).toBeInTheDocument();
	});

	it("opens the first module tab and hides Overview without the dashboard permission", async () => {
		access.dashboard = false;
		renderAt("/");
		expect(await screen.findByText("Patching overview")).toBeInTheDocument();
		expect(screen.queryByText("Overview grid")).not.toBeInTheDocument();
		expect(
			within(tabStrip()).queryByRole("button", { name: /^overview$/i }),
		).not.toBeInTheDocument();
	});

	it("keeps the strip for Calendar when only Overview is visible", () => {
		access.hosts = false;
		access.reports = false;
		renderAt("/");
		expect(screen.getByText("Overview grid")).toBeInTheDocument();
		const labels = within(tabStrip())
			.getAllByRole("button")
			.map((b) => b.getAttribute("aria-label") || b.textContent);
		expect(labels).toEqual(["Overview", "Calendar"]);
	});
});

describe("Module overview redirects", () => {
	beforeEach(() => {
		Object.assign(access, {
			dashboard: true,
			hosts: true,
			reports: true,
			pmvas: true,
			alertsEnabled: true,
			settingsLoaded: true,
			reminder: false,
		});
	});

	it("replaces ?tab=overview with the matching dashboard tab", async () => {
		renderAt("/patching?tab=overview");
		expect(await screen.findByText("Patching overview")).toBeInTheDocument();
		expect(screen.getByTestId("location")).toHaveTextContent("/?tab=patching");
	});

	it("sends the Reporting overview to the Alerts tab", async () => {
		renderAt("/reporting?tab=overview");
		expect(await screen.findByText("Alerts overview")).toBeInTheDocument();
		expect(screen.getByTestId("location")).toHaveTextContent("/?tab=alerts");
	});

	it("falls back to the dashboard Overview when the tab is hidden", async () => {
		access.alertsEnabled = false;
		renderAt("/reporting?tab=overview");
		expect(await screen.findByText("Overview grid")).toBeInTheDocument();
		expect(screen.getByTestId("location")).toHaveTextContent(/^\/$/);
	});

	it("carries other search params across", async () => {
		renderAt("/vulnerabilities?tab=overview&cve=CVE-2026-0001");
		expect(
			await screen.findByText("Vulnerabilities overview"),
		).toBeInTheDocument();
		expect(screen.getByTestId("location")).toHaveTextContent(
			"/?tab=vulnerabilities&cve=CVE-2026-0001",
		);
	});

	it("sends the Compliance overview with its profile filter", async () => {
		renderAt("/compliance?tab=overview&profile_type=openscap");
		expect(await screen.findByText("Compliance overview")).toBeInTheDocument();
		expect(screen.getByTestId("location")).toHaveTextContent(
			"/?tab=compliance&profile_type=openscap",
		);
	});

	it("does not redirect while settings are loading", () => {
		access.settingsLoaded = false;
		renderAt("/reporting?tab=overview");
		expect(screen.queryByText("Reporting page")).not.toBeInTheDocument();
		expect(screen.queryByText("Alerts overview")).not.toBeInTheDocument();
		expect(screen.getByTestId("location")).toHaveTextContent(
			"/reporting?tab=overview",
		);
	});

	it("redirects users without the dashboard permission too", async () => {
		access.dashboard = false;
		renderAt("/patching?tab=overview");
		expect(await screen.findByText("Patching overview")).toBeInTheDocument();
		expect(screen.getByTestId("location")).toHaveTextContent("/?tab=patching");
	});

	it("does not redirect other tabs", () => {
		renderAt("/patching?tab=runs");
		expect(screen.getByText("Patching page")).toBeInTheDocument();
	});
});

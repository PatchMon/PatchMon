/**
 * Unit tests for Compliance Dashboard Page
 */

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { BrowserRouter, MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ComplianceOverview from "../../components/compliance/ComplianceOverview";
import { ThemeProvider } from "../../contexts/ThemeContext";
import { ToastProvider } from "../../contexts/ToastContext";
import Compliance from "../../pages/Compliance";

// Mock ResizeObserver for recharts
global.ResizeObserver = class {
	observe() {}
	unobserve() {}
	disconnect() {}
};

// Mock the complianceAPI
vi.mock("../../utils/complianceApi", () => ({
	complianceAPI: {
		getDashboard: vi.fn(),
		getActiveScans: vi.fn(),
		triggerScan: vi.fn(),
		getSSGInfo: vi.fn(),
	},
}));

// Mock the adminHostsAPI
vi.mock("../../utils/api", () => ({
	adminHostsAPI: {
		list: vi.fn(),
	},
	dashboardAPI: { getHostFilterOptions: vi.fn() },
	settingsAPI: { get: vi.fn(), getPublic: vi.fn() },
}));

// Mock AuthContext so ThemeProvider can render (ThemeProvider uses useAuth)
const authPerms = vi.hoisted(() => ({ manage: false }));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: null,
		canManagePolicies: () => authPerms.manage,
		canManageHosts: () => authPerms.manage,
	}),
}));

// Mock react-chartjs-2 (Chart.js uses canvas, not available in jsdom)
vi.mock("react-chartjs-2", () => ({
	Bar: () => null,
	Doughnut: () => null,
	Line: () => null,
	Pie: () => null,
}));

import { adminHostsAPI, dashboardAPI, settingsAPI } from "../../utils/api";
import { complianceAPI } from "../../utils/complianceApi";

describe("Compliance Dashboard", () => {
	let queryClient;

	const mockDashboardData = {
		summary: {
			total_hosts: 10,
			average_score: 78.5,
			hosts_compliant: 6,
			hosts_warning: 2,
			hosts_critical: 3,
			unscanned: 4,
		},
		profile_type_stats: [
			{
				type: "openscap",
				hosts_scanned: 8,
				average_score: 78.5,
				total_rules: 100,
				total_passed: 79,
				total_failed: 21,
				total_warnings: 0,
			},
			{
				type: "docker-bench",
				hosts_scanned: 5,
				average_score: 72,
				total_rules: 50,
				total_passed: 36,
				total_failed: 10,
				total_warnings: 4,
			},
		],
		recent_scans: [
			{
				id: "scan-1",
				host: {
					id: "host-1",
					friendly_name: "web-server-01",
					hostname: "web-server-01.local",
				},
				profile: { name: "CIS Ubuntu 22.04 L1" },
				score: 85,
				completed_at: "2024-01-15T10:00:00Z",
			},
			{
				id: "scan-2",
				host: {
					id: "host-2",
					friendly_name: "db-server-01",
					hostname: "db-server-01.local",
				},
				profile: { name: "CIS Docker" },
				score: 72,
				completed_at: "2024-01-14T10:00:00Z",
			},
		],
		worst_hosts: [
			{
				id: "scan-3",
				host: {
					id: "host-3",
					friendly_name: "legacy-server",
					hostname: "legacy.local",
				},
				profile: { name: "CIS Ubuntu 20.04 L1" },
				score: 45,
			},
		],
	};

	beforeEach(() => {
		vi.clearAllMocks();
		window.history.replaceState(null, "", "/");
		queryClient = new QueryClient({
			defaultOptions: {
				queries: { retry: false },
			},
		});

		// Set default mock implementations
		complianceAPI.getActiveScans.mockResolvedValue({ data: [] });
		adminHostsAPI.list.mockResolvedValue({ data: [] });
		settingsAPI.getPublic.mockResolvedValue({ data: {} });
		settingsAPI.get.mockResolvedValue({
			data: {
				default_compliance_mode: "on-demand",
				compliance_scan_interval: 1440,
			},
		});
		complianceAPI.getSSGInfo.mockResolvedValue({ files: [] });
		dashboardAPI.getHostFilterOptions.mockResolvedValue({ data: {} });
	});

	const renderComponent = () => {
		return render(
			<QueryClientProvider client={queryClient}>
				<ThemeProvider>
					<ToastProvider>
						<BrowserRouter>
							<Compliance />
						</BrowserRouter>
					</ToastProvider>
				</ThemeProvider>
			</QueryClientProvider>,
		);
	};

	describe("Loading State", () => {
		it("should display loading spinner while fetching data", () => {
			complianceAPI.getDashboard.mockImplementation(
				() => new Promise(() => {}), // Never resolves
			);

			const { container } = renderComponent();

			// Should show loading spinner
			const spinner = container.querySelector(".animate-spin");
			expect(spinner).toBeInTheDocument();
		});
	});

	describe("Success State", () => {
		it("should render the compliance section tabs", async () => {
			complianceAPI.getDashboard.mockResolvedValue({ data: mockDashboardData });

			renderComponent();

			await waitFor(() => {
				expect(
					screen.getByRole("navigation", { name: "Compliance sections" }),
				).toBeInTheDocument();
			});
		});

		it("refreshes the figures, the running scans and the hosts", async () => {
			complianceAPI.getDashboard.mockResolvedValue({ data: mockDashboardData });
			renderComponent();
			await screen.findByTestId("coverage-note");
			const calls = [
				complianceAPI.getDashboard,
				complianceAPI.getActiveScans,
				adminHostsAPI.list,
			];
			for (const call of calls) expect(call).toHaveBeenCalledTimes(1);
			fireEvent.click(
				screen.getByRole("button", { name: "Refresh compliance data" }),
			);
			await waitFor(() => {
				for (const call of calls) expect(call).toHaveBeenCalledTimes(2);
			});
		});

		it("refreshes the settings tab and keeps what is not saved yet", async () => {
			complianceAPI.getDashboard.mockResolvedValue({ data: mockDashboardData });
			renderComponent();
			fireEvent.click(await screen.findByRole("button", { name: "Settings" }));
			fireEvent.change(await screen.findByRole("spinbutton"), {
				target: { value: "720" },
			});
			settingsAPI.get.mockResolvedValue({
				data: {
					default_compliance_mode: "on-demand",
					compliance_scan_interval: 360,
				},
			});
			dashboardAPI.getHostFilterOptions.mockResolvedValue({
				data: { osDistribution: [{ name: "macOS", count: 1 }] },
			});
			const refresh = screen.getByRole("button", {
				name: "Refresh compliance data",
			});
			fireEvent.click(refresh);
			expect(
				await screen.findByText(/macOS hosts use NIST mSCP/),
			).toBeVisible();
			await waitFor(() => expect(refresh).toBeEnabled());
			expect(settingsAPI.get).toHaveBeenCalledTimes(2);
			expect(complianceAPI.getSSGInfo).toHaveBeenCalledTimes(2);
			expect(screen.getByRole("spinbutton")).toHaveValue(720);
		});

		it("states which hosts the compliance results cover", async () => {
			complianceAPI.getDashboard.mockResolvedValue({ data: mockDashboardData });

			renderComponent();

			expect(await screen.findByTestId("coverage-note")).toHaveTextContent(
				"Results cover 10 scanned hosts. 4 hosts have never been scanned, so their compliance is unknown.",
			);
		});

		it("should display total hosts count", async () => {
			complianceAPI.getDashboard.mockResolvedValue({ data: mockDashboardData });

			renderComponent();

			await waitFor(() => {
				// Total hosts card shows total_hosts + unscanned (10 + 4 = 14)
				expect(screen.getByText("14")).toBeInTheDocument();
			});
		});

		it("should display average compliance score or overview stats", async () => {
			complianceAPI.getDashboard.mockResolvedValue({ data: mockDashboardData });

			renderComponent();

			await waitFor(() => {
				// Dashboard loads with summary; average may be in charts or we at least have summary cards
				expect(
					screen.getByRole("navigation", { name: "Compliance sections" }),
				).toBeInTheDocument();
				expect(screen.getAllByText("6").length).toBeGreaterThan(0);
			});
		});

		it("should display compliant hosts count", async () => {
			complianceAPI.getDashboard.mockResolvedValue({ data: mockDashboardData });

			renderComponent();

			await waitFor(() => {
				expect(screen.getAllByText("6").length).toBeGreaterThan(0);
			});
		});

		it("should display warning hosts count", async () => {
			complianceAPI.getDashboard.mockResolvedValue({ data: mockDashboardData });

			renderComponent();

			await waitFor(() => {
				expect(screen.getAllByText("2").length).toBeGreaterThan(0);
			});
		});

		it("should display critical hosts count", async () => {
			complianceAPI.getDashboard.mockResolvedValue({ data: mockDashboardData });

			renderComponent();

			await waitFor(() => {
				expect(screen.getAllByText("3").length).toBeGreaterThan(0);
			});
		});

		it("should open on the Hosts tab without an Overview tab", async () => {
			complianceAPI.getDashboard.mockResolvedValue({ data: mockDashboardData });

			renderComponent();

			const nav = await screen.findByRole("navigation", {
				name: "Compliance sections",
			});
			expect(
				within(nav).queryByRole("button", { name: /overview/i }),
			).not.toBeInTheDocument();
			expect(
				within(nav).getByRole("button", { name: /hosts/i }),
			).toHaveAttribute("aria-current", "page");
		});

		it("should display dashboard summary cards when data is loaded", async () => {
			complianceAPI.getDashboard.mockResolvedValue({ data: mockDashboardData });

			renderComponent();

			await waitFor(() => {
				expect(screen.getAllByText("Compliant").length).toBeGreaterThan(0);
				expect(screen.getAllByText("Warning").length).toBeGreaterThan(0);
				expect(screen.getAllByText("Critical").length).toBeGreaterThan(0);
			});
		});

		it("should display Never scanned card when data is loaded", async () => {
			complianceAPI.getDashboard.mockResolvedValue({ data: mockDashboardData });

			renderComponent();

			await waitFor(() => {
				expect(screen.getAllByText("Never scanned").length).toBeGreaterThan(0);
			});
		});

		it("should display overview when dashboard has worst_hosts data", async () => {
			complianceAPI.getDashboard.mockResolvedValue({ data: mockDashboardData });

			renderComponent();

			await waitFor(() => {
				expect(
					screen.getByRole("navigation", { name: "Compliance sections" }),
				).toBeInTheDocument();
				expect(screen.getByText("14")).toBeInTheDocument();
			});
		});
	});

	describe("Empty State", () => {
		it("should display zero counts when dashboard has no hosts", async () => {
			complianceAPI.getDashboard.mockResolvedValue({
				data: {
					summary: {
						total_hosts: 0,
						average_score: 0,
						hosts_compliant: 0,
						hosts_warning: 0,
						hosts_critical: 0,
						unscanned: 0,
					},
					recent_scans: [],
					worst_hosts: [],
					profile_type_stats: [],
				},
			});

			renderComponent();

			expect(
				screen.getByRole("navigation", { name: "Compliance sections" }),
			).toBeInTheDocument();
			// Total hosts card shows 0 when total_hosts + unscanned = 0
			expect((await screen.findAllByText("0")).length).toBeGreaterThan(0);
		});

		it("should display overview when worst_hosts is empty but summary has data", async () => {
			complianceAPI.getDashboard.mockResolvedValue({
				data: {
					summary: mockDashboardData.summary,
					recent_scans: mockDashboardData.recent_scans,
					worst_hosts: [],
					profile_type_stats: mockDashboardData.profile_type_stats,
				},
			});

			renderComponent();

			await waitFor(() => {
				expect(
					screen.getByRole("navigation", { name: "Compliance sections" }),
				).toBeInTheDocument();
				expect(screen.getAllByText("6").length).toBeGreaterThan(0);
			});
		});
	});

	describe("Error State", () => {
		it("should display error message when API call fails", async () => {
			complianceAPI.getDashboard.mockRejectedValue(
				new Error("Failed to fetch"),
			);

			renderComponent();

			await waitFor(() => {
				expect(
					screen.getByText(/Could not load the compliance dashboard/i),
				).toBeInTheDocument();
			});
		});
	});

	describe("Navigation", () => {
		it("should have navigation tabs for compliance sections", async () => {
			complianceAPI.getDashboard.mockResolvedValue({ data: mockDashboardData });

			renderComponent();

			await waitFor(() => {
				expect(
					screen.getByRole("navigation", { name: "Compliance sections" }),
				).toBeInTheDocument();
				expect(screen.getByText("Hosts")).toBeInTheDocument();
			});
		});
	});

	describe("Run scan on an offline host", () => {
		const table = async () => within(await screen.findByRole("table"));
		const offlineHostDashboard = {
			...mockDashboardData,
			hosts_with_latest_scan: [
				{
					host_id: "host-9",
					friendly_name: "db-prod-01",
					hostname: "db-prod-01.local",
					compliance_enabled: true,
					last_scan_date: null,
				},
			],
		};

		it("says the scan is queued and shows it waiting, not scanning", async () => {
			complianceAPI.getDashboard.mockResolvedValue({
				data: offlineHostDashboard,
			});
			complianceAPI.triggerScan.mockResolvedValue({
				data: {
					success: true,
					agentConnected: false,
					message:
						"Scan queued. The host is offline; it will start when the agent reconnects.",
				},
			});
			renderComponent();

			fireEvent.click(await (await table()).findByTitle("Run compliance scan"));

			expect(
				await screen.findByText(
					"Scan queued. db-prod-01 is offline; it will start when the agent reconnects.",
				),
			).toBeInTheDocument();
			expect(
				(await table()).getByText("Queued, host offline"),
			).toBeInTheDocument();
			expect(screen.queryByText(/Scan started for/)).toBeNull();
			expect(screen.queryAllByText("Starting...")).toHaveLength(0);
			expect(
				(await table()).getByTitle("Cancel queued scan"),
			).toBeInTheDocument();
		});

		const queuedEntry = {
			id: "compliance-scan-host-9",
			hostId: "host-9",
			hostName: "db-prod-01",
			profileType: "all",
			startedAt: new Date().toISOString(),
			status: "queued",
			connected: false,
		};

		it("still shows a scan queued for an offline host after a reload", async () => {
			complianceAPI.getDashboard.mockResolvedValue({
				data: offlineHostDashboard,
			});
			complianceAPI.getActiveScans.mockResolvedValue({
				data: { activeScans: [queuedEntry], count: 1 },
			});
			renderComponent();

			expect(
				await (await table()).findByText("Queued, host offline"),
			).toBeInTheDocument();
			expect(
				(await table()).getByTitle("Cancel queued scan"),
			).toBeInTheDocument();
			expect((await table()).queryByTitle("Run compliance scan")).toBeNull();
		});

		it("does not call a queued scan completed when it starts running", async () => {
			complianceAPI.getDashboard.mockResolvedValue({
				data: offlineHostDashboard,
			});
			complianceAPI.getActiveScans.mockResolvedValue({
				data: { activeScans: [queuedEntry], count: 1 },
			});
			renderComponent();
			await (await table()).findByText("Queued, host offline");

			complianceAPI.getActiveScans.mockResolvedValue({
				data: {
					activeScans: [
						{
							...queuedEntry,
							id: "scan-row-1",
							status: "running",
							connected: true,
						},
					],
					count: 1,
				},
			});
			await act(() =>
				queryClient.refetchQueries({ queryKey: ["compliance-active-scans"] }),
			);
			await waitFor(() =>
				expect(screen.queryAllByText("Queued, host offline")).toHaveLength(0),
			);
			expect(screen.queryByText("Compliance scan completed")).toBeNull();
		});

		it("shows the existing queued scan when Run is refused as a duplicate", async () => {
			complianceAPI.getDashboard.mockResolvedValue({
				data: offlineHostDashboard,
			});
			complianceAPI.triggerScan.mockRejectedValue({
				response: {
					status: 409,
					data: { error: "A scan is already queued or running on this host" },
				},
			});
			renderComponent();
			const run = await (await table()).findByTitle("Run compliance scan");

			complianceAPI.getActiveScans.mockResolvedValue({
				data: { activeScans: [queuedEntry], count: 1 },
			});
			fireEvent.click(run);

			expect(
				await (await table()).findByText("Queued, host offline"),
			).toBeInTheDocument();
			expect(
				screen.getByText(
					"db-prod-01: A scan is already queued or running on this host",
				),
			).toBeInTheDocument();
			expect(screen.queryByText(/Scan failed for/)).toBeNull();
		});

		it("still reports a started scan when the agent is connected", async () => {
			complianceAPI.getDashboard.mockResolvedValue({
				data: offlineHostDashboard,
			});
			complianceAPI.triggerScan.mockResolvedValue({
				data: { success: true, agentConnected: true },
			});
			renderComponent();

			fireEvent.click(await (await table()).findByTitle("Run compliance scan"));

			expect(
				await screen.findByText("Scan started for db-prod-01"),
			).toBeInTheDocument();
			expect(screen.queryAllByText("Queued, host offline")).toHaveLength(0);
		});
	});

	describe("Hosts tab coverage", () => {
		const host = (id, name, enabled, extra = {}) => ({
			host_id: id,
			friendly_name: name,
			compliance_enabled: enabled,
			compliance_mode: enabled ? "enabled" : "disabled",
			scanner_status: enabled ? "Enabled" : "Never scanned",
			last_scan_date: null,
			...extra,
		});

		beforeEach(() => {
			authPerms.manage = false;
		});

		it("lists hosts as mobile cards beside a desktop-only table", async () => {
			complianceAPI.getDashboard.mockResolvedValue({
				data: {
					...mockDashboardData,
					hosts_with_latest_scan: [
						host("h1", "web-01", true, {
							score: 92,
							passed: 40,
							failed: 2,
							skipped: 1,
							last_scan_date: "2024-01-15T10:00:00Z",
							scanner_status: "Scanned",
						}),
					],
				},
			});
			renderComponent();
			const card = await screen.findByTestId("compliance-host-card");
			expect(card.parentElement.className).toContain("md:hidden");
			expect(within(card).getByText("Compliant (92%)")).toBeInTheDocument();
			expect(
				within(card).getByRole("button", { name: "2 failed" }),
			).toBeInTheDocument();
			expect(
				within(card).getByRole("button", {
					name: "Run compliance scan on web-01",
				}),
			).toBeInTheDocument();
			expect(
				screen.getByRole("table").closest(".hidden.md\\:block"),
			).not.toBeNull();
		});

		it("explains that compliance is off when no host has it, without a link for read-only users", async () => {
			complianceAPI.getDashboard.mockResolvedValue({
				data: {
					...mockDashboardData,
					hosts_with_latest_scan: [
						host("h1", "web-01", false),
						host("h2", "web-02", false),
					],
				},
			});
			renderComponent();
			const empty = await screen.findByTestId("compliance-off");
			expect(empty).toHaveTextContent("Compliance scanning is off");
			expect(empty).toHaveTextContent(
				"None of your 2 hosts has compliance scanning turned on.",
			);
			expect(empty).toHaveTextContent("counted under Never scanned");
			expect(
				within(empty).queryByRole("link", { name: "Open Host Policies" }),
			).toBeNull();
			expect(screen.queryByRole("table")).toBeNull();

			fireEvent.click(
				within(empty).getByRole("button", { name: "Show never-scanned hosts" }),
			);
			expect(
				await screen.findByText(/Showing never-scanned hosts only/),
			).toBeInTheDocument();
			expect(
				within(screen.getByRole("table")).getByText("web-02"),
			).toBeInTheDocument();
		});

		it("links to Host Policies for users who can turn compliance on", async () => {
			authPerms.manage = true;
			complianceAPI.getDashboard.mockResolvedValue({
				data: {
					...mockDashboardData,
					hosts_with_latest_scan: [host("h1", "web-01", false)],
				},
			});
			renderComponent();
			const empty = await screen.findByTestId("compliance-off");
			expect(empty).toHaveTextContent(
				"Your host does not have compliance scanning turned on.",
			);
			expect(
				within(empty).getByRole("link", { name: "Open Host Policies" }),
			).toHaveAttribute("href", "/policies");
		});

		it("says how many hosts are hidden because compliance is off", async () => {
			authPerms.manage = true;
			complianceAPI.getDashboard.mockResolvedValue({
				data: {
					...mockDashboardData,
					hosts_with_latest_scan: [
						host("h1", "web-01", true),
						host("h2", "web-02", false),
					],
				},
			});
			renderComponent();
			const note = await screen.findByTestId("compliance-off-note");
			expect(note).toHaveTextContent(
				"1 host is not listed because compliance scanning is off for it.",
			);
			expect(
				within(note).getByRole("link", { name: "Turn it on in Host Policies" }),
			).toHaveAttribute("href", "/policies");
		});
	});

	describe("Dashboard Compliance tab", () => {
		const renderOverview = () =>
			render(
				<QueryClientProvider client={queryClient}>
					<ThemeProvider>
						<ToastProvider>
							<MemoryRouter initialEntries={["/?tab=compliance"]}>
								<Routes>
									<Route path="/" element={<ComplianceOverview />} />
									<Route path="/compliance" element={<Compliance />} />
								</Routes>
							</MemoryRouter>
						</ToastProvider>
					</ThemeProvider>
				</QueryClientProvider>,
			);

		it("names the API credential of a running scan, and only of that one", async () => {
			const running = (id, api_credential_name) => ({
				id,
				hostId: id,
				hostName: `host ${id}`,
				profileType: "openscap",
				startedAt: new Date().toISOString(),
				status: "running",
				connected: true,
				api_credential_name,
			});
			complianceAPI.getDashboard.mockResolvedValue({ data: mockDashboardData });
			complianceAPI.getActiveScans.mockResolvedValue({
				data: { activeScans: [running("a", "Nightly job"), running("b")] },
			});
			renderOverview();
			const named = await screen.findByText(
				"Started by API credential Nightly job",
			);
			expect(named.closest("a")).toHaveTextContent("host a");
			expect(screen.getAllByText(/Started by API credential/)).toHaveLength(1);
		});

		it("renders the overview stats and widgets", async () => {
			complianceAPI.getDashboard.mockResolvedValue({ data: mockDashboardData });
			renderOverview();
			await waitFor(() => {
				expect(screen.getByText("14")).toBeInTheDocument();
			});
			expect(screen.getAllByText("Never scanned").length).toBeGreaterThan(0);
		});

		it("opens the never-scanned host list on the Compliance page", async () => {
			complianceAPI.getDashboard.mockResolvedValue({ data: mockDashboardData });
			renderOverview();
			const pill = await screen.findByRole("button", {
				name: /never scanned/i,
			});
			fireEvent.click(pill);
			expect(
				await screen.findByText(/Showing never-scanned hosts only/i),
			).toBeInTheDocument();
		});
	});
});

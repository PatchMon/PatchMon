import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";
import HostDetail from "../../pages/HostDetail";
import api, { dashboardAPI } from "../../utils/api";
import { DESKTOP_WIDTH, setViewport } from "../viewport";

vi.setConfig({ testTimeout: 15000 });

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));

vi.mock("../../ee/macos/useMacLicenceGate", () => ({
	useMacLicenceGate: () => ({
		locked: false,
		destination: null,
		redirect: vi.fn(),
	}),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		hasPermission: () => true,
		hasModule: () => false,
		entitlements: {},
		canViewHosts: () => true,
		canViewPackages: () => true,
		canManageHosts: () => false,
		canManagePatching: () => false,
		canManagePolicies: () => false,
		canManageCompliance: () => false,
		canRebootHosts: () => true,
		canUseRemoteAccess: () => false,
		canViewReports: () => false,
	}),
}));

vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	const ok = (data) => vi.fn(() => Promise.resolve({ data }));
	return {
		...actual,
		default: {
			get: vi.fn((url) =>
				Promise.resolve({
					data: url.startsWith("/patching/runs")
						? { runs: [] }
						: { reboots: [] },
				}),
			),
			post: vi.fn(),
		},
		dashboardAPI: { getHostDetail: vi.fn() },
		hostGroupsAPI: { list: ok([]) },
		repositoryAPI: { getByHost: ok([]) },
		settingsAPI: { getPublic: ok({}), get: ok({}), update: ok({}) },
		userPreferencesAPI: { get: ok({}), update: ok({}) },
		alertsAPI: { getAlertConfigByType: ok({ data: {} }) },
		adminHostsAPI: {},
	};
});

vi.mock("../../utils/complianceApi", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		complianceAPI: {
			...actual.complianceAPI,
			getSSGInfo: () => Promise.resolve({}),
		},
	};
});

vi.mock("../../utils/hostPolicy", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		hostPolicyAPI: {
			getEffective: () => Promise.resolve({}),
			getDockerStatus: () => Promise.resolve({}),
		},
	};
});

const baseHost = {
	id: "h1",
	api_id: "api-h1",
	hostname: "alpha.example.com",
	friendly_name: "alpha",
	os_type: "Ubuntu",
	os_version: "22.04",
	status: "active",
	agent_version: "2.1.4",
	host_group_memberships: [],
	last_update: new Date().toISOString(),
	stats: { outdated_packages: 7, security_updates: 2 },
	host_packages: [],
	update_history: [],
	needs_reboot: true,
	reboot_reason: "Kernel updated",
};

const renderHost = (host, entry = "/hosts/h1") => {
	dashboardAPI.getHostDetail.mockResolvedValue({ data: host });
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	render(
		<QueryClientProvider client={queryClient}>
			<ToastProvider>
				<MemoryRouter initialEntries={[entry]}>
					<ConfirmProvider>
						<Routes>
							<Route path="/hosts/:hostId" element={<HostDetail />} />
						</Routes>
					</ConfirmProvider>
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);
};

beforeEach(() => {
	setViewport(DESKTOP_WIDTH);
	localStorage.clear();
	vi.stubGlobal(
		"fetch",
		vi.fn(() => new Promise(() => {})),
	);
});

afterEach(() => {
	vi.unstubAllGlobals();
});

describe("HostDetail status sentence", () => {
	it("states the host's condition above the pills", async () => {
		renderHost({ ...baseHost, ws_status: { connected: true, secure: true } });
		const sentence = await screen.findByTestId("host-status-sentence");
		expect(sentence.textContent).toBe(
			"alpha is online; 2 security updates are waiting (7 in total) and it needs a reboot.",
		);
	});

	it("uses the connection state on the host record before the live poll answers", async () => {
		renderHost({
			...baseHost,
			ws_status: {
				connected: false,
				secure: false,
				disconnected_seconds_ago: 7200,
			},
		});
		const sentence = await screen.findByTestId("host-status-sentence");
		expect(sentence.textContent).toMatch(
			/^alpha has been offline for 2 hours;/,
		);
		expect(
			screen.getByRole("button", { name: "WebSocket disconnected" }),
		).toBeTruthy();
	});

	it("does not call a validation run patching", async () => {
		api.get.mockImplementation((url) =>
			Promise.resolve({
				data: url.startsWith("/patching/runs")
					? { runs: [{ id: "v1", status: "running", dry_run: true }] }
					: { reboots: [] },
			}),
		);
		renderHost({ ...baseHost, ws_status: { connected: true } });
		const sentence = await screen.findByTestId("host-status-sentence");
		await new Promise((r) => setTimeout(r, 50));
		expect(sentence.textContent).toMatch(/^alpha is online;/);
		expect(api.get).toHaveBeenCalledWith("/patching/runs", {
			params: { host_id: "h1", status: "running", limit: 5 },
		});
	});

	it("says a real patch run is in progress", async () => {
		api.get.mockImplementation((url) =>
			Promise.resolve({
				data: url.startsWith("/patching/runs")
					? { runs: [{ id: "r1", status: "running", dry_run: false }] }
					: { reboots: [] },
			}),
		);
		renderHost({ ...baseHost, ws_status: { connected: true } });
		await waitFor(() =>
			expect(screen.getByTestId("host-status-sentence").textContent).toBe(
				"alpha is being patched; it needs a reboot.",
			),
		);
	});

	it("puts the reboot card on the System tab", async () => {
		renderHost(
			{ ...baseHost, ws_status: { connected: true } },
			"/hosts/h1?tab=system",
		);
		await screen.findByTestId("host-status-sentence");
		const headings = await screen.findAllByRole("heading", { name: "Reboot" });
		expect(headings.length).toBeGreaterThan(0);
		expect(screen.getAllByText("Kernel updated").length).toBeGreaterThan(0);
	});
});

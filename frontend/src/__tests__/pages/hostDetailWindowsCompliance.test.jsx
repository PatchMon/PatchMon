import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";
import HostDetail from "../../pages/HostDetail";
import { adminHostsAPI, dashboardAPI } from "../../utils/api";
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
		canManageCompliance: () => true,
		canRebootHosts: () => false,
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
			get: vi.fn(() => Promise.resolve({ data: { runs: [], reboots: [] } })),
			post: vi.fn(),
		},
		dashboardAPI: { getHostDetail: vi.fn() },
		hostGroupsAPI: { list: ok([]) },
		repositoryAPI: { getByHost: ok([]) },
		settingsAPI: { getPublic: ok({}), get: ok({}), update: ok({}) },
		userPreferencesAPI: { get: ok({}), update: ok({}) },
		alertsAPI: { getAlertConfigByType: ok({ data: {} }) },
		adminHostsAPI: {
			getIntegrations: ok({ data: { integrations: { compliance: true } } }),
			getIntegrationSetupStatus: vi.fn(),
			requestComplianceStatus: ok({}),
		},
	};
});

vi.mock("../../utils/complianceApi", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		complianceAPI: {
			...actual.complianceAPI,
			getSSGInfo: () => Promise.resolve({ data: {} }),
			getLatestScan: () => Promise.resolve({ data: null }),
			getHostScans: () => Promise.resolve({ data: { scans: [] } }),
			getInstallJobStatus: () => Promise.resolve({ data: { status: "none" } }),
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

const NOTICE =
	"This agent cannot scan Windows yet. Update the agent to check this server against Microsoft's Azure security baseline.";
const NO_BASELINE =
	"No security baseline for this system: the baseline covers Windows Server, not Windows desktop";
const FAILED = "All compliance tools failed to install";

const renderCompliance = (
	osType,
	status,
	{
		tab = "compliance",
		components,
		message = FAILED,
		scanner_info,
		loadError,
	} = {},
) => {
	adminHostsAPI.getIntegrationSetupStatus.mockImplementation(() =>
		loadError
			? Promise.reject(loadError)
			: Promise.resolve({
					data: { status: { status, components, message, scanner_info } },
				}),
	);
	dashboardAPI.getHostDetail.mockResolvedValue({
		data: {
			id: "h1",
			api_id: "api-h1",
			hostname: "alpha",
			friendly_name: "alpha",
			os_type: osType,
			os_version: "1",
			status: "active",
			host_group_memberships: [],
			last_update: new Date().toISOString(),
			stats: {},
			host_packages: [],
			update_history: [],
			ws_status: { connected: true, secure: true },
		},
	});
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<ToastProvider>
				<MemoryRouter initialEntries={[`/hosts/h1?tab=${tab}`]}>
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
		vi.fn(() =>
			Promise.resolve({
				ok: true,
				json: () => Promise.resolve({ data: { connected: true } }),
			}),
		),
	);
});

afterEach(() => {
	vi.unstubAllGlobals();
});

describe("Compliance tab on a Windows host", () => {
	it("offers a scan and shows what the server is checked as", async () => {
		renderCompliance("Windows Server 2022", "ready", {
			components: {
				"windows-baseline": "ready",
				"docker-bench": "unavailable",
			},
			scanner_info: {
				windows_baseline_available: true,
				windows_baseline_version: "azure-docs c0102f05, osconfig d0fbae55",
				windows_baseline_os: "Windows Server 2022 (domain member)",
				available_profiles: [
					{
						id: "ms_azure_server",
						xccdf_id: "ms_azure_server",
						name: "Windows Server baseline (adapted from Microsoft Azure)",
						type: "windows-baseline",
					},
				],
			},
		});
		expect(
			await screen.findByText("Windows Server 2022 (domain member)"),
		).toBeInTheDocument();
		expect(
			await screen.findByRole("button", { name: "Run scan now" }),
		).toBeEnabled();
		expect(screen.queryByText(NOTICE)).toBeNull();
		expect(document.body.textContent).not.toMatch(/install scanner|SSG/i);
	});

	it("does not ask for an agent update while compliance is off", async () => {
		adminHostsAPI.getIntegrations.mockResolvedValueOnce({
			data: { data: { integrations: { compliance: false } } },
		});
		renderCompliance("Windows Server 2022", "error", {
			components: { openscap: "failed" },
		});
		await waitFor(() =>
			expect(adminHostsAPI.getIntegrationSetupStatus).toHaveBeenCalled(),
		);
		await screen.findAllByText("alpha");
		expect(screen.queryByText(NOTICE)).toBeNull();
	});

	it("says that the scanner status is unknown when it could not be loaded", async () => {
		renderCompliance("Windows Server 2022", undefined, {
			loadError: Object.assign(new Error("unavailable"), {
				response: { status: 503, data: {} },
			}),
		});
		expect(
			await screen.findByTitle("The scanner status could not be loaded"),
		).toBeDisabled();
		expect(
			screen.getByText("Compliance scanner").nextElementSibling,
		).toHaveTextContent("Unknown");
		expect(screen.queryByText("Not reported yet")).toBeNull();
	});

	it("explains why a Windows desktop has no scan", async () => {
		renderCompliance("Windows 11 Pro", "error", {
			components: { "windows-baseline": "unavailable" },
			message: NO_BASELINE,
		});
		expect(await screen.findAllByText(NO_BASELINE)).not.toHaveLength(0);
		await screen.findByText("Not available");
		expect(screen.queryByText(NOTICE)).toBeNull();
	});
});

describe("Compliance tab scanner install", () => {
	it.each(["error", "partial"])(
		"is not offered on Windows with an older agent (status %s)",
		async (status) => {
			renderCompliance("Windows Server 2022", status);
			expect(await screen.findAllByText(NOTICE)).not.toHaveLength(0);
			await screen.findByText(status === "partial" ? "Ready" : "Not available");
			expect(
				screen.queryByRole("button", {
					name: /install scanner|retry install/i,
				}),
			).toBeNull();
			expect(document.body.textContent).not.toMatch(/install scanner/i);
			expect(screen.queryByTitle("Install scanner first")).toBeNull();
		},
	);

	it.each(["Ubuntu", "FreeBSD"])("is still offered on %s", async (osType) => {
		renderCompliance(osType, "error");
		expect(
			await screen.findByRole("button", { name: "Install scanner" }),
		).toBeInTheDocument();
		expect(screen.queryByText(NOTICE)).toBeNull();
	});
});

describe("Policy tab compliance status", () => {
	it.each([
		[{ openscap: "failed", "docker-bench": "unavailable" }],
		[undefined],
	])(
		"asks for an agent update on Windows (components %j)",
		async (components) => {
			renderCompliance("Windows Server 2022", "error", {
				tab: "policy",
				components,
			});
			expect(await screen.findAllByText(NOTICE)).not.toHaveLength(0);
			expect(screen.queryByText("Installation Failed")).toBeNull();
			expect(screen.queryByText(FAILED)).toBeNull();
		},
	);

	it.each([
		["Windows Server 2022", { openscap: "failed", "docker-bench": "failed" }],
		["Ubuntu", { openscap: "failed", "docker-bench": "unavailable" }],
	])(
		"keeps the failure on %s with components %j",
		async (osType, components) => {
			renderCompliance(osType, "error", { tab: "policy", components });
			expect(
				await screen.findAllByText("Installation Failed"),
			).not.toHaveLength(0);
			expect(screen.getAllByText(FAILED)).not.toHaveLength(0);
			expect(screen.queryByText(NOTICE)).toBeNull();
		},
	);

	it("shows Docker Bench as ready on Windows with an older agent", async () => {
		renderCompliance("Windows Server 2022", "partial", {
			tab: "policy",
			components: {
				openscap: "failed",
				"docker-bench": "ready",
				"oscap-docker": "failed",
			},
		});
		expect(await screen.findAllByText("Docker Bench ready")).not.toHaveLength(
			0,
		);
		expect(screen.getAllByText(NOTICE)).not.toHaveLength(0);
		expect(screen.queryByText("Partial Installation")).toBeNull();
		expect(screen.queryByText(FAILED)).toBeNull();
	});

	it.each([
		["Windows Server 2022", { openscap: "ready", "docker-bench": "failed" }],
		["Windows Server 2022", { "docker-bench": "ready", other: "failed" }],
		["Windows Server 2022", undefined],
		["Ubuntu", { openscap: "failed", "docker-bench": "ready" }],
	])(
		"keeps the partial warning on %s with components %j",
		async (osType, components) => {
			renderCompliance(osType, "partial", { tab: "policy", components });
			expect(
				await screen.findAllByText("Partial Installation"),
			).not.toHaveLength(0);
			expect(screen.queryByText("Docker Bench ready")).toBeNull();
			expect(screen.queryByText(NOTICE)).toBeNull();
		},
	);
});

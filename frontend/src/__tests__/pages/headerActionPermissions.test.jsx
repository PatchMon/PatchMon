import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ToastProvider } from "../../contexts/ToastContext";
import HostDetail from "../../pages/HostDetail";
import Hosts from "../../pages/Hosts";
import PackageDetail from "../../pages/PackageDetail";
import Packages from "../../pages/Packages";
import { DESKTOP_WIDTH, setViewport } from "../viewport";

vi.setConfig({ testTimeout: 15000 });

const { perms } = vi.hoisted(() => ({ perms: { current: new Set() } }));

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));

vi.mock("../../hooks/useMacLicenceGate", () => ({
	useMacLicenceGate: () => ({
		locked: false,
		destination: null,
		redirect: vi.fn(),
	}),
}));

vi.mock("../../contexts/AuthContext", () => {
	const has = (key) => perms.current.has(key);
	return {
		useAuth: () => ({
			hasPermission: has,
			hasModule: () => false,
			entitlements: {},
			canViewHosts: () => has("can_view_hosts"),
			canViewPackages: () => has("can_view_packages"),
			canManageHosts: () => has("can_manage_hosts"),
			canManagePatching: () => has("can_manage_patching"),
			canManagePolicies: () => false,
			canRebootHosts: () => false,
			canUseRemoteAccess: () => false,
		}),
	};
});

vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	const ok = (data) => vi.fn(() => Promise.resolve({ data }));
	const host = {
		id: "h1",
		api_id: "api-h1",
		hostname: "alpha.example.com",
		friendly_name: "alpha",
		os_type: "Ubuntu",
		os_version: "22.04",
		status: "active",
		agent_version: "2.1.4",
		host_group_memberships: [],
		updatesCount: 3,
		securityUpdatesCount: 1,
		last_update: new Date().toISOString(),
		stats: {},
		host_packages: [],
		update_history: [],
	};
	return {
		...actual,
		dashboardAPI: {
			getHosts: ok({ items: [host], total: 1, limit: 50, offset: 0 }),
			getHostFilterOptions: ok({ osDistribution: [] }),
			getHostCounts: ok({ total: 1 }),
			getWsStatusSummary: ok({}),
			getHostDetail: ok(host),
			getStats: ok({ cards: {} }),
			getHostOptions: ok([{ id: "h1", friendly_name: "alpha" }]),
		},
		packagesAPI: {
			getAll: ok({
				packages: [],
				pagination: { total: 0, pages: 1 },
				totalInstalls: 0,
			}),
			getCategories: ok([]),
			getById: ok({ id: "p1", name: "openssl", description: "", stats: {} }),
			getHosts: ok({
				hosts: [
					{
						hostId: "h1",
						friendlyName: "alpha",
						hostname: "alpha",
						osType: "debian",
						needsUpdate: true,
						currentVersion: "1",
						availableVersion: "2",
					},
				],
				pagination: { total: 1, pages: 1, page: 1, limit: 25 },
			}),
			getActivity: ok({ data: [] }),
		},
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

const renderAt = (entry, element, path) => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={queryClient}>
			<ToastProvider>
				<MemoryRouter initialEntries={[entry]}>
					<Routes>
						<Route path={path} element={element} />
					</Routes>
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);
};

const viewOnly = ["can_view_hosts", "can_view_packages"];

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

describe("Hosts page Add Host", () => {
	it("is hidden from users who can only view hosts", async () => {
		perms.current = new Set(viewOnly);
		renderAt("/hosts", <Hosts />, "/hosts");
		await screen.findAllByText("alpha");
		expect(screen.queryByRole("button", { name: /Add Host/ })).toBeNull();
	});

	it("is shown to users who can manage hosts", async () => {
		perms.current = new Set([...viewOnly, "can_manage_hosts"]);
		renderAt("/hosts", <Hosts />, "/hosts");
		await screen.findAllByText("alpha");
		expect(screen.getByRole("button", { name: /Add Host/ })).toBeTruthy();
	});
});

describe("Host page Patch all", () => {
	const patchAll = () => screen.queryByRole("button", { name: /^Patch all:/ });

	it("is hidden from host managers without patching permission", async () => {
		perms.current = new Set([...viewOnly, "can_manage_hosts"]);
		renderAt("/hosts/h1", <HostDetail />, "/hosts/:hostId");
		await screen.findAllByText("alpha");
		expect(patchAll()).toBeNull();
	});

	it("is shown to users who can manage patching", async () => {
		perms.current = new Set([...viewOnly, "can_manage_patching"]);
		renderAt("/hosts/h1", <HostDetail />, "/hosts/:hostId");
		await screen.findAllByText("alpha");
		expect(patchAll()).toBeTruthy();
	});
});

describe("Packages page Patch all", () => {
	const patchAll = () =>
		screen.queryByRole("button", { name: "Patch all packages on this host" });

	it("is hidden from host managers without patching permission", async () => {
		perms.current = new Set([...viewOnly, "can_manage_hosts"]);
		renderAt("/packages?host=h1", <Packages />, "/packages");
		await screen.findByRole("button", { name: "Search packages" });
		expect(patchAll()).toBeNull();
	});

	it("is shown to users who can manage patching", async () => {
		perms.current = new Set([...viewOnly, "can_manage_patching"]);
		renderAt("/packages?host=h1", <Packages />, "/packages");
		expect(
			await screen.findByRole("button", {
				name: "Patch all packages on this host",
			}),
		).toBeTruthy();
	});
});

describe("Package page per-host Patch", () => {
	const patchButtons = () => screen.queryAllByRole("button", { name: "Patch" });

	it("is hidden from host managers without patching permission", async () => {
		perms.current = new Set([...viewOnly, "can_manage_hosts"]);
		renderAt("/packages/p1", <PackageDetail />, "/packages/:packageId");
		await screen.findAllByText("alpha");
		expect(patchButtons()).toHaveLength(0);
	});

	it("is shown to users who can manage patching", async () => {
		perms.current = new Set([...viewOnly, "can_manage_patching"]);
		renderAt("/packages/p1", <PackageDetail />, "/packages/:packageId");
		await screen.findAllByText("alpha");
		expect(patchButtons().length).toBeGreaterThan(0);
	});
});

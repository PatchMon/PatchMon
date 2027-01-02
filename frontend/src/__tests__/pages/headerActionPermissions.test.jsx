import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";
import HostDetail from "../../pages/HostDetail";
import Hosts from "../../pages/Hosts";
import PackageDetail from "../../pages/PackageDetail";
import Packages from "../../pages/Packages";
import { dashboardAPI } from "../../utils/api";
import { DESKTOP_WIDTH, setViewport } from "../viewport";

vi.setConfig({ testTimeout: 15000 });

const { perms } = vi.hoisted(() => ({ perms: { current: new Set() } }));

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
			canManageCompliance: () => has("can_manage_compliance"),
			canRebootHosts: () => has("can_reboot_hosts"),
			canUseRemoteAccess: () => false,
			canViewReports: () => has("can_view_reports"),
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

vi.mock("../../utils/patchingApi", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		patchingAPI: {
			...actual.patchingAPI,
			getRuns: () => Promise.resolve({ runs: [] }),
		},
	};
});

vi.mock("../../utils/rebootApi", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		rebootAPI: { ...actual.rebootAPI, listForHost: () => Promise.resolve([]) },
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
					<ConfirmProvider>
						<Routes>
							<Route path={path} element={element} />
						</Routes>
					</ConfirmProvider>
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

	describe("by outdated package count", () => {
		let original;
		const withOutdated = (count) =>
			dashboardAPI.getHostDetail.mockImplementation(async () => {
				const { data } = await original();
				return { data: { ...data, stats: { outdated_packages: count } } };
			});
		beforeEach(() => {
			original = dashboardAPI.getHostDetail.getMockImplementation();
			perms.current = new Set([...viewOnly, "can_manage_patching"]);
		});
		afterEach(() => {
			dashboardAPI.getHostDetail.mockImplementation(original);
		});

		it("is disabled with the reason and no emphasis when nothing is outdated", async () => {
			withOutdated(0);
			renderAt("/hosts/h1", <HostDetail />, "/hosts/:hostId");
			await screen.findAllByText("alpha");
			const button = screen.getByRole("button", {
				name: "Patch all: Nothing to patch",
			});
			expect(button).toBeDisabled();
			expect(button.closest(".emphasis-frame")).toBeNull();
		});

		it("carries the emphasis frame when packages are outdated", async () => {
			withOutdated(4);
			renderAt("/hosts/h1", <HostDetail />, "/hosts/:hostId");
			await screen.findAllByText("alpha");
			expect(patchAll().closest(".emphasis-frame")).not.toBeNull();
			expect(patchAll()).not.toHaveAccessibleName(
				"Patch all: Nothing to patch",
			);
		});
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

describe("Hosts page selection and bulk actions", () => {
	const selectAlpha = () =>
		screen.queryByRole("button", { name: "Select alpha" });
	const bulkBar = () =>
		screen.getByRole("region", { name: /Bulk host actions/ });

	it("offers no row selection to users with no bulk action", async () => {
		perms.current = new Set(viewOnly);
		renderAt("/hosts", <Hosts />, "/hosts");
		await screen.findAllByText("alpha");
		expect(selectAlpha()).toBeNull();
	});

	it("shows no bulk bar for a selection passed in the URL", async () => {
		perms.current = new Set(viewOnly);
		renderAt("/hosts?filter=selected&selected=h1", <Hosts />, "/hosts");
		await screen.findAllByText("alpha");
		expect(
			screen.queryByRole("region", { name: /Bulk host actions/ }),
		).toBeNull();
	});

	it("shows patching users only the patch action", async () => {
		perms.current = new Set([...viewOnly, "can_manage_patching"]);
		renderAt("/hosts", <Hosts />, "/hosts");
		await screen.findAllByText("alpha");
		fireEvent.click(selectAlpha());
		const bar = bulkBar();
		expect(
			within(bar).getByRole("button", { name: "Patch selected hosts" }),
		).toBeTruthy();
		for (const name of [
			/Fetch Reports/,
			/Assign to Group/,
			/Apply pending changes/,
			/Reboot selected/,
			/^Delete/,
		]) {
			expect(within(bar).queryByRole("button", { name })).toBeNull();
		}
	});

	it("shows host managers the host actions", async () => {
		perms.current = new Set([...viewOnly, "can_manage_hosts"]);
		renderAt("/hosts", <Hosts />, "/hosts");
		await screen.findAllByText("alpha");
		fireEvent.click(selectAlpha());
		const bar = bulkBar();
		for (const name of [/Fetch Reports/, /Assign to Group/, /^Delete/]) {
			expect(within(bar).getByRole("button", { name })).toBeTruthy();
		}
		expect(
			within(bar).queryByRole("button", { name: /Reboot selected/ }),
		).toBeNull();
	});

	it("hides the rename pencil from users who cannot manage hosts", async () => {
		perms.current = new Set([...viewOnly, "can_manage_patching"]);
		renderAt("/hosts", <Hosts />, "/hosts");
		await screen.findAllByText("alpha");
		expect(screen.queryAllByTitle("Edit")).toHaveLength(0);
	});

	it("shows the rename pencil to host managers", async () => {
		perms.current = new Set([...viewOnly, "can_manage_hosts"]);
		renderAt("/hosts", <Hosts />, "/hosts");
		await screen.findAllByText("alpha");
		expect(screen.queryAllByTitle("Edit").length).toBeGreaterThan(0);
	});
});

describe("Host page actions", () => {
	const managed = [/^Fetch report/, /API keys|Deploy agent/, "Delete"];
	const openActions = () =>
		fireEvent.click(screen.getByRole("button", { name: "Actions" }));

	it("shows a read-only user no host-changing actions", async () => {
		perms.current = new Set(viewOnly);
		renderAt("/hosts/h1", <HostDetail />, "/hosts/:hostId");
		await screen.findAllByText("alpha");
		openActions();
		for (const name of managed) {
			expect(screen.queryByRole("menuitem", { name }), name).toBeNull();
		}
		expect(screen.queryByRole("menuitem", { name: /^Reboot/ })).toBeNull();
		expect(screen.queryAllByTitle("Edit")).toHaveLength(0);
		expect(screen.queryByRole("button", { name: /Save Notes/ })).toBeNull();
		expect(
			screen.queryByRole("button", { name: /Update Now|Offline/ }),
		).toBeNull();
		expect(screen.getByRole("menuitem", { name: "Refresh" })).toBeTruthy();
	});

	it("shows host managers the host actions", async () => {
		perms.current = new Set([...viewOnly, "can_manage_hosts"]);
		renderAt("/hosts/h1", <HostDetail />, "/hosts/:hostId");
		await screen.findAllByText("alpha");
		openActions();
		for (const name of managed) {
			expect(screen.getByRole("menuitem", { name }), name).toBeTruthy();
		}
		expect(screen.queryAllByTitle("Edit").length).toBeGreaterThan(0);
	});

	it("shows the reboot action only to users who can reboot", async () => {
		perms.current = new Set([...viewOnly, "can_reboot_hosts"]);
		renderAt("/hosts/h1", <HostDetail />, "/hosts/:hostId");
		await screen.findAllByText("alpha");
		openActions();
		expect(screen.getByRole("menuitem", { name: /^Reboot/ })).toBeTruthy();
	});
});

describe("Pending host setup dialog", () => {
	let original;
	beforeEach(() => {
		original = dashboardAPI.getHostDetail.getMockImplementation();
		dashboardAPI.getHostDetail.mockImplementation(async () => {
			const { data } = await original();
			return { data: { ...data, status: "pending", machine_id: null } };
		});
	});

	afterEach(() => {
		dashboardAPI.getHostDetail.mockImplementation(original);
	});

	it("does not open for users who cannot manage hosts", async () => {
		perms.current = new Set(viewOnly);
		renderAt("/hosts/h1", <HostDetail />, "/hosts/:hostId");
		await screen.findAllByText("alpha");
		expect(screen.queryByText(/Host Setup/)).toBeNull();
	});

	it("opens for host managers", async () => {
		perms.current = new Set([...viewOnly, "can_manage_hosts"]);
		renderAt("/hosts/h1", <HostDetail />, "/hosts/:hostId");
		expect(await screen.findByText(/Host Setup/)).toBeTruthy();
	});
});

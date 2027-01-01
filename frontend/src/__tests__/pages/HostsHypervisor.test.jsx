import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ToastProvider } from "../../contexts/ToastContext";
import Hosts from "../../pages/Hosts";
import { dashboardAPI } from "../../utils/api";
import { hostsToCsv } from "../../utils/hostsExport";
import filterOptions from "../fixtures/hypervisor/server/hosts_filter_hypervisors.json";
import hostsRow from "../fixtures/hypervisor/server/hosts_row_hypervisor.json";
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
		canViewHosts: () => true,
		canViewPackages: () => true,
		canManagePatching: () => true,
		canRebootHosts: () => true,
		canManageHosts: () => true,
	}),
}));

vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	const ok = (data) => vi.fn(() => Promise.resolve({ data }));
	return {
		...actual,
		dashboardAPI: {
			getHosts: ok({
				items: [
					{
						id: "h1",
						api_id: "a1",
						hostname: "web-01",
						friendly_name: "web-01",
						os_type: "Ubuntu",
						os_version: "22.04",
						status: "active",
						agent_version: "2.1.0",
						host_group_memberships: [],
						updatesCount: 0,
						securityUpdatesCount: 0,
						last_update: new Date().toISOString(),
						hypervisor: {
							node_host_id: "node-1",
							node_name: "pve1",
							platform: "proxmox",
							external_id: "104",
							id_label: "VMID",
							kind: "vm",
						},
					},
					{
						id: "h2",
						api_id: "a2",
						hostname: "metal",
						friendly_name: "metal",
						os_type: "Debian",
						status: "active",
						host_group_memberships: [],
						last_update: new Date().toISOString(),
						hypervisor: null,
					},
				],
				total: 2,
				limit: 50,
				offset: 0,
			}),
			getHostFacets: vi.fn(({ column }) =>
				Promise.resolve({
					data:
						column === "reporting"
							? {
									column,
									values: [
										{ value: "stale", count: 12 },
										{ value: "reporting", count: 5 },
									],
									distinct: 2,
									truncated: false,
								}
							: column === "group"
								? {
										column,
										values: [
											{ value: "g1", count: 4 },
											{ value: "~none", count: 2 },
										],
										distinct: 2,
										truncated: false,
									}
								: {
										column,
										values: [
											{ value: "ubuntu", count: 7 },
											{ value: "debian", count: 3 },
											{ value: "", count: 1 },
										],
										distinct: 3,
										truncated: false,
									},
				}),
			),
			getHostFilterOptions: ok({
				osDistribution: [],
				hypervisors: [
					{ node_host_id: "node-1", node_name: "pve1", platform: "proxmox" },
				],
			}),
			getHostCounts: ok({ total: 1 }),
			getWsStatusSummary: ok({}),
		},
		hostGroupsAPI: { list: ok([{ id: "g1", name: "Web" }]) },
		settingsAPI: { getPublic: ok({}), get: ok({}), update: ok({}) },
		userPreferencesAPI: {
			get: ok({
				hosts_column_config: [
					{ id: "hypervisor", visible: true, order: 2 },
					{ id: "guest_id", visible: true, order: 3 },
				],
			}),
			update: ok({}),
		},
		alertsAPI: { getAlertConfigByType: ok({ data: {} }) },
		adminHostsAPI: {},
	};
});

let location;
const Probe = () => {
	location = useLocation();
	return null;
};

const renderAt = (entry) => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={queryClient}>
			<ToastProvider>
				<MemoryRouter initialEntries={[entry]}>
					<Hosts />
					<Probe />
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);
};

beforeEach(() => {
	setViewport(DESKTOP_WIDTH);
	dashboardAPI.getHosts.mockClear();
	dashboardAPI.getHostFacets.mockClear();
	localStorage.clear();
	vi.stubGlobal(
		"fetch",
		vi.fn(() =>
			Promise.resolve({ ok: true, json: () => Promise.resolve({ data: {} }) }),
		),
	);
});

afterEach(() => {
	vi.unstubAllGlobals();
});

const lastList = () => dashboardAPI.getHosts.mock.calls.at(-1)[0];

beforeEach(() => {
	setViewport(DESKTOP_WIDTH);
	vi.clearAllMocks();
});

describe("Hosts and their hypervisors", () => {
	it("shows the hypervisor and guest ID, and a plain 'Not linked' otherwise", async () => {
		renderAt("/hosts");
		const linked = (await screen.findAllByText("web-01"))[0].closest("tr");
		expect(within(linked).getByRole("link", { name: "pve1" })).toHaveAttribute(
			"href",
			"/hosts/node-1?tab=guests",
		);
		expect(within(linked).getByText("104")).toBeInTheDocument();
		const plain = screen.getAllByText("metal")[0].closest("tr");
		expect(within(plain).getAllByText("Not linked")).toHaveLength(2);
	});

	it("filters by hypervisor and guest type, and clears each from its chip", async () => {
		renderAt("/hosts");
		await screen.findAllByText("web-01");
		fireEvent.click(screen.getByRole("button", { name: "Filters" }));
		fireEvent.change(await screen.findByLabelText("Hypervisor"), {
			target: { value: "node-1" },
		});
		await waitFor(() => expect(lastList().hypervisor).toBe("node-1"));
		fireEvent.change(screen.getByLabelText("Guest type"), {
			target: { value: "container" },
		});
		await waitFor(() => expect(lastList().guest_kind).toBe("container"));
		expect(location.search).toBe("?hypervisor=node-1&guest_kind=container");
		fireEvent.click(
			screen.getByRole("button", { name: "Remove filter Hypervisor: pve1" }),
		);
		await waitFor(() => expect(lastList().hypervisor).toBeUndefined());
		expect(lastList().guest_kind).toBe("container");
	});

	it("offers the same filters in the column headers", async () => {
		renderAt("/hosts");
		await screen.findAllByText("web-01");
		fireEvent.click(await screen.findByRole("button", { name: "Filter VMID" }));
		const dialog = await screen.findByRole("dialog", { name: "Filter VMID" });
		fireEvent.click(within(dialog).getByRole("button", { name: "Not linked" }));
		await waitFor(() => expect(lastList().guest_kind).toBe("none"));
	});

	it("ignores a guest type it does not know", async () => {
		renderAt("/hosts?guest_kind=evil");
		await screen.findAllByText("web-01");
		expect(lastList().guest_kind).toBeUndefined();
	});

	describe.each([
		["as sent by the server", {}, "pve1"],
		[
			"with null for the hypervisor",
			{ node_host_id: null, node_name: null },
			null,
		],
		[
			"with nothing for the hypervisor",
			{ node_host_id: undefined, node_name: undefined },
			null,
		],
	])("a row %s", (_name, changes, name) => {
		const hypervisor = { ...hostsRow.hypervisor, ...changes };
		const host = {
			id: "h1",
			api_id: "a1",
			hostname: "db-01",
			friendly_name: "db-01",
			os_type: "Debian",
			status: "active",
			host_group_memberships: [],
			hypervisor,
		};
		const empty = /\b(null|undefined)\b/i;

		it.each([
			["desktop", DESKTOP_WIDTH],
			["phone", 390],
		])("reads well on a %s", async (_size, width) => {
			setViewport(width);
			dashboardAPI.getHosts.mockResolvedValueOnce({
				data: { items: [host], total: 1, limit: 50, offset: 0 },
			});
			renderAt("/hosts");
			const shown = await screen.findByText(name ?? "Unnamed hypervisor");
			const link = shown.closest("a");
			if (name) {
				expect(link).toHaveAttribute(
					"href",
					`/hosts/${hostsRow.hypervisor.node_host_id}?tab=guests`,
				);
			} else {
				expect(link).toBeNull();
			}
			expect(document.body.textContent).toMatch(/104/);
			expect(document.body.textContent).not.toMatch(empty);
			for (const a of document.body.querySelectorAll("a[href]")) {
				expect(a.getAttribute("href")).not.toMatch(empty);
			}
		});

		it("exports without filler words", () => {
			const csv = hostsToCsv(
				[host],
				[
					{ id: "hypervisor", label: "Hypervisor" },
					{ id: "guest_id", label: "VMID" },
				],
			);
			expect(csv).toBe(`\uFEFFHypervisor,VMID\r\n${name ?? ""},104\r\n`);
		});
	});

	it("lists only hypervisors it can filter by", async () => {
		dashboardAPI.getHostFilterOptions.mockResolvedValueOnce({
			data: {
				osDistribution: [],
				hypervisors: [
					...filterOptions.hypervisors,
					{ node_host_id: "n2", node_name: null, platform: "proxmox" },
					{ node_host_id: null, node_name: null, platform: "proxmox" },
				],
			},
		});
		renderAt("/hosts");
		await screen.findAllByText("web-01");
		fireEvent.click(screen.getByRole("button", { name: "Filters" }));
		const select = await screen.findByLabelText("Hypervisor");
		await waitFor(() =>
			expect(
				[...select.options].map(({ value, label }) => [value, label]),
			).toEqual([
				["all", "All"],
				[filterOptions.hypervisors[0].node_host_id, "pve1"],
				["n2", "Unnamed hypervisor"],
			]),
		);
	});
});

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ToastProvider } from "../../contexts/ToastContext";
import Hosts from "../../pages/Hosts";
import { dashboardAPI, formatDate, userPreferencesAPI } from "../../utils/api";
import { hostsToCsv } from "../../utils/hostsExport";
import { DESKTOP_WIDTH, MOBILE_WIDTH, setViewport } from "../viewport";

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
	const host = (id, name, autoUpdate) => ({
		id,
		api_id: `api-${id}`,
		hostname: `${name}.example.com`,
		friendly_name: name,
		os_type: "Ubuntu",
		os_version: "22.04",
		status: "active",
		auto_update: autoUpdate,
		agent_version: "2.1.4",
		host_group_memberships: [],
		updatesCount: 3,
		securityUpdatesCount: 1,
		last_update: new Date().toISOString(),
	});
	return {
		...actual,
		dashboardAPI: {
			getHosts: ok({
				items: [
					{
						...host("h1", "alpha", true),
						last_patched_at: "2026-12-20T03:00:00Z",
						last_patch_run: {
							id: "run-9",
							status: "failed",
							scheduled_at: null,
							stopping: false,
						},
					},
					{
						...host("h2", "bravo", false),
						last_patched_at: null,
						last_patch_run: null,
					},
				],
				total: 2,
				limit: 50,
				offset: 0,
			}),
			getHostFilterOptions: ok({ osDistribution: [] }),
			getHostCounts: ok({ total: 2 }),
			getWsStatusSummary: ok({}),
		},
		hostGroupsAPI: { list: ok([]) },
		settingsAPI: { getPublic: ok({}), get: ok({}), update: ok({}) },
		userPreferencesAPI: { get: ok({}), update: ok({}) },
		alertsAPI: { getAlertConfigByType: ok({ data: {} }) },
		adminHostsAPI: {},
	};
});

const renderHosts = () => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={queryClient}>
			<ToastProvider>
				<MemoryRouter initialEntries={["/hosts"]}>
					<Hosts />
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);
};

const rows = (container) =>
	Array.from(container.querySelectorAll("tr[data-host-row]"));

const headerLabel = (th) => {
	const clone = th.cloneNode(true);
	for (const node of clone.querySelectorAll(".sr-only")) node.remove();
	return clone.textContent.trim();
};

const headerTexts = (container) =>
	Array.from(container.querySelectorAll("thead th")).map(headerLabel);

const withColumns = (hosts_column_config) =>
	userPreferencesAPI.get.mockImplementation(() =>
		Promise.resolve({ data: { hosts_column_config } }),
	);

beforeEach(() => {
	setViewport(DESKTOP_WIDTH);
	localStorage.clear();
	userPreferencesAPI.get.mockImplementation(() =>
		Promise.resolve({ data: {} }),
	);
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

describe("Hosts patch columns", () => {
	it("shows both columns after Reboot by default", async () => {
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		const texts = headerTexts(container);
		expect(texts.slice(texts.indexOf("Reboot"))).toEqual([
			"Reboot",
			"Last patched",
			"Last patch status",
			"Group",
			"OS",
			"Last update",
			"Agent",
			"Integrations",
			"Actions",
		]);
	});

	it("adds them after Reboot in a saved layout and keeps the rest of it", async () => {
		const saved = [
			"select",
			"host",
			"notes",
			"last_update",
			"os",
			"uptime",
			"group",
			"ws_status",
			"status",
			"updates",
			"security_updates",
			"needs_reboot",
			"hostname",
			"ip",
			"os_version",
			"agent_version",
			"config_version",
			"auto_update",
			"integrations",
			"ssg_version",
			"hypervisor",
			"guest_id",
			"actions",
		];
		const hidden = new Set(["ip", "os_version", "group", "integrations"]);
		withColumns(
			saved.map((id, order) => ({ id, order, visible: !hidden.has(id) })),
		);
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		await waitFor(() => expect(headerTexts(container)).toContain("Notes"));
		expect(headerTexts(container).slice(1)).toEqual([
			"Name",
			"Notes",
			"Last update",
			"OS",
			"Uptime",
			"WebSocket",
			"Reporting",
			"Updates",
			"Security",
			"Reboot",
			"Last patched",
			"Last patch status",
			"Hostname",
			"Agent",
			"Config version",
			"Auto-update",
			"SSG version",
			"Hypervisor",
			"VMID",
			"Actions",
		]);
	});

	it("keeps them where the user put them, or hidden", async () => {
		withColumns([
			{ id: "host", visible: true, order: 1 },
			{ id: "last_patch_status", visible: true, order: 0 },
			{ id: "last_patched", visible: false, order: 5 },
		]);
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		await waitFor(() =>
			expect(headerTexts(container)).not.toContain("Last patched"),
		);
		const texts = headerTexts(container);
		expect(texts.indexOf("Last patch status")).toBeLessThan(
			texts.indexOf("Name"),
		);
	});

	it("shows the date and links the status to its run", async () => {
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		const [alpha, bravo] = rows(container);
		expect(
			within(alpha).getByText(formatDate("2026-12-20T03:00:00Z")),
		).toBeInTheDocument();
		const link = within(alpha).getByRole("link", {
			name: "Last patch run of alpha: Failed",
		});
		expect(link).toHaveAttribute("href", "/patching/runs/run-9");
		expect(within(bravo).getByText("Never")).toBeInTheDocument();
		expect(
			within(bravo).queryByRole("link", { name: /Last patch run/ }),
		).toBeNull();
	});

	it("asks the server for the last patch", async () => {
		renderHosts();
		await screen.findAllByText("alpha");
		expect(dashboardAPI.getHosts).toHaveBeenLastCalledWith(
			expect.objectContaining({ lastPatch: "true" }),
		);
	});

	it("sorts on the server by either column", async () => {
		renderHosts();
		await screen.findAllByText("alpha");
		for (const [name, sort] of [
			[/^Last patched/, "last_patched"],
			[/^Last patch status/, "last_patch_status"],
		]) {
			fireEvent.click(screen.getByRole("button", { name }));
			await waitFor(() =>
				expect(dashboardAPI.getHosts).toHaveBeenLastCalledWith(
					expect.objectContaining({ sort, order: "asc" }),
				),
			);
		}
	});

	it("shows both on the phone card", async () => {
		setViewport(MOBILE_WIDTH);
		renderHosts();
		await screen.findAllByText("alpha");
		expect(screen.getAllByText("Last patched:")).toHaveLength(2);
		expect(
			screen.getByRole("link", { name: "Last patch run of alpha: Failed" }),
		).toHaveAttribute("href", "/patching/runs/run-9");
	});

	it("exports the date as ISO 8601 and the status by its label", () => {
		const columns = [
			{ id: "last_patched", label: "Last patched" },
			{ id: "last_patch_status", label: "Last patch status" },
		];
		const csv = hostsToCsv(
			[
				{
					last_patched_at: "2026-12-20T03:00:00Z",
					last_patch_run: { id: "r", status: "timed_out" },
				},
				{
					last_patched_at: null,
					last_patch_run: { id: "r", status: "cancelled", stopping: true },
				},
				{ last_patched_at: null, last_patch_run: null },
			],
			columns,
		);
		expect(csv.slice(1).split("\r\n")).toEqual([
			"Last patched,Last patch status",
			"2026-12-20T03:00:00Z,Timed out",
			",Stopping",
			",",
			"",
		]);
	});
});

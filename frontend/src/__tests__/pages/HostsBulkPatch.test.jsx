import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
} from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import Hosts from "../../pages/Hosts";
import { dashboardAPI } from "../../utils/api";

const { auth, toast, wizard } = vi.hoisted(() => ({
	auth: { canManageHosts: true, canManagePatching: true, modules: true },
	toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
	wizard: { props: null },
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		canManageHosts: () => auth.canManageHosts,
		canManagePatching: () => auth.canManagePatching,
		hasModule: () => auth.modules,
	}),
}));
vi.mock("../../contexts/ToastContext", () => ({ useToast: () => toast }));
vi.mock("../../components/PatchWizard", () => ({
	default: (props) => {
		wizard.props = props;
		return <div data-testid="wizard" />;
	},
}));
vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	const ok = (data) => vi.fn(() => Promise.resolve({ data }));
	return {
		...actual,
		dashboardAPI: {
			getHosts: vi.fn(),
			getHostDetail: vi.fn(),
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

const host = (id, os) => ({
	id,
	api_id: `api-${id}`,
	hostname: id,
	friendly_name: id,
	os_type: os,
	os_version: "1",
	status: "active",
	host_group_memberships: [],
	updatesCount: 0,
	securityUpdatesCount: 0,
	last_update: new Date().toISOString(),
});

const Path = () => <div data-testid="path">{useLocation().pathname}</div>;

const renderHosts = (entry = "/hosts") =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter initialEntries={[entry]}>
				<Hosts />
				<Path />
			</MemoryRouter>
		</QueryClientProvider>,
	);

const selectHost = async (name) => {
	const cells = await screen.findAllByText(name);
	const row = cells.map((c) => c.closest("tr")).find(Boolean);
	fireEvent.click(row.querySelector("button"));
};

const clickPatch = () => fireEvent.click(screen.getByText("Patch Selected"));

// "b" is selected through the URL but is not on the loaded page.
const openAcrossPages = async () => {
	renderHosts("/hosts?filter=selected&selected=a,b");
	await screen.findAllByText("a");
	clickPatch();
};

beforeEach(() => {
	vi.clearAllMocks();
	auth.canManageHosts = true;
	auth.canManagePatching = true;
	auth.modules = true;
	wizard.props = null;
	localStorage.clear();
	dashboardAPI.getHosts.mockResolvedValue({
		data: { items: [host("a", "Ubuntu")], total: 1, limit: 50, offset: 0 },
	});
	dashboardAPI.getHostDetail.mockResolvedValue({ data: host("b", "Windows") });
	vi.stubGlobal(
		"fetch",
		vi.fn(() =>
			Promise.resolve({ ok: true, json: () => Promise.resolve({ data: {} }) }),
		),
	);
});

describe("bulk Patch Selected", () => {
	it("opens the wizard with every selected host, including off-page and Windows ones", async () => {
		await openAcrossPages();
		await screen.findByTestId("wizard");
		expect(wizard.props.presetHosts.map((h) => [h.id, h.os_type])).toEqual([
			["a", "Ubuntu"],
			["b", "Windows"],
		]);
		expect(wizard.props).toMatchObject({
			mode: "trigger",
			patchType: "patch_all",
			lockHosts: true,
		});
	});

	it("does not open a partial wizard when a host cannot be loaded", async () => {
		dashboardAPI.getHostDetail.mockRejectedValue(new Error("boom"));
		await openAcrossPages();
		await waitFor(() =>
			expect(toast.error).toHaveBeenCalledWith(
				"Could not load the selected hosts: boom",
			),
		);
		expect(screen.queryByTestId("wizard")).toBeNull();
	});

	it("says so when a selected host no longer exists", async () => {
		dashboardAPI.getHostDetail.mockRejectedValue({ response: { status: 404 } });
		await openAcrossPages();
		await screen.findByTestId("wizard");
		expect(toast.warning).toHaveBeenCalledWith(
			"1 selected host no longer exists and will not be patched.",
		);
		expect(wizard.props.presetHosts.map((h) => h.id)).toEqual(["a"]);
	});

	it.each([
		["permission", { canManagePatching: false }],
		["module", { modules: false }],
	])("hides the button without the patching %s", async (_, override) => {
		Object.assign(auth, override);
		renderHosts();
		await selectHost("a");
		await screen.findByText("1 host selected");
		expect(screen.queryByText("Patch Selected")).toBeNull();
	});

	it.each([
		[
			"patch",
			{ runs: [{ runId: "r1", immediate: true }] },
			"/patching/runs/r1",
			null,
		],
		[
			"patch",
			{ runs: [{ runId: "r1", immediate: true }], deferred: true },
			"/hosts",
			"Queued 1 patch run. View progress in Patching.",
		],
		[
			"patch",
			{ runs: [{ runId: "r1" }, { runId: "r2" }] },
			"/hosts",
			"Queued 2 patch runs. View progress in Patching.",
		],
		[
			"approval",
			{ runs: [{ runId: "r1" }] },
			"/hosts",
			"Submitted 1 patch run for approval",
		],
	])("after %s with %j goes to %s", async (mode, info, path, message) => {
		renderHosts();
		await selectHost("a");
		clickPatch();
		await screen.findByTestId("wizard");
		act(() => {
			wizard.props.onSuccess(mode, info);
			wizard.props.onClose();
		});
		expect(screen.getByTestId("path").textContent).toBe(path);
		if (message) expect(toast.success).toHaveBeenCalledWith(message);
		else expect(toast.success).not.toHaveBeenCalled();
		expect(screen.queryByTestId("wizard")).toBeNull();
	});
});

describe("bulk Reboot", () => {
	const load = (...items) =>
		dashboardAPI.getHosts.mockResolvedValue({
			data: { items, total: items.length, limit: 50, offset: 0 },
		});
	// The table also has a sortable "Reboot" column header.
	const buttons = () =>
		screen
			.queryAllByRole("button", { name: "Reboot" })
			.filter((b) => !b.closest("th"));
	const button = () => buttons()[0];

	it("is hidden without can_manage_hosts", async () => {
		auth.canManageHosts = false;
		renderHosts();
		await selectHost("a");
		await screen.findByText("1 host selected");
		expect(buttons()).toEqual([]);
	});

	it("is disabled when no selected host needs a restart", async () => {
		renderHosts();
		await selectHost("a");
		expect(button().disabled).toBe(true);
	});

	it("lists hosts needing a restart, counts the rest as skipped and includes off-page ones", async () => {
		load({ ...host("a", "Ubuntu"), needs_reboot: true }, host("c", "Debian"));
		renderHosts("/hosts?filter=selected&selected=a,b,c");
		await screen.findAllByText("a");
		fireEvent.click(button());
		const dialog = screen.getByRole("dialog");
		expect(dialog.textContent).toContain("Reboot 2 hosts");
		expect(dialog.textContent).toContain("1 host not on this page");
		expect(dialog.textContent).toContain("1 host skipped");
		expect(
			[...dialog.querySelectorAll("li")].map((l) => l.textContent),
		).toEqual(["a"]);
	});
});

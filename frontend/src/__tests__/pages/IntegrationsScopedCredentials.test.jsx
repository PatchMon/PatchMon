import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import Integrations from "../../pages/settings/Integrations";
import api from "../../utils/api";

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		entitlements: { ui: { mac_agents: "unlicensed" } },
		canManageLicense: () => false,
		hasPermission: () => false,
	}),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: { admin_mode: false } }),
}));
const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock("../../contexts/ToastContext", () => ({ useToast: () => toast }));
const groups = vi.hoisted(() => ({ list: [] }));
vi.mock("../../utils/api", () => ({
	default: { get: vi.fn(), post: vi.fn(), patch: vi.fn(), delete: vi.fn() },
	dashboardAPI: { getHosts: vi.fn(() => Promise.resolve({ data: [] })) },
	hostGroupsAPI: { list: vi.fn(() => Promise.resolve({ data: groups.list })) },
	formatDate: (d) => String(d),
	settingsAPI: {
		get: vi.fn(() => Promise.resolve({ data: {} })),
		getServerUrl: vi.fn(() =>
			Promise.resolve({ data: { server_url: "https://pm.example.test" } }),
		),
	},
}));

const action = (key, label, extra) => ({
	key,
	label,
	description: `About ${label}`,
	available: true,
	grantable: true,
	reason: "",
	...extra,
});
const resource = (key, label, actions, extra) => ({
	key,
	label,
	description: "",
	available: true,
	reason: "",
	actions,
	...extra,
});
const RESOURCES = [
	resource("host", "Hosts", [
		action("get", "Read"),
		action("delete", "Delete"),
		action("create", "Create"),
	]),
	resource("patching", "Patching", [
		action("get", "Read"),
		action("run", "Run"),
	]),
	resource("reboot", "Reboots", [
		action("run", "Reboot", {
			grantable: false,
			reason: "Your role cannot reboot hosts.",
		}),
	]),
	resource("alert", "Alerts", [
		action("get", "Read", {
			grantable: false,
			reason: "Your role cannot view reports.",
		}),
	]),
	resource("vulnerability", "Vulnerabilities", [action("get", "Read")], {
		available: false,
		reason: "The Vulnerabilities module is not active.",
	}),
];

const token = (extra) => ({
	id: "t1",
	token_name: "Ansible",
	token_key: "key-1",
	is_active: true,
	max_hosts_per_day: 100,
	metadata: { integration_type: "api" },
	scopes: { host: ["get"] },
	allowed_host_group_ids: [],
	...extra,
});

let tokens;
let scopesAnswer;

beforeEach(() => {
	vi.clearAllMocks();
	tokens = [];
	groups.list = [
		{ id: "g1", name: "Web" },
		{ id: "g2", name: "Database" },
	];
	scopesAnswer = () => Promise.resolve({ data: { resources: RESOURCES } });
	api.get.mockImplementation((url) => {
		if (url === "/auto-enrollment/tokens")
			return Promise.resolve({ data: tokens });
		if (url === "/auto-enrollment/scopes") return scopesAnswer();
		return Promise.resolve({ data: groups.list });
	});
	api.patch.mockResolvedValue({ data: {} });
	api.post.mockImplementation((_url, data) =>
		Promise.resolve({ data: { token: { id: "t2", ...data } } }),
	);
});

const show = () =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter
				initialEntries={["/settings/integrations?tab=scoped-credentials"]}
			>
				<ConfirmProvider>
					<Integrations />
				</ConfirmProvider>
			</MemoryRouter>
		</QueryClientProvider>,
	);
const press = (name) => fireEvent.click(screen.getByRole("button", { name }));
const button = (name) => screen.getByRole("button", { name });
const openCreate = async () => {
	show();
	fireEvent.click(
		await screen.findByRole("button", { name: "New Credential" }),
	);
	await screen.findByRole("button", { name: "Read everything" });
	fireEvent.change(screen.getByLabelText(/token name/i), {
		target: { value: "CI" },
	});
};
const chooseAllHosts = () =>
	fireEvent.click(screen.getByRole("radio", { name: "All hosts" }));
const openEdit = async (extra) => {
	tokens = [token(extra)];
	show();
	fireEvent.click(await screen.findByRole("button", { name: "Edit" }));
	await screen.findByRole("button", { name: "Read everything" });
};
const sent = async (method) => {
	await waitFor(() => expect(method).toHaveBeenCalledTimes(1));
	return method.mock.calls[0][1];
};

describe("scopes from the catalogue", () => {
	it("marks writes and gives the reason for what cannot be chosen", async () => {
		await openCreate();
		expect(button("Hosts Read")).toBeEnabled();
		expect(button("Patching Run Write")).toBeEnabled();
		expect(button("Reboots Reboot Write")).toBeDisabled();
		expect(screen.getByText("Your role cannot reboot hosts.")).toBeVisible();
		expect(button("Vulnerabilities Read")).toBeDisabled();
		expect(
			screen.getByText("The Vulnerabilities module is not active."),
		).toBeVisible();
	});

	it("ticks only the reads that can be given, and sends them", async () => {
		await openCreate();
		expect(button("Create Token")).toBeDisabled();
		expect(screen.getByText("Choose at least one permission.")).toBeVisible();
		press("Read everything");
		expect(button("Create Token")).toBeDisabled();
		expect(screen.getByText(/^Choose which hosts it can reach/)).toBeVisible();
		chooseAllHosts();
		press("Create Token");
		const body = await sent(api.post);
		expect(body.scopes).toEqual({ host: ["get"], patching: ["get"] });
		expect(body.all_hosts).toBe(true);
		expect(body).not.toHaveProperty("allowed_host_group_ids");
	});

	it("keeps saving off and offers a retry when the catalogue fails", async () => {
		scopesAnswer = () => Promise.reject(new Error("down"));
		show();
		fireEvent.click(
			await screen.findByRole("button", { name: "New Credential" }),
		);
		const retry = await screen.findByRole("button", { name: /try again/i });
		expect(button("Create Token")).toBeDisabled();
		scopesAnswer = () => Promise.resolve({ data: { resources: RESOURCES } });
		fireEvent.click(retry);
		expect(
			await screen.findByRole("button", { name: "Hosts Read" }),
		).toBeVisible();
	});

	it("shows that the catalogue is loading, with saving off", async () => {
		scopesAnswer = () => new Promise(() => {});
		show();
		fireEvent.click(
			await screen.findByRole("button", { name: "New Credential" }),
		);
		expect(screen.getByText("Loading permissions")).toBeVisible();
		expect(button("Create Token")).toBeDisabled();
	});

	it("warns about risky actions and says which hosts they reach", async () => {
		await openCreate();
		press("Hosts Read");
		expect(screen.queryByText(/This credential can/)).toBeNull();
		press("Patching Run Write");
		press("Hosts Delete Write");
		const warning = screen.getByText(
			"This credential can start patching and delete hosts.",
		).parentElement;
		expect(warning).not.toHaveTextContent("It reaches");
		chooseAllHosts();
		expect(warning).toHaveTextContent("It reaches all hosts.");
		fireEvent.click(screen.getByRole("radio", { name: /only these/i }));
		expect(warning).toHaveTextContent("No host group is chosen yet.");
		fireEvent.click(await screen.findByRole("button", { name: "Web" }));
		expect(warning).toHaveTextContent("It reaches only hosts in Web.");
	});

	it("lets a permission above the editor's role be kept or removed", async () => {
		await openEdit({ scopes: { reboot: ["run"] } });
		const reboot = button("Reboots Reboot Write");
		expect(reboot).toHaveAttribute("aria-pressed", "true");
		fireEvent.click(reboot);
		expect(reboot).toHaveAttribute("aria-pressed", "false");
		press("Update Credential");
		expect((await sent(api.patch)).scopes).toEqual({});
	});
});

describe("a credential left without permissions", () => {
	const HINT = "No permission is chosen, so this credential can do nothing.";

	it("can be saved, with a hint", async () => {
		await openEdit();
		expect(screen.queryByText(HINT)).toBeNull();
		press("Hosts Read");
		expect(screen.getByText(HINT)).toBeVisible();
		press("Update Credential");
		expect((await sent(api.patch)).scopes).toEqual({});
	});

	it("has the hint when only unused permissions are left", async () => {
		await openEdit({ scopes: { host: ["put"] } });
		expect(screen.getByText(HINT)).toBeVisible();
	});
});

describe("hosts created per day", () => {
	const field = () => screen.queryByLabelText("Max Hosts Per Day");

	it("is asked for only with the permission to create hosts", async () => {
		await openEdit({ max_hosts_per_day: 7 });
		expect(field()).toBeNull();
		press("Hosts Create Write");
		expect(field()).toHaveValue(7);
		expect(
			screen.getByText(/can create through the API each day/),
		).toBeVisible();
		fireEvent.change(field(), { target: { value: "12" } });
		press("Update Credential");
		expect((await sent(api.patch)).max_hosts_per_day).toBe(12);
	});

	it("sends the stored value when the field is hidden again", async () => {
		await openEdit({ max_hosts_per_day: 7 });
		press("Hosts Create Write");
		fireEvent.change(field(), { target: { value: "12" } });
		press("Hosts Create Write");
		expect(field()).toBeNull();
		press("Update Credential");
		expect((await sent(api.patch)).max_hosts_per_day).toBe(7);
	});

	it("is sent for a new credential", async () => {
		await openCreate();
		press("Hosts Create Write");
		fireEvent.change(field(), { target: { value: "5" } });
		chooseAllHosts();
		press("Create Token");
		expect((await sent(api.post)).max_hosts_per_day).toBe(5);
	});
});

describe("older host permissions", () => {
	it("are never offered, even if the catalogue lists them", async () => {
		scopesAnswer = () =>
			Promise.resolve({
				data: {
					resources: [
						resource("host", "Hosts", [
							action("get", "Read"),
							action("put", "Replace hosts"),
						]),
					],
				},
			});
		await openCreate();
		expect(screen.queryByText("Replace hosts")).toBeNull();
		expect(screen.queryByText("Not used")).toBeNull();
	});

	it("can be removed one by one and stay when untouched", async () => {
		await openEdit({ scopes: { host: ["get", "put", "patch", "update"] } });
		expect(screen.getByText("Not used")).toBeVisible();
		press("Remove Hosts (put)");
		expect(
			screen.queryByRole("button", { name: "Remove Hosts (put)" }),
		).toBeNull();
		press("Update Credential");
		expect((await sent(api.patch)).scopes).toEqual({
			host: ["get", "patch", "update"],
		});
	});
});

describe("host group limit", () => {
	it("needs a group, can be searched, and is sent", async () => {
		await openCreate();
		press("Read everything");
		fireEvent.click(screen.getByRole("radio", { name: /only these/i }));
		expect(button("Create Token")).toBeDisabled();
		expect(
			screen.getByText("Choose at least one host group, or All hosts."),
		).toBeVisible();
		await screen.findByRole("button", { name: "Web" });
		const search = screen.getByLabelText("Search host groups");
		fireEvent.change(search, { target: { value: "data" } });
		expect(fireEvent.keyDown(search, { key: "Enter" })).toBe(false);
		await waitFor(() =>
			expect(screen.queryByRole("button", { name: "Web" })).toBeNull(),
		);
		press("Database");
		press("Create Token");
		const body = await sent(api.post);
		expect(body.allowed_host_group_ids).toEqual(["g2"]);
		expect(body).not.toHaveProperty("all_hosts");
	});

	it("warns before a limit is taken off", async () => {
		await openEdit({ allowed_host_group_ids: ["g1"] });
		expect(screen.queryByText(/removing the host group limit/)).toBeNull();
		fireEvent.click(screen.getByRole("radio", { name: "All hosts" }));
		expect(
			screen.getByText("You are removing the host group limit."),
		).toBeVisible();
		press("Update Credential");
		const body = await sent(api.patch);
		expect(body.all_hosts).toBe(true);
		expect(body).not.toHaveProperty("allowed_host_group_ids");
	});

	const REFUSED = "Your role does not cover all permissions of this one.";
	const refuse = () =>
		api.patch.mockRejectedValueOnce({
			response: { status: 403, data: { error: REFUSED } },
		});

	it.each([
		["taking the limit off", "radio", "All hosts"],
		["adding a group", "button", "Database"],
	])("shows a refusal of %s at the field", async (_what, role, name) => {
		await openEdit({ allowed_host_group_ids: ["g1"] });
		refuse();
		fireEvent.click(await screen.findByRole(role, { name }));
		press("Update Credential");
		expect(await screen.findByRole("alert")).toHaveTextContent(REFUSED);
		expect(screen.getByRole("radiogroup")).toHaveAccessibleDescription(
			expect.stringContaining(REFUSED),
		);
		expect(screen.getByRole("dialog")).toBeVisible();
		expect(toast.error).not.toHaveBeenCalled();
		fireEvent.click(
			screen.getByRole("radio", {
				name: role === "radio" ? /only these/i : "All hosts",
			}),
		);
		expect(screen.queryByRole("alert")).toBeNull();
	});

	it("keeps other refusals out of the field", async () => {
		await openEdit({ allowed_host_group_ids: ["g1"] });
		refuse();
		press("Hosts Delete Write");
		press("Update Credential");
		await waitFor(() => expect(toast.error).toHaveBeenCalledWith(REFUSED));
		expect(screen.queryByRole("alert")).toBeNull();
	});

	it("warns at a ticked action that a limited credential is refused", async () => {
		const WARNING =
			"The server will refuse this while the credential is limited to host groups.";
		scopesAnswer = () =>
			Promise.resolve({
				data: {
					resources: [
						resource("host", "Hosts", [
							action("get", "Read"),
							action("edit", "Edit", { works_with_group_limit: true }),
						]),
						resource("host_group", "Host groups", [
							action("manage", "Manage", { works_with_group_limit: false }),
						]),
					],
				},
			});
		await openCreate();
		const manage = button("Host groups Manage Write");
		press("Hosts Read");
		press("Hosts Edit Write");
		fireEvent.click(manage);
		expect(screen.queryByText(WARNING)).toBeNull();
		fireEvent.click(screen.getByRole("radio", { name: /only these/i }));
		expect(screen.getAllByText(WARNING)).toHaveLength(1);
		expect(manage).toHaveAccessibleDescription(
			expect.stringContaining(WARNING),
		);
		fireEvent.click(manage);
		expect(screen.queryByText(WARNING)).toBeNull();
	});

	it("does not warn when there was no limit", async () => {
		await openEdit();
		fireEvent.click(screen.getByRole("radio", { name: /only these/i }));
		fireEvent.click(screen.getByRole("radio", { name: "All hosts" }));
		expect(screen.queryByText(/removing the host group limit/)).toBeNull();
	});

	it("keeps a deleted group until it is removed", async () => {
		await openEdit({ allowed_host_group_ids: ["g1", "gone"] });
		const dialog = within(screen.getByRole("dialog"));
		expect(await dialog.findByText("Deleted group")).toBeVisible();
		press("Update Credential");
		expect((await sent(api.patch)).allowed_host_group_ids).toEqual([
			"g1",
			"gone",
		]);
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
		api.patch.mockClear();
		press("Edit");
		fireEvent.click(
			await screen.findByRole("button", { name: "Remove Deleted group" }),
		);
		press("Update Credential");
		expect((await sent(api.patch)).allowed_host_group_ids).toEqual(["g1"]);
	});

	it("does not carry an abandoned edit into a new credential", async () => {
		await openEdit({
			scopes: { host: ["put", "delete"] },
			allowed_host_group_ids: ["g1"],
		});
		press("Cancel");
		press("New Credential");
		expect(screen.queryByText("Not used")).toBeNull();
		expect(button("Hosts Delete Write")).toHaveAttribute(
			"aria-pressed",
			"false",
		);
		for (const name of ["All hosts", /only these/i])
			expect(screen.getByRole("radio", { name })).not.toBeChecked();
	});
});

describe("sharing with approvers", () => {
	it("is warned about for starting runs only", async () => {
		await openCreate();
		press("Hosts Delete Write");
		const warning = screen.getByText(/^This credential can/).parentElement;
		expect(warning).not.toHaveTextContent("approve runs");
		press("Patching Run Write");
		expect(warning).toHaveTextContent(
			"Do not share it with people who approve runs",
		);
	});
});

describe("disabling and deleting", () => {
	const JOBS =
		"Runs and reboots this credential started and that are still waiting will be cancelled. Runs a second person approved go on.";
	const open = async (extra) => {
		tokens = [token(extra)];
		show();
		await screen.findByRole("button", { name: "Edit" });
	};
	const inDialog = (name) =>
		fireEvent.click(
			within(screen.getByRole("dialog")).getByRole("button", { name }),
		);

	it.each([[{ patching: ["run"] }], [{ reboot: ["run"] }]])(
		"asks before disabling %j",
		async (scopes) => {
			await open({ scopes });
			press("Disable");
			expect(await screen.findByText(JOBS)).toBeVisible();
			expect(screen.queryByText("This action cannot be undone")).toBeNull();
			inDialog("Cancel");
			await waitFor(() => expect(screen.queryByText(JOBS)).toBeNull());
			expect(api.patch).not.toHaveBeenCalled();
			press("Disable");
			await screen.findByText(JOBS);
			inDialog("Disable credential");
			expect(await sent(api.patch)).toEqual({ is_active: false });
		},
	);

	it("does not ask when the credential cannot patch or reboot", async () => {
		await open({ scopes: { patching: ["get", "dry_run", "stop"] } });
		press("Disable");
		expect(await sent(api.patch)).toEqual({ is_active: false });
		expect(screen.queryByRole("dialog")).toBeNull();
	});

	it("does not ask before enabling", async () => {
		await open({ scopes: { patching: ["run"] }, is_active: false });
		press("Enable");
		expect(await sent(api.patch)).toEqual({ is_active: true });
		expect(screen.queryByRole("dialog")).toBeNull();
	});

	it.each([
		[{ patching: ["run"] }, 1],
		[{ host: ["get"] }, 0],
	])("deleting %j mentions waiting jobs %i times", async (scopes, times) => {
		api.delete.mockResolvedValue({ data: {} });
		await open({ scopes });
		press("Delete Ansible");
		await screen.findByRole("dialog");
		expect(screen.queryAllByText(JOBS)).toHaveLength(times);
		inDialog("Delete token");
		await waitFor(() => expect(api.delete).toHaveBeenCalledTimes(1));
	});
});

describe("credential list", () => {
	it("names permissions and host groups", async () => {
		tokens = [
			token({
				scopes: { host: ["get", "put"], patching: ["run"] },
				allowed_host_group_ids: ["g1", "g2", "gone"],
			}),
		];
		show();
		expect(await screen.findByText("Hosts: Read")).toBeVisible();
		expect(screen.getByText("Patching: Run")).toBeVisible();
		expect(screen.getByText("Not used: Hosts (put)")).toBeVisible();
		expect(
			await screen.findByText(
				"Only host groups: Web, Database, 1 deleted group",
			),
		).toBeVisible();
	});

	it("tells no limit from groups that are all gone", async () => {
		tokens = [
			token({ id: "a", allowed_host_group_ids: null }),
			token({ id: "b", allowed_host_group_ids: ["gone"] }),
		];
		show();
		expect(
			await screen.findByText("No host. All its host groups were deleted."),
		).toBeVisible();
		expect(screen.getAllByText("All hosts")).toHaveLength(1);
	});

	it("does not call groups deleted when they could not be loaded", async () => {
		tokens = [token({ allowed_host_group_ids: ["g1"] })];
		const get = api.get.getMockImplementation();
		api.get.mockImplementation((url) =>
			url === "/host-groups" ? Promise.reject(new Error("down")) : get(url),
		);
		show();
		expect(
			await screen.findByText(
				"Only host groups: 1 host group (names not loaded)",
			),
		).toBeVisible();
		expect(screen.queryByText(/deleted/)).toBeNull();
	});
});

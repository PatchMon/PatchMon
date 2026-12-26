import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import {
	afterEach,
	beforeAll,
	beforeEach,
	describe,
	expect,
	it,
	vi,
} from "vitest";
import { copyText } from "../../utils/clipboard";
import { pageLoaders } from "../../utils/routePrefetch";
import FirstClientWarning from "../msp/manage/FirstClientWarning";
import { address, openApp, pageText } from "./mspApp";
import { CLIENT_USER, createMspServer } from "./mspServer";

vi.mock("../../utils/clipboard", () => ({ copyText: vi.fn(async () => true) }));
vi.mock("canvas-confetti", () => ({ default: vi.fn() }));
vi.mock("react-chartjs-2", () => ({
	Bar: () => null,
	Doughnut: () => null,
	Line: () => null,
	Pie: () => null,
}));

const STAFF = {
	id: "u-staff",
	username: "morgan",
	email: "morgan@provider.example",
	role: "admin",
	accepted_release_notes_versions: [],
};
const ALL = {
	can_view_hosts: true,
	can_manage_hosts: true,
	can_view_users: true,
	can_manage_users: true,
};
const USERS = [
	{ ...STAFF, is_active: true },
	{
		id: "u-sam",
		username: "sam",
		email: "sam@coastline.example",
		role: "patchmon_msp_client",
		is_active: true,
	},
	{
		id: "u-kit",
		username: "kit",
		email: "kit@provider.example",
		role: "readonly",
		is_active: true,
	},
];
const ROLES = [
	{ role: "superadmin", can_view_hosts: true },
	{ role: "admin", can_view_hosts: true },
	{
		role: "host_manager",
		can_view_dashboard: true,
		can_view_hosts: true,
		can_manage_hosts: true,
		can_manage_patching: true,
	},
	{ role: "auditor", can_view_reports: true },
];
const GROUPS = [
	{ id: "g1", name: "Coastline servers", color: "#111111" },
	{ id: "g2", name: "Brightwell servers", color: "#222222" },
	{ id: "g3", name: "Test machines", color: "#333333" },
];

const clientsAnswer = (over = {}) => ({
	clients: [
		{
			id: "c1",
			name: "Coastline Cars",
			host_groups: [{ id: "g1", name: "Coastline servers" }],
			host_count: 20,
			user_count: 1,
		},
		{
			id: "c2",
			name: "Brightwell School",
			host_groups: [{ id: "g2", name: "Brightwell servers" }],
			host_count: 88,
			user_count: 0,
		},
	],
	conflicts: [],
	logins: { state: "ready", message: "" },
	...over,
});

const SAM_ENTRY = {
	user_id: "u-sam",
	client_id: "c1",
	client_name: "Coastline Cars",
	role: "host_manager",
};
const unassigned = (id) => ({
	user_id: id,
	client_id: null,
	client_name: null,
	role: null,
});
const stranger = (id, over = {}) => ({
	id: `u-${id}`,
	username: id,
	email: `${id}@elsewhere.example`,
	role: "patchmon_msp_client",
	is_active: true,
	...over,
});

const createStaffServer = ({
	permissions = ALL,
	modules = { msp: "active" },
	clients = clientsAnswer(),
	clientUsers = [SAM_ENTRY],
	users = USERS,
	writes = {},
	more = {},
} = {}) => {
	const sent = [];
	const reads = {
		"GET /version/current": { version: "2.2.0" },
		"GET /release-notes/2.2.0": { exists: false },
		"GET /community/links": { links: [] },
		"GET /ws/status/summary": { connected: 1 },
		"GET /settings": {},
		"GET /mcp/status": { configured: false },
		"GET /license/entitlements": { modules },
		"GET /permissions/roles": ROLES,
		"GET /auth/admin/users": { data: users },
		"GET /host-groups": GROUPS,
		"GET /msp/clients": clients,
		"GET /msp/client-users": { users: clientUsers },
		...more,
	};
	const server = createMspServer({
		user: STAFF,
		permissions,
		answer: (route, body) => {
			if (route in writes) {
				sent.push([route, body]);
				return writes[route];
			}
			if (/^(POST|PUT|DELETE) \/msp\//.test(route)) {
				sent.push([route, body]);
				return { status: 200, data: {} };
			}
			return route in reads && { status: 200, data: reads[route] };
		},
	});
	return { server, sent };
};

const mspCalls = (server) =>
	server.calls.filter((call) => call.includes(" /msp/"));

const button = (name) => screen.getByRole("button", { name });
const row = async (name) =>
	(await screen.findAllByText(name))
		.map((element) => element.closest("tr"))
		.find(Boolean);
const openClient = async (name) => {
	const line = await row(name);
	fireEvent.click(within(line).getByRole("button", { name }));
	return line.nextElementSibling;
};
const dialog = () => within(document.querySelector('[role="dialog"]'));

beforeAll(() =>
	Promise.all([
		pageLoaders.MspClients(),
		pageLoaders.SettingsHostGroups(),
		pageLoaders.OidcSettings(),
	]),
);
beforeEach(() => {
	copyText.mockClear();
});
afterEach(() => {
	vi.unstubAllGlobals();
});

describe("Clients page", () => {
	it("lists clients with groups and counts, and the users of one", async () => {
		const { server } = createStaffServer();
		openApp(server, "/settings/clients");
		const line = await row("Coastline Cars");
		expect(line).toHaveTextContent("Coastline servers");
		expect(line).toHaveTextContent("20");
		expect(screen.queryByRole("region", { name: "Client logins" })).toBeNull();
		fireEvent.click(
			within(line).getByRole("button", { name: "Coastline Cars" }),
		);
		expect(
			(await screen.findAllByText("sam@coastline.example")).length,
		).toBeGreaterThan(0);
		expect(screen.getAllByText("Host manager").length).toBeGreaterThan(0);
		expect(pageText()).not.toMatch(/patchmon.msp.client/i);
	});

	it("creates a client with host groups that are still free", async () => {
		const { server, sent } = createStaffServer();
		openApp(server, "/settings/clients");
		await row("Coastline Cars");
		fireEvent.click(button("Add client"));
		fireEvent.click(dialog().getByRole("button", { name: "Create client" }));
		expect(dialog().getByText("Enter a name")).toBeInTheDocument();
		expect(sent).toEqual([]);

		const taken = await dialog().findByRole("button", {
			name: /Coastline servers.*Belongs to Coastline Cars/,
		});
		expect(taken).toBeDisabled();
		fireEvent.change(dialog().getByLabelText(/^Name/), {
			target: { value: "  Harbour Hotel " },
		});
		fireEvent.click(dialog().getByRole("button", { name: "Test machines" }));
		fireEvent.click(dialog().getByRole("button", { name: "Create client" }));
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
		expect(sent).toEqual([
			["POST /msp/clients", { name: "Harbour Hotel", host_group_ids: ["g3"] }],
		]);
	});

	it("renames a client, keeps its groups and shows a refusal", async () => {
		const { server, sent } = createStaffServer({
			writes: {
				"PUT /msp/clients/c1": {
					status: 409,
					data: { error: "A client with this name already exists" },
				},
			},
		});
		openApp(server, "/settings/clients");
		await row("Coastline Cars");
		fireEvent.click(
			screen.getAllByRole("button", { name: "Edit Coastline Cars" })[0],
		);
		const own = await dialog().findByRole("button", {
			name: "Coastline servers",
		});
		expect(own).toHaveAttribute("aria-pressed", "true");
		fireEvent.change(dialog().getByLabelText(/^Name/), {
			target: { value: "Coastline" },
		});
		fireEvent.click(dialog().getByRole("button", { name: "Save client" }));
		expect(await dialog().findByRole("alert")).toHaveTextContent(
			"A client with this name already exists",
		);
		expect(sent[0][1]).toEqual({ name: "Coastline", host_group_ids: ["g1"] });
	});

	it("deletes only a client without users, and says why otherwise", async () => {
		const { server, sent } = createStaffServer();
		openApp(server, "/settings/clients");
		await row("Coastline Cars");
		const blocked = screen.getAllByRole("button", {
			name: /^Delete Coastline Cars \(unavailable: move its 1 user or make them staff first\)$/,
		});
		for (const control of blocked) expect(control).toBeDisabled();

		fireEvent.click(
			screen.getAllByRole("button", { name: "Delete Brightwell School" })[0],
		);
		fireEvent.click(
			within(
				await screen.findByRole("dialog", { name: "Delete client" }),
			).getByRole("button", {
				name: "Delete client",
			}),
		);
		await waitFor(() =>
			expect(sent.map(([route]) => route)).toEqual(["DELETE /msp/clients/c2"]),
		);
	});

	it("says how many hosts of a client nobody sees", async () => {
		const [first, second] = clientsAnswer().clients;
		const { server } = createStaffServer({
			clients: clientsAnswer({
				clients: [
					{ ...first, host_count: 3, conflict_count: 1 },
					{ ...second, conflict_count: 0 },
				],
			}),
		});
		openApp(server, "/settings/clients");
		const text = "1 more not shown, also in another client's groups";
		expect(await row("Coastline Cars")).toHaveTextContent(`3${text}`);
		expect(await row("Brightwell School")).not.toHaveTextContent("not shown");
	});

	it("warns about hosts that two clients share", async () => {
		const { server } = createStaffServer({
			clients: clientsAnswer({
				conflicts: [
					{
						host_id: "h7",
						friendly_name: "shared-db",
						clients: ["Coastline Cars", "Brightwell School"],
					},
				],
			}),
		});
		openApp(server, "/settings/clients");
		const warning = await screen.findByRole("region", {
			name: "1 host is in groups of more than one client",
		});
		expect(warning).toHaveTextContent("None of those clients can see it");
		expect(warning).toHaveTextContent(
			"shared-db: Coastline Cars, Brightwell School",
		);
		expect(within(warning).getByRole("link")).toHaveAttribute(
			"href",
			"/hosts/h7",
		);
	});

	it.each([
		["not_set_up", "set up when the first client user is added", true],
		["unsupported", "Needs a direct database connection", false],
		["unlicensed", "Needs a direct database connection", false],
	])("explains the %s state", async (state, text, canAdd) => {
		const { server } = createStaffServer({
			clients: clientsAnswer({
				logins: {
					state,
					message:
						state === "not_set_up" ? "" : "Needs a direct database connection",
				},
			}),
		});
		openApp(server, "/settings/clients");
		const block = await screen.findByRole("region", { name: "Client logins" });
		expect(block).toHaveTextContent(text);
		expect(within(block).queryByRole("button")).toBeNull();
		const users = within(await openClient("Coastline Cars"));
		expect(users.queryByRole("button", { name: "Add user" }) !== null).toBe(
			canAdd,
		);
	});

	it.each([
		["ready", true],
		["not_set_up", true],
		["needs_admin", true],
		["unsupported", false],
	])("offers to add a client in the %s state: %s", async (state, offered) => {
		const logins = { state, message: "" };
		for (const clients of [[], clientsAnswer().clients]) {
			const { server } = createStaffServer({
				clients: clientsAnswer({ clients, logins }),
			});
			const { unmount } = openApp(server, "/settings/clients");
			if (clients.length > 0) await row("Coastline Cars");
			else await screen.findByText(offered ? "No clients yet" : "No clients");
			expect(
				screen.queryAllByRole("button", { name: "Add client" }),
			).toHaveLength(offered ? (clients.length > 0 ? 1 : 2) : 0);
			if (!offered) expect(pageText()).not.toMatch(/add the clients/i);
			unmount();
		}
	});

	it("shows the SQL a database administrator has to run", async () => {
		const sql = "CREATE ROLE patchmon_client NOLOGIN;";
		const { server } = createStaffServer({
			clients: clientsAnswer({
				logins: { state: "needs_admin", message: "", sql },
			}),
		});
		openApp(server, "/settings/clients");
		const block = await screen.findByRole("region", { name: "Client logins" });
		expect(block).toHaveTextContent("Ask a database administrator");
		expect(block).toHaveTextContent(sql);
		await act(async () => {
			fireEvent.click(within(block).getByRole("button", { name: "Copy SQL" }));
		});
		expect(copyText).toHaveBeenCalledWith(sql);
		expect(
			within(block).getByRole("button", { name: "Copied" }),
		).toBeInTheDocument();
		const reads = () =>
			server.calls.filter((call) => call === "GET /msp/clients").length;
		const before = reads();
		fireEvent.click(within(block).getByRole("button", { name: "Check again" }));
		await waitFor(() => expect(reads()).toBe(before + 1));
	});

	it("shows an error with a way to retry", async () => {
		const { server } = createStaffServer();
		const answer = server.state.answer;
		server.state.answer = (route, body) =>
			route === "GET /msp/clients"
				? { status: 500, data: { error: "Failed to load clients" } }
				: answer(route, body);
		openApp(server, "/settings/clients");
		expect(
			await screen.findByText("Failed to load clients"),
		).toBeInTheDocument();
		server.state.answer = answer;
		fireEvent.click(button("Try again"));
		await row("Coastline Cars");
	});

	it("starts empty with one thing to do", async () => {
		const { server } = createStaffServer({
			clients: clientsAnswer({ clients: [] }),
		});
		openApp(server, "/settings/clients");
		expect(await screen.findByText("No clients yet")).toBeInTheDocument();
		expect(screen.getAllByRole("button", { name: "Add client" })).toHaveLength(
			2,
		);
	});
});

describe("client users", () => {
	const openAddUser = async (server) => {
		openApp(server, "/settings/clients");
		const users = within(await openClient("Coastline Cars"));
		fireEvent.click(users.getByRole("button", { name: "Add user" }));
		await dialog().findByText("Host manager");
	};
	const fill = (label, value) =>
		fireEvent.change(dialog().getByLabelText(label), { target: { value } });

	it("adds a new user with a role that explains itself", async () => {
		const { server, sent } = createStaffServer();
		await openAddUser(server);
		expect(
			dialog().getByText(/already has an account.*accounts that are waiting/),
		).toBeInTheDocument();
		const options = dialog()
			.getAllByRole("option")
			.map((option) => option.textContent);
		expect(options).toEqual(["Choose a role", "Host manager", "Auditor"]);

		fill(/^Role/, "auditor");
		expect(
			dialog().getByText(/Nothing in this role works for client users/),
		).toBeInTheDocument();
		fill(/^Role/, "host_manager");
		expect(
			dialog().getByText("Works for client users: View Dashboard, View Hosts."),
		).toBeInTheDocument();
		expect(
			dialog().getByText(
				"Has no effect for client users in this version: Manage Hosts.",
			),
		).toBeInTheDocument();
		expect(
			dialog().getByText(
				'Only with "May patch and reboot" on: Manage Patching.',
			),
		).toBeInTheDocument();

		fireEvent.submit(document.querySelector('[role="dialog"] form'));
		expect(dialog().getByText("Enter a username")).toBeInTheDocument();
		expect(sent).toEqual([]);

		fill(/^Username/, "alex");
		fill(/^Email/, "alex@coastline.example");
		fill(/^First name/, "Alex");
		fill(/^Password/, "Str0ng!pass");
		fireEvent.submit(document.querySelector('[role="dialog"] form'));
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
		expect(sent).toEqual([
			[
				"POST /msp/clients/c1/users",
				{
					username: "alex",
					email: "alex@coastline.example",
					first_name: "Alex",
					last_name: "",
					password: "Str0ng!pass",
					role: "host_manager",
				},
			],
		]);
	});

	it("turns a staff user into a client user, but not yourself or a client user", async () => {
		const { server, sent } = createStaffServer();
		await openAddUser(server);
		fireEvent.click(
			dialog().getByRole("button", { name: "Existing staff user" }),
		);
		await dialog().findByRole("option", { name: "kit (kit@provider.example)" });
		expect(dialog().queryByRole("option", { name: /morgan|sam/ })).toBeNull();
		expect(dialog().getByText(/signed out everywhere/)).toBeInTheDocument();
		fill(/^Staff user/, "u-kit");
		fill(/^Role/, "host_manager");
		fireEvent.submit(document.querySelector('[role="dialog"] form'));
		await waitFor(() =>
			expect(sent).toEqual([
				[
					"PUT /msp/client-users/u-kit",
					{ client_id: "c1", role: "host_manager" },
				],
			]),
		);
	});

	it.each([
		[
			"API tokens",
			{
				error: "This user owns active API tokens. Delete or disable them first",
			},
			/owns active API tokens/,
		],
		[
			"a database that needs an administrator",
			{
				error: "Ask your database administrator.",
				code: "logins_not_ready",
				logins: {
					state: "needs_admin",
					message: "Ask your database administrator.",
					sql: "CREATE ROLE x;",
				},
			},
			/CREATE ROLE x;/,
		],
	])("shows a refusal because of %s in the form", async (_name, data, text) => {
		const { server } = createStaffServer({
			writes: { "PUT /msp/client-users/u-kit": { status: 409, data } },
		});
		await openAddUser(server);
		fireEvent.click(
			dialog().getByRole("button", { name: "Existing staff user" }),
		);
		await dialog().findByRole("option", { name: "kit (kit@provider.example)" });
		fill(/^Staff user/, "u-kit");
		fill(/^Role/, "host_manager");
		fireEvent.submit(document.querySelector('[role="dialog"] form'));
		expect(await dialog().findByText(text)).toBeInTheDocument();
	});

	const openEdit = async (server) => {
		openApp(server, "/settings/clients");
		const users = within(await openClient("Coastline Cars"));
		fireEvent.click(await users.findByLabelText("Edit sam"));
		await dialog().findByText("Auditor");
	};

	it("moves a user to another client and changes the role", async () => {
		const { server, sent } = createStaffServer();
		await openEdit(server);
		expect(dialog().getByLabelText(/^Client/)).toHaveValue("c1");
		expect(dialog().getByLabelText(/^Role/)).toHaveValue("host_manager");
		fill(/^Client/, "c2");
		fill(/^Role/, "auditor");
		fireEvent.click(dialog().getByRole("button", { name: "Save changes" }));
		await waitFor(() =>
			expect(sent).toEqual([
				["PUT /msp/client-users/u-sam", { client_id: "c2", role: "auditor" }],
			]),
		);
	});

	const MAY_ACT_TEXT =
		"Only for hosts of this client, and only what the role allows.";
	const mayAct = () =>
		dialog().getByRole("switch", { name: "May patch and reboot" });

	it.each([
		["new user", "POST /msp/clients/c1/users"],
		["Existing staff user", "PUT /msp/client-users/u-kit"],
	])(
		"lets a %s patch and reboot only when switched on",
		async (kind, route) => {
			const { server, sent } = createStaffServer();
			await openAddUser(server);
			if (kind === "new user") {
				fill(/^Username/, "alex");
				fill(/^Email/, "alex@coastline.example");
				fill(/^Password/, "Str0ng!pass");
			} else {
				fireEvent.click(dialog().getByRole("button", { name: kind }));
				await dialog().findByRole("option", { name: /^kit/ });
				fill(/^Staff user/, "u-kit");
			}
			fill(/^Role/, "host_manager");
			expect(mayAct()).not.toBeChecked();
			expect(mayAct()).toHaveAccessibleDescription(MAY_ACT_TEXT);
			fireEvent.click(mayAct());
			expect(
				dialog().getByText(
					"Works for client users: View Dashboard, View Hosts, Manage Patching.",
				),
			).toBeInTheDocument();
			fireEvent.submit(document.querySelector('[role="dialog"] form'));
			await waitFor(() => expect(sent).toHaveLength(1));
			expect(sent[0]).toEqual([
				route,
				expect.objectContaining({ role: "host_manager", may_act: true }),
			]);
		},
	);

	it.each([
		[undefined, true],
		[false, true],
		[true, false],
	])("changes may_act %s of a user in the form", async (saved, next) => {
		const { server, sent } = createStaffServer({
			clientUsers: [{ ...SAM_ENTRY, may_act: saved }],
		});
		await openEdit(server);
		await waitFor(() =>
			expect(mayAct()).toHaveAttribute("aria-checked", String(!next)),
		);
		fireEvent.click(mayAct());
		fireEvent.click(dialog().getByRole("button", { name: "Save changes" }));
		await waitFor(() =>
			expect(sent).toEqual([
				[
					"PUT /msp/client-users/u-sam",
					{ client_id: "c1", role: "host_manager", may_act: next },
				],
			]),
		);
	});

	it("has the same switch in the list, and shows what is saved", async () => {
		const clientUsers = [{ ...SAM_ENTRY, may_act: false }];
		const { server, sent } = createStaffServer({ clientUsers });
		openApp(server, "/settings/clients");
		const users = within(await openClient("Coastline Cars"));
		const control = await users.findByRole("switch", {
			name: "May patch and reboot: sam",
		});
		expect(users.getByText(MAY_ACT_TEXT, { exact: false })).toBeInTheDocument();
		expect(control).not.toBeChecked();
		clientUsers[0] = { ...SAM_ENTRY, may_act: true };
		fireEvent.click(control);
		await waitFor(() => expect(control).toBeEnabled());
		expect(control).toBeChecked();
		expect(sent).toEqual([
			[
				"PUT /msp/client-users/u-sam",
				{ client_id: "c1", role: "host_manager", may_act: true },
			],
		]);
	});

	it("puts the switch in the list back after a refusal", async () => {
		const { server } = createStaffServer({
			writes: {
				"PUT /msp/client-users/u-sam": {
					status: 403,
					data: { error: "You may not change this user" },
				},
			},
		});
		openApp(server, "/settings/clients");
		const users = within(await openClient("Coastline Cars"));
		const control = await users.findByRole("switch");
		fireEvent.click(control);
		expect(
			await screen.findByText("You may not change this user"),
		).toBeInTheDocument();
		expect(control).not.toBeChecked();
	});

	it("shows staff who may not change users a label instead of the switch", async () => {
		const { server } = createStaffServer({
			permissions: { can_view_hosts: true, can_view_users: true },
			clientUsers: [{ ...SAM_ENTRY, may_act: true }],
		});
		openApp(server, "/settings/clients");
		const users = within(await openClient("Coastline Cars"));
		expect(
			await users.findByText("May patch and reboot", {
				selector: ".badge-secondary",
			}),
		).toBeInTheDocument();
		expect(users.queryByRole("switch")).toBeNull();
	});

	it("turns a user back into staff only with a chosen role", async () => {
		const { server, sent } = createStaffServer();
		await openEdit(server);
		fireEvent.click(dialog().getByRole("button", { name: "Make staff" }));
		await dialog().findByRole("option", { name: "Admin" });
		expect(dialog().getByText(/not limited to one client/)).toBeInTheDocument();
		fireEvent.click(dialog().getByRole("button", { name: "Make staff" }));
		expect(
			dialog().getByText("Choose a role", { selector: "p" }),
		).toBeInTheDocument();
		expect(sent).toEqual([]);
		fill(/^Staff role/, "host_manager");
		fireEvent.click(dialog().getByRole("button", { name: "Make staff" }));
		await waitFor(() =>
			expect(sent).toEqual([
				["DELETE /msp/client-users/u-sam", { role: "host_manager" }],
			]),
		);
	});
});

describe("accounts that are not assigned", () => {
	const withStrangers = (over = {}) =>
		createStaffServer({
			users: [
				...USERS,
				stranger("robin"),
				stranger("lee"),
				stranger("old", { is_active: false }),
			],
			clientUsers: [
				unassigned("u-robin"),
				unassigned("u-lee"),
				unassigned("u-old"),
				SAM_ENTRY,
			],
			...over,
		});
	const notice = () =>
		screen.findByRole("region", { name: "2 accounts are waiting for access" });

	it.each(["/settings/clients", "/settings/users"])(
		"%s says who waits, and assigns them",
		async (path) => {
			const { server, sent } = withStrangers();
			openApp(server, path);
			const waiting = within(await notice());
			expect(waiting.getByText("robin@elsewhere.example")).toBeInTheDocument();
			expect(waiting.getByText("lee@elsewhere.example")).toBeInTheDocument();
			expect(waiting.queryByText("old@elsewhere.example")).toBeNull();
			expect(waiting.queryByText("sam@coastline.example")).toBeNull();

			fireEvent.click(
				await waiting.findByRole("button", {
					name: "Assign robin to a client",
				}),
			);
			await dialog().findByText("Auditor");
			expect(dialog().getByLabelText(/^Client/)).toHaveValue("");
			fireEvent.click(dialog().getByRole("button", { name: "Assign" }));
			expect(
				dialog().getByText("Choose a client", { selector: "p" }),
			).toBeInTheDocument();
			expect(sent).toEqual([]);
			fireEvent.change(dialog().getByLabelText(/^Client/), {
				target: { value: "c2" },
			});
			fireEvent.change(dialog().getByLabelText(/^Role/), {
				target: { value: "host_manager" },
			});
			fireEvent.click(dialog().getByRole("button", { name: "Assign" }));
			await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
			expect(sent).toEqual([
				[
					"PUT /msp/client-users/u-robin",
					{ client_id: "c2", role: "host_manager" },
				],
			]);
		},
	);

	it.each(["/settings/clients", "/settings/users"])(
		"%s makes them staff",
		async (path) => {
			const { server, sent } = withStrangers();
			openApp(server, path);
			fireEvent.click(
				within(await notice()).getByRole("button", { name: "Make lee staff" }),
			);
			await dialog().findByRole("option", { name: "Admin" });
			fireEvent.change(dialog().getByLabelText(/^Staff role/), {
				target: { value: "host_manager" },
			});
			fireEvent.click(dialog().getByRole("button", { name: "Make staff" }));
			await waitFor(() =>
				expect(sent).toEqual([
					["DELETE /msp/client-users/u-lee", { role: "host_manager" }],
				]),
			);
		},
	);

	it("the notice goes when nobody waits any more", async () => {
		const entries = [unassigned("u-robin"), SAM_ENTRY];
		const { server } = createStaffServer({
			users: [...USERS, stranger("robin")],
			clientUsers: entries,
			writes: {
				get "PUT /msp/client-users/u-robin"() {
					entries[0] = { ...SAM_ENTRY, user_id: "u-robin" };
					return { status: 200, data: {} };
				},
			},
		});
		openApp(server, "/settings/clients");
		const waiting = await screen.findByRole("region", {
			name: "1 account is waiting for access",
		});
		fireEvent.click(
			await within(waiting).findByRole("button", {
				name: "Assign robin to a client",
			}),
		);
		await dialog().findByText("Auditor");
		fireEvent.change(dialog().getByLabelText(/^Client/), {
			target: { value: "c1" },
		});
		fireEvent.change(dialog().getByLabelText(/^Role/), {
			target: { value: "auditor" },
		});
		fireEvent.click(dialog().getByRole("button", { name: "Assign" }));
		await waitFor(() =>
			expect(screen.queryByText(/waiting for access/)).toBeNull(),
		);
	});

	it("the users list calls them not assigned, never staff", async () => {
		const { server } = withStrangers();
		openApp(server, "/settings/users");
		await notice();
		const lines = screen
			.getAllByText("robin@elsewhere.example")
			.map((element) => element.closest("tr, .card"))
			.filter(Boolean);
		const [card, line] = [
			lines.find((element) => element.tagName !== "TR"),
			lines.find((element) => element.tagName === "TR"),
		];
		for (const shown of [card, line]) {
			expect(shown).toHaveTextContent("Not assigned");
			expect(shown).toHaveTextContent("None");
			expect(shown).not.toHaveTextContent(/staff|client user/i);
		}
		expect(pageText()).not.toMatch(/patchmon.msp.client/i);
		fireEvent.click(within(line).getByRole("button", { name: "Edit robin" }));
		expect(
			await screen.findByRole("dialog", { name: "Assign robin to a client" }),
		).toBeInTheDocument();
	});

	it("staff who may not change users see the notice without actions", async () => {
		const { server } = withStrangers({
			permissions: { can_view_hosts: true, can_view_users: true },
		});
		openApp(server, "/settings/clients");
		expect(within(await notice()).queryAllByRole("button")).toEqual([]);
	});

	it("offers only staff while there is no client", async () => {
		const { server } = withStrangers({
			clients: clientsAnswer({ clients: [] }),
		});
		openApp(server, "/settings/clients");
		const names = within(await notice())
			.getAllByRole("button")
			.map((control) => control.getAttribute("aria-label"));
		expect(names).toEqual(["Make robin staff", "Make lee staff"]);
	});

	it("shows the SQL when client logins are not ready yet", async () => {
		const sql = "CREATE ROLE patchmon_client NOLOGIN;";
		const { server } = withStrangers({
			writes: {
				"PUT /msp/client-users/u-robin": {
					status: 409,
					data: {
						code: "logins_not_ready",
						error: "Client logins are not ready",
						logins: { state: "needs_admin", message: "", sql },
					},
				},
			},
		});
		openApp(server, "/settings/clients");
		fireEvent.click(
			await within(await notice()).findByRole("button", {
				name: "Assign robin to a client",
			}),
		);
		await dialog().findByText("Auditor");
		fireEvent.change(dialog().getByLabelText(/^Client/), {
			target: { value: "c1" },
		});
		fireEvent.change(dialog().getByLabelText(/^Role/), {
			target: { value: "auditor" },
		});
		fireEvent.click(dialog().getByRole("button", { name: "Assign" }));
		expect(await dialog().findByText(sql)).toBeInTheDocument();
	});
});

describe("what new accounts can do", () => {
	const NOTE =
		"New accounts have no access until you assign them to a client or make them staff.";
	const SSO_NOTE = "An account that gets its role from an SSO group is staff.";
	const PAGES = {
		"/settings/users": "Enable user self-registration",
		"/settings/oidc-auth": "Auto-create users",
	};
	const SETTINGS = {
		more: {
			"GET /settings": { signup_enabled: true },
			"GET /auth/oidc/settings": { oidc_auto_create_users: true },
		},
		permissions: { ...ALL, can_manage_settings: true },
	};

	it.each(Object.entries(PAGES))(
		"%s says it while there is a client",
		async (path, label) => {
			const { server } = createStaffServer(SETTINGS);
			openApp(server, path);
			const toggle = await screen.findByRole("switch", { name: label });
			await waitFor(() => expect(pageText()).toContain(NOTE));
			if (path === "/settings/users") {
				expect(toggle).toHaveAccessibleDescription(
					expect.stringContaining(NOTE),
				);
				expect(
					await screen.findByText(/Not used, because new accounts wait/),
				).toBeInTheDocument();
			}
			expect(pageText().includes(SSO_NOTE)).toBe(
				path === "/settings/oidc-auth",
			);
		},
	);

	it.each(Object.entries(PAGES))(
		"%s says nothing without a client",
		async (path, label) => {
			const { server } = createStaffServer({
				...SETTINGS,
				clients: clientsAnswer({ clients: [] }),
			});
			openApp(server, path);
			await screen.findByRole("switch", { name: label });
			await waitFor(() => expect(server.calls).toContain("GET /msp/clients"));
			await act(async () => {
				await new Promise((done) => setTimeout(done, 50));
			});
			expect(pageText()).not.toContain("New accounts have no access");
			expect(pageText()).not.toContain("Not used, because");
		},
	);
});

describe("a server whose licence for clients has ended", () => {
	const ENDED = {
		"GET /license/entitlements": { modules: {}, had_clients: true },
	};
	const NONE = clientsAnswer({
		clients: [],
		logins: {
			state: "unlicensed",
			message: "Client logins need an active licence that includes them.",
		},
	});
	const names = () =>
		screen
			.getAllByRole("button")
			.map(
				(control) => control.getAttribute("aria-label") || control.textContent,
			)
			.filter((name) => /^(add|edit|delete|assign|make) /i.test(name));

	it.each([
		["ended", { more: ENDED }],
		["is read-only", { modules: { msp: "read_only" } }],
	])("lets staff out when it %s", async (_, options) => {
		const { server, sent } = createStaffServer(options);
		openApp(server, "/settings/clients");
		const users = within(await openClient("Coastline Cars"));
		await users.findByText("sam");
		expect([...new Set(names())].sort()).toEqual([
			"Delete Brightwell School",
			"Delete Coastline Cars (unavailable: make its 1 user staff first)",
			"Make sam staff",
		]);

		fireEvent.click(users.getByRole("button", { name: "Make sam staff" }));
		await dialog().findByRole("option", { name: "Auditor" });
		fireEvent.change(dialog().getByLabelText(/^Staff role/), {
			target: { value: "auditor" },
		});
		fireEvent.click(dialog().getByRole("button", { name: "Make staff" }));
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

		fireEvent.click(
			screen.getAllByRole("button", { name: "Delete Brightwell School" })[0],
		);
		fireEvent.click(
			within(
				await screen.findByRole("dialog", { name: "Delete client" }),
			).getByRole("button", { name: "Delete client" }),
		);
		await waitFor(() =>
			expect(sent).toEqual([
				["DELETE /msp/client-users/u-sam", { role: "auditor" }],
				["DELETE /msp/clients/c2", undefined],
			]),
		);
	});

	it.each(["/settings/clients", "/settings/users"])(
		"%s still lists who waits after the last client is gone",
		async (path) => {
			const { server, sent } = createStaffServer({
				more: ENDED,
				clients: NONE,
				users: [USERS[0], stranger("robin")],
				clientUsers: [unassigned("u-robin")],
			});
			openApp(server, path);
			const waiting = await screen.findByRole("region", {
				name: "1 account is waiting for access",
			});
			expect(waiting).toHaveTextContent(
				"They see nothing until you make them staff.",
			);
			expect(
				within(waiting)
					.getAllByRole("button")
					.map((control) => control.getAttribute("aria-label")),
			).toEqual(["Make robin staff"]);
			if (path === "/settings/clients") {
				expect(screen.getByText("No clients")).toBeVisible();
				expect(names()).toEqual(["Make robin staff"]);
				expect(pageText()).not.toMatch(/add the clients/i);
			}
			fireEvent.click(within(waiting).getByRole("button"));
			await dialog().findByRole("option", { name: "Auditor" });
			fireEvent.change(dialog().getByLabelText(/^Staff role/), {
				target: { value: "auditor" },
			});
			fireEvent.click(dialog().getByRole("button", { name: "Make staff" }));
			await waitFor(() =>
				expect(sent).toEqual([
					["DELETE /msp/client-users/u-robin", { role: "auditor" }],
				]),
			);
		},
	);

	it.each([
		["/settings/users", {}, "until you make them staff."],
		["/settings/oidc-auth", {}, "until you make them staff."],
		[
			"/settings/users",
			{ msp: "active" },
			"until you assign them to a client or make them staff.",
		],
	])(
		"%s warns about new accounts for good, modules %o",
		async (path, modules, text) => {
			const { server } = createStaffServer({
				clients: NONE,
				clientUsers: [],
				permissions: { ...ALL, can_manage_settings: true },
				more: {
					"GET /license/entitlements": { modules, had_clients: true },
					"GET /settings": { signup_enabled: true },
					"GET /auth/oidc/settings": { oidc_auto_create_users: true },
				},
			});
			openApp(server, path);
			await waitFor(() =>
				expect(pageText()).toContain(`New accounts have no access ${text}`),
			);
			if (path === "/settings/users") {
				expect(
					await screen.findByText(/Not used, because new accounts wait/),
				).toBeInTheDocument();
			}
		},
	);

	it("shows the way out only to staff who may use it", async () => {
		const { server } = createStaffServer({
			more: ENDED,
			permissions: { ...ALL, can_manage_hosts: false },
		});
		openApp(server, "/settings/clients");
		await openClient("Coastline Cars");
		expect(names()).toEqual([]);
	});
});

describe("adding the first client", () => {
	const WARNING =
		"Everybody who already has an account here is staff and sees the hosts of all clients. Check your list of users first. Once you have a client, a new account has no access until you assign it.";
	const openAdd = async (clients) => {
		const { server } = createStaffServer({
			clients: clientsAnswer({ clients }),
		});
		openApp(server, "/settings/clients");
		fireEvent.click(
			(await screen.findAllByRole("button", { name: "Add client" }))[0],
		);
		await dialog().findByRole("button", { name: /Test machines/ });
	};

	it("warns about the accounts that exist, with a way to them", async () => {
		await openAdd([]);
		expect(document.querySelector('[role="dialog"]')).toHaveTextContent(
			WARNING,
		);
		fireEvent.click(
			dialog().getByRole("link", { name: "Check your list of users" }),
		);
		await waitFor(() => expect(address()).toBe("/settings/users"));
		expect(screen.queryByRole("dialog")).toBeNull();
	});

	it("does not warn once there is a client", async () => {
		await openAdd(clientsAnswer().clients.slice(0, 1));
		expect(document.querySelector('[role="dialog"]')).not.toHaveTextContent(
			"Everybody who already has an account",
		);
	});

	it("has no link for somebody who cannot open the users page", () => {
		const { container } = render(<FirstClientWarning canOpenUsers={false} />);
		expect(container).toHaveTextContent(WARNING);
		expect(screen.queryByRole("link")).toBeNull();
	});
});

describe("Users and Host Groups pages", () => {
	it("shows the client and the real role, and opens the client form", async () => {
		const { server } = createStaffServer();
		openApp(server, "/settings/users");
		await screen.findAllByText("sam@coastline.example");
		await waitFor(() =>
			expect(
				screen.getAllByText("sam@coastline.example")[1].closest("tr"),
			).toHaveTextContent("Coastline Cars"),
		);
		const line = screen.getAllByText("sam@coastline.example")[1].closest("tr");
		expect(line).toHaveTextContent("Host manager");
		expect(pageText()).not.toMatch(/patchmon.msp.client/i);

		fireEvent.click(within(line).getByRole("button", { name: "Edit sam" }));
		expect(await screen.findByLabelText(/^Client/)).toHaveValue("c1");
		await dialog().findByRole("option", { name: "Brightwell School" });
		fireEvent.click(
			dialog().getByRole("button", { name: "Name, email and status" }),
		);
		expect(await screen.findByLabelText(/^Username/)).toHaveValue("sam");
		expect(screen.queryByLabelText(/^Role/)).toBeNull();
	});

	it("shows the client of each host group", async () => {
		const { server } = createStaffServer();
		openApp(server, "/settings/host-groups");
		await waitFor(() =>
			expect(
				screen.getAllByText("Coastline servers").at(-1).closest("tr"),
			).toHaveTextContent("Coastline Cars"),
		);
		expect(
			screen.getAllByText("Test machines").at(-1).closest("tr"),
		).toHaveTextContent("None");
	});
});

describe("deleting a host group", () => {
	const askDelete = async (group, options) => {
		const { server } = createStaffServer(options);
		openApp(server, "/settings/host-groups");
		await screen.findAllByText(group.name);
		await waitFor(() => expect(server.calls).toContain("GET /msp/clients"));
		act(() => {
			window.dispatchEvent(
				new CustomEvent("openDeleteHostGroupModal", { detail: group }),
			);
		});
		await screen.findByRole("dialog", { name: "Delete Host Group" });
	};

	it("says what happens when it belongs to a client", async () => {
		await askDelete(GROUPS[0]);
		expect(
			await dialog().findByText(
				"This group belongs to Coastline Cars. Its hosts disappear for this client, and hosts that another client shares become visible to that client.",
			),
		).toBeVisible();
	});

	it("says nothing about a group without a client", async () => {
		await askDelete(GROUPS[2]);
		await act(async () => {
			await new Promise((done) => setTimeout(done, 50));
		});
		expect(dialog().queryByText(/belongs to/)).toBeNull();
	});
});

describe("who sees MSP Mode", () => {
	const navLinks = () =>
		screen
			.queryAllByRole("link", { name: "Clients" })
			.map((link) => link.getAttribute("href"));

	it("is in the settings menu with the module and the permission", async () => {
		const { server } = createStaffServer();
		openApp(server, "/settings/users");
		await screen.findAllByText("sam@coastline.example");
		await waitFor(() => expect(navLinks()).toContain("/settings/clients"));
	});

	it.each([
		["the module is absent", { modules: { msp: "absent" } }],
		[
			"the caller may not view hosts",
			{
				permissions: { can_view_users: true, can_manage_users: true },
			},
		],
	])("stays out of the menu when %s", async (_name, options) => {
		const { server } = createStaffServer(options);
		openApp(server, "/settings/users");
		await screen.findAllByText("sam@coastline.example");
		expect(navLinks()).toEqual([]);
		expect(server.calls).not.toContain("GET /msp/clients");
	});

	it("shows nothing and calls nothing without the module", async () => {
		const { server } = createStaffServer({ modules: {} });
		const { unmount } = openApp(server, "/settings/users");
		await screen.findAllByText("sam@coastline.example");
		expect(screen.queryByRole("columnheader", { name: "Client" })).toBeNull();
		expect(pageText()).not.toMatch(/msp/i);
		unmount();

		openApp(server, "/settings/host-groups");
		await screen.findAllByText("Test machines");
		expect(screen.queryByRole("columnheader", { name: "Client" })).toBeNull();
		expect(mspCalls(server)).toEqual([]);
	});

	it.each([
		[
			"without Manage Users",
			{ ...ALL, can_manage_users: false },
			{ msp: "active" },
		],
		[
			"without Manage Hosts",
			{ ...ALL, can_manage_hosts: false },
			{ msp: "active" },
		],
		[
			"with a read-only module and no Manage Users",
			{ ...ALL, can_manage_users: false },
			{ msp_clients: "read_only" },
		],
	])("is read-only %s", async (_name, permissions, modules) => {
		const { server } = createStaffServer({ permissions, modules });
		openApp(server, "/settings/clients");
		await openClient("Coastline Cars");
		expect(
			screen
				.queryAllByRole("button")
				.map(
					(control) =>
						control.getAttribute("aria-label") || control.textContent,
				)
				.filter((name) => /^(add|edit|delete) /i.test(name)),
		).toEqual([]);
	});

	it.each([
		["msp", { msp: "active", msp_clients: "absent" }],
		["msp_clients", { msp: "absent", msp_clients: "active" }],
	])("opens everything with only the %s module", async (_name, modules) => {
		const { server } = createStaffServer({ modules });
		const { unmount } = openApp(server, "/settings/clients");
		await row("Coastline Cars");
		expect(screen.getByText(/clients of this shared workspace/)).toBeVisible();
		expect(button("Add client")).toBeInTheDocument();
		expect(navLinks()).toContain("/settings/clients");
		unmount();

		openApp(server, "/settings/users");
		await waitFor(() =>
			expect(
				screen.getAllByText("sam@coastline.example")[1].closest("tr"),
			).toHaveTextContent("Coastline Cars"),
		);
	});

	it("says a licence is needed at the address without either module", async () => {
		const { server } = createStaffServer({ modules: { msp: "absent" } });
		openApp(server, "/settings/clients");
		expect(await screen.findByText(/needs a licence/)).toBeInTheDocument();
		expect(mspCalls(server)).toEqual([]);
	});

	it.each([
		["View Users", { can_view_hosts: true }],
		["View Hosts", { can_view_users: true }],
	])("keeps the page closed without %s", async (_name, permissions) => {
		const { server } = createStaffServer({ permissions });
		openApp(server, "/settings/clients");
		expect(await screen.findByText("Access Denied")).toBeInTheDocument();
		expect(address()).toBe("/settings/clients");
		expect(server.calls).not.toContain("GET /msp/clients");
	});
});

describe("opening the Clients page before signing in", () => {
	const signIn = async () => {
		fireEvent.change(await screen.findByLabelText(/username or email/i), {
			target: { value: "someone" },
		});
		fireEvent.change(screen.getByLabelText(/^password/i), {
			target: { value: "Secret-1234" },
		});
		fireEvent.click(screen.getByRole("button", { name: /^sign in$/i }));
	};
	const signedOut = (server) => {
		const { answer } = server.state;
		server.state.answer = (route, body) =>
			route === "GET /auth/profile"
				? { status: 401, data: { error: "Sign in" } }
				: answer(route, body);
	};

	beforeEach(() => sessionStorage.clear());

	it("lands on it after signing in", async () => {
		const { server } = createStaffServer();
		signedOut(server);
		openApp(server, "/settings/clients");
		await waitFor(() => expect(address()).toBe("/login"));
		await signIn();
		await waitFor(() => expect(address()).toBe("/settings/clients"));
		await row("Coastline Cars");
	});

	it("does not bring the next person there after a sign-out", async () => {
		const { server } = createStaffServer();
		openApp(server, "/settings/clients");
		await row("Coastline Cars");
		fireEvent.click(screen.getAllByTitle("Sign out")[0]);
		await waitFor(() => expect(address()).toBe("/login"));
		await signIn();
		await waitFor(() => expect(address()).toBe("/"));
	});

	it("sends a client user to their own first page", async () => {
		const server = createMspServer({ user: CLIENT_USER, answer: () => null });
		signedOut(server);
		openApp(server, "/settings/clients");
		await waitFor(() => expect(address()).toBe("/login"));
		await signIn();
		await screen.findAllByTestId("client-name");
		await waitFor(() => expect(address()).toBe("/"));
		expect(server.refused).toEqual([]);
	});
});

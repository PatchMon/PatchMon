import {
	act,
	fireEvent,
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
import { openApp, pageText } from "./mspApp";
import { createMspServer } from "./mspServer";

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

const dialog = () => within(document.querySelector('[role="dialog"]'));

beforeAll(() =>
	Promise.all([pageLoaders.SettingsHostGroups(), pageLoaders.OidcSettings()]),
);
beforeEach(() => {
	copyText.mockClear();
});
afterEach(() => {
	vi.unstubAllGlobals();
});

describe("client users", () => {
	const fill = (label, value) =>
		fireEvent.change(dialog().getByLabelText(label), { target: { value } });

	const openEdit = async (server) => {
		openApp(server, "/settings/users");
		await waitFor(() =>
			expect(server.calls).toContain("GET /msp/client-users"),
		);
		await screen.findAllByText("Coastline Cars");
		fireEvent.click(screen.getAllByRole("button", { name: "Edit sam" })[1]);
		await screen.findByRole("dialog");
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

	const _MAY_ACT_TEXT =
		"Only for hosts of this client, and only what the role allows.";
	const mayAct = () =>
		dialog().getByRole("switch", { name: "May patch and reboot" });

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

	it.each(["/settings/users"])(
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

	it.each(["/settings/users"])("%s makes them staff", async (path) => {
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
	});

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
		openApp(server, "/settings/users");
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
		openApp(server, "/settings/users");
		expect(within(await notice()).queryAllByRole("button")).toEqual([]);
	});

	it("offers only staff while there is no client", async () => {
		const { server } = withStrangers({
			clients: clientsAnswer({ clients: [] }),
		});
		openApp(server, "/settings/users");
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
		openApp(server, "/settings/users");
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
	it.each(["/settings/users"])(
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

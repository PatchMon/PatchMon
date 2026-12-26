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

describe("Host Groups page", () => {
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

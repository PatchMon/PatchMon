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
import FirstClientWarning from "../msp/fleet/FirstClientWarning";
import { client, fleet, member } from "./fleetServer";
import { address, openApp, pageText } from "./mspApp";
import { CLIENT_USER, createMspServer } from "./mspServer";
import {
	clientsAnswer,
	createStaffServer,
	SAM_ENTRY,
	USERS,
} from "./mspStaffServer";

vi.mock("../../utils/clipboard", () => ({ copyText: vi.fn(async () => true) }));
vi.mock("canvas-confetti", () => ({ default: vi.fn() }));
vi.mock("react-chartjs-2", () => ({
	Bar: () => null,
	Doughnut: () => null,
	Line: () => null,
	Pie: () => null,
}));

const FLEET = { can_view_fleet: true, can_manage_fleet: true };
const CLIENTS = {
	can_view_users: true,
	can_view_hosts: true,
	can_manage_users: true,
	can_manage_hosts: true,
	can_manage_policies: true,
};
const DENTAL = client("ok", {
	id: "f1",
	name: "Harbour Dental",
	member: member(),
});
const [COASTLINE, BRIGHTWELL] = clientsAnswer().clients;
const SHARED = clientsAnswer({
	clients: [
		{ ...COASTLINE, active_30d: 21, outdated: 4, security: 2 },
		{ ...BRIGHTWELL, active_30d: 90, outdated: 10, security: 0 },
	],
});

const open = async (options = {}, path = "/fleet") => {
	const staff = createStaffServer({
		permissions: { ...FLEET, ...CLIENTS },
		clients: SHARED,
		...options,
		more: { "GET /fleet/clients": fleet([DENTAL]), ...options.more },
	});
	const view = openApp(staff.server, path);
	await screen.findAllByRole("navigation");
	return { ...staff, ...view };
};
const table = () => screen.findByRole("table", { name: "Clients" });
const lines = async () =>
	within(await table())
		.getAllByRole("row")
		.slice(1);
const line = async (name) =>
	(await lines()).find((row) => within(row).queryByText(name));
const openClient = async (name) => {
	const row = await line(name);
	fireEvent.click(within(row).getByRole("button", { name }));
	return within(row.nextElementSibling);
};
const buttons = () =>
	screen
		.queryAllByRole("button")
		.map(
			(button) =>
				button.getAttribute("aria-label") || button.textContent.trim(),
		);
const dialog = () => within(document.querySelector('[role="dialog"]'));
const settle = () =>
	act(async () => {
		await new Promise((done) => setTimeout(done, 60));
	});
const fleetLinks = () =>
	screen.queryAllByRole("link", { name: "Fleet" }).length;

beforeAll(() => pageLoaders.Fleet());
beforeEach(() => {
	copyText.mockClear();
	sessionStorage.clear();
});
afterEach(() => {
	vi.unstubAllGlobals();
});

describe("who sees what on Fleet", () => {
	const MSP = { modules: { msp: "active", msp_clients: "absent" } };
	const LOGINS = { modules: { msp: "absent", msp_clients: "active" } };
	const BOTH = { modules: { msp: "active", msp_clients: "active" } };
	const HAD = { modules: {}, had_clients: true };
	const NEVER = { modules: {} };
	const both = { ...FLEET, ...CLIENTS };
	const viewClients = { can_view_users: true, can_view_hosts: true };

	it.each([
		["msp only", MSP, "both rights", both, "servers+shared"],
		["msp only", MSP, "fleet rights", FLEET, "servers"],
		["msp only", MSP, "client rights", CLIENTS, "shared"],
		["msp only", MSP, "View Users only", { can_view_users: true }, "denied"],
		["msp only", MSP, "neither", { can_view_hosts: true }, "denied"],
		["msp_clients only", LOGINS, "both rights", both, "shared"],
		["msp_clients only", LOGINS, "fleet rights", FLEET, "licence"],
		["msp_clients only", LOGINS, "client rights", viewClients, "shared"],
		["msp_clients only", LOGINS, "neither", {}, "denied"],
		["both modules", BOTH, "both rights", both, "servers+shared"],
		["both modules", BOTH, "fleet rights", FLEET, "servers"],
		["both modules", BOTH, "client rights", viewClients, "shared"],
		["both modules", BOTH, "neither", {}, "denied"],
		["had clients", HAD, "both rights", both, "shared"],
		["had clients", HAD, "fleet rights", FLEET, "licence"],
		["had clients", HAD, "client rights", viewClients, "shared"],
		["had clients", HAD, "neither", {}, "denied"],
		["never had clients", NEVER, "both rights", both, "licence"],
		["never had clients", NEVER, "client rights", viewClients, "licence"],
	])("%s, %s: with %s", async (_m, entitlements, _p, permissions, sees) => {
		const { server } = await open({
			permissions,
			more: { "GET /license/entitlements": entitlements },
		});
		if (sees === "denied") await screen.findByText("Access Denied");
		else if (sees === "licence") await screen.findByText(/needs a licence/);
		else await table();
		await settle();
		const shows = sees.split("+");
		expect(screen.queryAllByText("Harbour Dental").length > 0).toBe(
			shows.includes("servers"),
		);
		expect(screen.queryAllByText("Coastline Cars").length > 0).toBe(
			shows.includes("shared"),
		);
		expect(server.calls.includes("GET /fleet/clients")).toBe(
			shows.includes("servers"),
		);
		expect(server.calls.includes("GET /msp/clients")).toBe(
			shows.includes("shared"),
		);
		expect(fleetLinks() > 0).toBe(sees !== "denied" && sees !== "licence");
	});

	it("client users have no Fleet, by menu or address", async () => {
		const server = createMspServer({ user: CLIENT_USER });
		for (const path of ["/fleet", "/settings/clients"]) {
			const { unmount } = openApp(server, path);
			await screen.findAllByTestId("client-name");
			await settle();
			expect(address()).toBe("/");
			expect(fleetLinks()).toBe(0);
			unmount();
		}
		expect(server.refused).toEqual([]);
	});

	it("the settings menu has no Clients, and its old address leads here", async () => {
		await open({}, "/settings/clients");
		await table();
		expect(address()).toBe("/fleet");
		expect(screen.queryByRole("link", { name: "Clients" })).toBeNull();
	});
});

describe("one list of clients", () => {
	it("says where each lives, and adds up both kinds once", async () => {
		await open();
		const rows = await lines();
		expect(
			rows.map((row) => [
				within(row).getByText(/^(Shared workspace|Own server)$/).textContent,
				within(row).getAllByRole("cell")[2].textContent,
				within(row).getAllByRole("cell")[3].textContent,
				within(row).getAllByRole("cell")[4].textContent,
			]),
		).toEqual([
			["Shared workspace", "8890 in 30 days", "10", "0"],
			["Shared workspace", "2021 in 30 days", "4", "2"],
			["Own server", "2224 in 30 days", "3", "17 packages"],
		]);
		expect(rows[1]).toHaveTextContent("1 user");
		expect(rows[1]).toHaveTextContent("Coastline servers");
		const pill = (label) =>
			screen.getByText(label, { selector: "span" }).closest("a, button, div")
				.parentElement;
		await waitFor(() => expect(pill("Hosts")).toHaveTextContent("242"));
		expect(
			screen.getByText(/A host in the groups of two clients, or of none/),
		).toHaveTextContent(
			"confirmed clients with their own server, and the clients in this server's shared workspace",
		);
	});

	it("finds clients by name, address and host group", async () => {
		await open();
		await table();
		const search = screen.getByLabelText(
			"Search clients, servers or host groups",
		);
		for (const [term, names] of [
			["brightwell servers", ["Brightwell School"]],
			["harbour-dental.example", ["Harbour Dental"]],
			["COAST", ["Coastline Cars"]],
		]) {
			fireEvent.change(search, { target: { value: term } });
			await waitFor(async () => {
				const rows = await lines();
				expect(rows).toHaveLength(names.length);
				for (const name of names) {
					expect(within(rows[0]).getByText(name)).toBeInTheDocument();
				}
			});
		}
		fireEvent.change(search, { target: { value: "nothing" } });
		expect(
			await screen.findByText("No clients match your search"),
		).toBeInTheDocument();
	});

	it("shows many clients in pages", async () => {
		const many = Array.from({ length: 60 }, (_, n) => ({
			...BRIGHTWELL,
			id: `n${n}`,
			name: `Number ${String(n).padStart(2, "0")}`,
		}));
		await open({ clients: clientsAnswer({ clients: many }) });
		expect(await lines()).toHaveLength(50);
		fireEvent.click(screen.getByRole("button", { name: "Next page" }));
		expect(await lines()).toHaveLength(11);
	});

	it("keeps the servers when the shared clients cannot be loaded", async () => {
		let fail = true;
		const staff = createStaffServer({
			permissions: { ...FLEET, ...CLIENTS },
			more: { "GET /fleet/clients": fleet([DENTAL]) },
		});
		const { answer } = staff.server.state;
		staff.server.state.answer = (route, body) =>
			route === "GET /msp/clients"
				? fail
					? { status: 500, data: { error: "Failed to load clients" } }
					: { status: 200, data: SHARED }
				: answer(route, body);
		openApp(staff.server, "/fleet");
		expect(await screen.findByText("Failed to load clients")).toBeVisible();
		expect(await line("Harbour Dental")).toBeDefined();
		fail = false;
		fireEvent.click(screen.getByRole("button", { name: "Try again" }));
		await waitFor(async () =>
			expect(await line("Coastline Cars")).toBeDefined(),
		);
	});
});

describe("an opened client of the shared workspace", () => {
	it("shows its groups, hidden hosts and users, with links to the Users page", async () => {
		await open({
			clientUsers: [{ ...SAM_ENTRY, may_act: true }],
			clients: clientsAnswer({
				clients: [{ ...COASTLINE, conflict_count: 1 }, BRIGHTWELL],
				conflicts: [
					{
						host_id: "h7",
						friendly_name: "shared-db",
						clients: ["Brightwell School", "Coastline Cars"],
					},
				],
			}),
		});
		expect(await line("Coastline Cars")).toHaveTextContent(
			"1 host not shown, also in another client's groups",
		);
		const details = await openClient("Coastline Cars");
		expect(details.getByText("Coastline servers")).toBeVisible();
		expect(details.getByRole("link", { name: "shared-db" })).toHaveAttribute(
			"href",
			"/hosts/h7",
		);
		expect(details.getByText(/also in Brightwell School/)).toBeVisible();
		expect(await details.findByText("sam@coastline.example")).toBeVisible();
		expect(details.getByText("Host manager")).toBeVisible();
		expect(details.getByText("May patch and reboot")).toBeVisible();
		expect(details.queryByRole("switch")).toBeNull();
		expect(
			details.getByRole("link", { name: "Open in Users" }),
		).toHaveAttribute("href", "/settings/users?client=c1");
		expect(details.getByRole("link", { name: "Add user" })).toHaveAttribute(
			"href",
			"/settings/users?client=c1&add=1",
		);
		expect(pageText()).not.toMatch(/patchmon.msp.client/i);
		const warning = screen.getByRole("region", {
			name: "1 host is in groups of more than one client",
		});
		expect(warning).toHaveTextContent("None of those clients can see it");
	});

	it.each([
		["Open in Users", false],
		["Add user", true],
	])("%s leads to the Users page of this client", async (link, adds) => {
		await open();
		const details = await openClient("Coastline Cars");
		fireEvent.click(details.getByRole("link", { name: link }));
		await waitFor(() => expect(address()).toMatch(/^\/settings\/users/));
		expect(address()).toContain("client=c1");
		await screen.findAllByText("sam@coastline.example");
		expect(screen.queryByText("kit@provider.example")).toBeNull();
		if (adds) {
			await screen.findByRole("dialog");
			expect(await dialog().findByLabelText(/^Client/)).toHaveValue("c1");
		} else {
			expect(screen.queryByRole("dialog")).toBeNull();
		}
		expect(screen.queryByRole("link", { name: "Clients" })).toBeNull();
	});

	it("is changed and deleted here, with a reason when it cannot be", async () => {
		const { sent } = await open({
			writes: {
				"PUT /msp/clients/c1": {
					status: 409,
					data: { error: "A client with this name already exists" },
				},
			},
		});
		expect(
			within(await line("Coastline Cars")).getByRole("button", {
				name: /^Delete Coastline Cars \(unavailable: move its 1 user or make them internal first\)$/,
			}),
		).toBeDisabled();
		fireEvent.click(
			within(await line("Coastline Cars")).getByRole("button", {
				name: "Edit Coastline Cars",
			}),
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
		fireEvent.click(dialog().getByRole("button", { name: "Cancel" }));
		fireEvent.click(
			within(await line("Brightwell School")).getByRole("button", {
				name: "Delete Brightwell School",
			}),
		);
		fireEvent.click(
			within(
				await screen.findByRole("dialog", { name: "Delete client" }),
			).getByRole("button", { name: "Delete client" }),
		);
		await waitFor(() =>
			expect(sent).toEqual([
				[
					"PUT /msp/clients/c1",
					{
						name: "Coastline",
						host_group_ids: ["g1"],
						act_outside_window: false,
					},
				],
				["DELETE /msp/clients/c2", undefined],
			]),
		);
	});

	it("locks the window switch without Manage Policies, and nothing else", async () => {
		const { sent } = await open({
			permissions: { ...CLIENTS, can_manage_policies: false },
		});
		fireEvent.click(
			within(await line("Coastline Cars")).getByRole("button", {
				name: "Edit Coastline Cars",
			}),
		);
		expect(
			await dialog().findByRole("switch", {
				name: /outside the maintenance window/,
			}),
		).toBeDisabled();
		expect(dialog().getByText(/needs Manage Policies/)).toBeVisible();
		fireEvent.click(dialog().getByRole("button", { name: "Save client" }));
		await waitFor(() => expect(sent).toHaveLength(1));
		expect(sent[0][1]).toMatchObject({ act_outside_window: false });
	});

	const CHANGES = /^(add client|edit|delete) ?/i;
	it.each([
		[
			"may not manage users",
			{ permissions: { ...CLIENTS, can_manage_users: false } },
			[],
		],
		[
			"may not manage hosts",
			{ permissions: { ...CLIENTS, can_manage_hosts: false } },
			[],
		],
		[
			"has no licence any more",
			{
				permissions: CLIENTS,
				more: {
					"GET /license/entitlements": { modules: {}, had_clients: true },
				},
			},
			[
				"Delete Brightwell School",
				"Delete Coastline Cars (unavailable: make its 1 user internal first)",
			],
		],
	])("offers only what works when staff %s", async (_, options, names) => {
		await open(options);
		const details = await openClient("Coastline Cars");
		expect(details.queryByRole("link", { name: "Add user" })).toBeNull();
		expect(
			[...new Set(buttons())].filter((name) => CHANGES.test(name)).sort(),
		).toEqual(names);
	});
});

describe("adding a client", () => {
	const create = async () => {
		const taken = await dialog().findByRole("button", {
			name: /Coastline servers.*Belongs to Coastline Cars/,
		});
		expect(taken).toBeDisabled();
		fireEvent.click(dialog().getByRole("button", { name: "Create client" }));
		expect(dialog().getByText("Enter a name")).toBeInTheDocument();
		fireEvent.change(dialog().getByLabelText(/^Name/), {
			target: { value: "  Harbour Hotel " },
		});
		fireEvent.click(dialog().getByRole("button", { name: "Test machines" }));
		fireEvent.click(
			dialog().getByRole("switch", { name: /outside the maintenance window/ }),
		);
		fireEvent.click(dialog().getByRole("button", { name: "Create client" }));
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
	};
	const CREATED = [
		"POST /msp/clients",
		{
			name: "Harbour Hotel",
			host_group_ids: ["g3"],
			act_outside_window: true,
		},
	];

	it("asks where it lives, and makes a shared one right here", async () => {
		const { sent } = await open();
		await table();
		fireEvent.click(screen.getByRole("button", { name: "Add client" }));
		fireEvent.click(
			await screen.findByRole("radio", { name: "Shared workspace" }),
		);
		fireEvent.click(dialog().getByRole("button", { name: "Continue" }));
		await create();
		expect(sent).toEqual([CREATED]);
	});

	it("leads to another server when the shared workspace runs there", async () => {
		await open();
		await table();
		fireEvent.click(screen.getByRole("button", { name: "Add client" }));
		fireEvent.click(
			await screen.findByRole("radio", { name: "Shared workspace" }),
		);
		fireEvent.click(dialog().getByRole("button", { name: "Continue" }));
		fireEvent.click(
			await dialog().findByRole("button", {
				name: "Add it on another server instead",
			}),
		);
		expect(
			await screen.findByRole("link", {
				name: "Open the Fleet page of Harbour Dental in a new tab",
			}),
		).toHaveAttribute("href", "https://patchmon.harbour-dental.example/fleet");
		fireEvent.click(dialog().getByRole("button", { name: "Back" }));
		expect(await dialog().findByLabelText(/^Name/)).toBeInTheDocument();
	});

	it("goes straight to the form without the own-server part", async () => {
		const { sent } = await open({ permissions: CLIENTS });
		await table();
		fireEvent.click(screen.getByRole("button", { name: "Add client" }));
		expect(screen.queryByRole("radio")).toBeNull();
		expect(screen.queryByText("Add it on another server instead")).toBeNull();
		await create();
		expect(sent).toEqual([CREATED]);
	});

	it("explains the client install when client logins cannot work here", async () => {
		await open({
			clients: clientsAnswer({
				clients: [],
				logins: { state: "unsupported", message: "Not on this server" },
			}),
		});
		await table();
		expect(screen.queryByText("Not on this server")).toBeNull();
		fireEvent.click(screen.getByRole("button", { name: "Add client" }));
		fireEvent.click(
			await screen.findByRole("radio", { name: "Shared workspace" }),
		);
		fireEvent.click(dialog().getByRole("button", { name: "Continue" }));
		expect(
			await screen.findByText("Where does the shared workspace run?"),
		).toBeInTheDocument();
	});

	it.each([
		["ready", true],
		["not_set_up", true],
		["needs_admin", true],
		["unsupported", false],
	])("is offered in the %s state: %s", async (state, offered) => {
		await open({
			permissions: CLIENTS,
			clients: clientsAnswer({ clients: [], logins: { state, message: "" } }),
		});
		await screen.findByText(offered ? "No clients yet" : "No clients");
		expect(
			screen.queryAllByRole("button", { name: "Add client" }),
		).toHaveLength(offered ? 2 : 0);
	});

	const WARNING =
		"Everybody who already has an account here is internal and sees the hosts of all clients. Check your list of users first. Once you have a client, a new account has no access until you assign it.";
	it("warns before the first client, not later", async () => {
		const first = await open({
			permissions: CLIENTS,
			clients: clientsAnswer({ clients: [] }),
		});
		fireEvent.click(
			(await screen.findAllByRole("button", { name: "Add client" }))[0],
		);
		await dialog().findByRole("button", { name: /Test machines/ });
		expect(document.querySelector('[role="dialog"]')).toHaveTextContent(
			WARNING,
		);
		first.unmount();
		await open({ permissions: CLIENTS });
		await table();
		fireEvent.click(screen.getByRole("button", { name: "Add client" }));
		await dialog().findByRole("button", { name: /Test machines/ });
		expect(document.querySelector('[role="dialog"]')).not.toHaveTextContent(
			"Everybody who already has an account",
		);
	});

	it("the warning has no link for somebody who cannot open the users page", () => {
		const { container } = render(<FirstClientWarning canOpenUsers={false} />);
		expect(container).toHaveTextContent(WARNING);
		expect(screen.queryByRole("link")).toBeNull();
	});
});

describe("the state of client logins", () => {
	it("shows the SQL a database administrator has to run", async () => {
		const sql = "CREATE ROLE patchmon_client NOLOGIN;";
		await open({
			clients: {
				...SHARED,
				logins: { state: "needs_admin", message: "", sql },
			},
		});
		const block = within(
			await screen.findByRole("region", { name: "Client logins" }),
		);
		fireEvent.click(block.getByRole("button", { name: "Copy SQL" }));
		await waitFor(() => expect(copyText).toHaveBeenCalledWith(sql));
		expect(block.getByRole("button", { name: "Check again" })).toBeVisible();
	});

	it("is not mentioned on a server with only clients of their own", async () => {
		await open({
			clients: clientsAnswer({
				clients: [],
				logins: { state: "not_set_up", message: "" },
			}),
		});
		await table();
		await settle();
		expect(screen.queryByRole("region", { name: "Client logins" })).toBeNull();
	});
});

describe("opening Fleet before signing in", () => {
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
				: answer?.(route, body);
	};

	it.each(["/fleet", "/settings/clients"])(
		"lands on it after signing in at %s",
		async (path) => {
			const { server } = createStaffServer({ permissions: CLIENTS });
			signedOut(server);
			openApp(server, path);
			await waitFor(() => expect(address()).toBe("/login"));
			await signIn();
			await waitFor(() => expect(address()).toBe("/fleet"));
			await line("Coastline Cars");
		},
	);

	it("does not bring the next person there after a sign-out", async () => {
		await open({ permissions: CLIENTS, users: USERS });
		await table();
		fireEvent.click(screen.getAllByTitle("Sign out")[0]);
		await waitFor(() => expect(address()).toBe("/login"));
		await signIn();
		await waitFor(() => expect(address()).toBe("/"));
	});
});

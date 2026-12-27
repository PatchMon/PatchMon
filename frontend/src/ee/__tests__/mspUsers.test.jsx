import {
	act,
	fireEvent,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { pageLoaders } from "../../utils/routePrefetch";
import { address, openApp, pageText } from "./mspApp";
import {
	ALL,
	clientsAnswer,
	createStaffServer,
	SAM_ENTRY,
	STAFF,
	stranger,
	USERS,
	unassigned,
} from "./staffServer";

vi.mock("canvas-confetti", () => ({ default: vi.fn() }));
vi.mock("react-chartjs-2", () => ({
	Bar: () => null,
	Doughnut: () => null,
	Line: () => null,
	Pie: () => null,
}));

const PAGE = "/settings/users";
const MAY_ACT = "May patch and reboot";

const settle = (ms = 50) =>
	act(async () => {
		await new Promise((done) => setTimeout(done, ms));
	});
const lines = (email) =>
	screen
		.getAllByText(email)
		.map((element) => element.closest("tr, .card"))
		.filter(Boolean);
const row = (email) => lines(email).find((element) => element.tagName === "TR");
const names = () =>
	[...document.querySelectorAll("tbody tr")].map(
		(line) => line.querySelector("span").textContent,
	);
const open = async (server, path = PAGE) => {
	openApp(server, path);
	await screen.findAllByText(STAFF.email);
	await settle();
};
const dialog = () => within(document.querySelector('[role="dialog"]'));
const submit = () =>
	fireEvent.submit(document.querySelector('[role="dialog"] form'));
const closed = () =>
	waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
const fill = (label, value) =>
	fireEvent.change(dialog().getByLabelText(label), { target: { value } });
const press = (name) => fireEvent.click(dialog().getByRole("button", { name }));
const optionsOf = (label) =>
	[...dialog().getByLabelText(label).querySelectorAll("option")].map(
		(option) => option.textContent,
	);
const fillPerson = () => {
	fill(/^Username/, " alex ");
	fill(/^Email/, "alex@coastline.example");
	fill(/^First name/, "Alex");
	fill(/^Password/, "Str0ng!pass");
};
const PERSON = {
	username: "alex",
	email: "alex@coastline.example",
	first_name: "Alex",
	last_name: "",
	password: "Str0ng!pass",
};

beforeAll(() =>
	Promise.all([
		import("../msp/manage/AddUserModal"),
		import("../msp/manage/EditClientUserModal"),
		import("../msp/manage/WaitingAccounts"),
		pageLoaders.OidcSettings(),
	]),
);
afterEach(() => vi.unstubAllGlobals());

describe("who has access to what", () => {
	const people = () =>
		createStaffServer({
			users: [...USERS, stranger("robin")],
			clientUsers: [SAM_ENTRY, unassigned("u-robin")],
		});

	it("says internal, external with the client, or waiting", async () => {
		await open(people().server);
		for (const [email, role, access] of [
			["kit@provider.example", "Readonly", /Internal/],
			["sam@coastline.example", "Host manager", /External.*Coastline Cars/],
			["robin@elsewhere.example", "None", /Waiting for access/],
		]) {
			const shown = lines(email);
			expect(shown).toHaveLength(2);
			for (const element of shown) {
				expect(element).toHaveTextContent(role);
				expect(element).toHaveTextContent(access);
			}
		}
		expect(
			screen.getByRole("columnheader", { name: "Access" }),
		).toBeInTheDocument();
		expect(pageText()).not.toMatch(/\bstaff\b|client.user|not assigned/i);
	});

	it("filters by internal, external and one client, and keeps it in the address", async () => {
		await open(people().server);
		const filter = screen.getByLabelText("Show users");
		expect(
			[...filter.querySelectorAll("option")].map(
				(option) => option.textContent,
			),
		).toEqual([
			"All users",
			"Internal",
			"External",
			"Coastline Cars",
			"Brightwell School",
		]);
		expect(names()).toEqual(["morgan", "sam", "kit", "robin"]);
		for (const [value, shown, place] of [
			["internal", ["morgan", "kit"], "?access=internal"],
			["external", ["sam"], "?access=external"],
			["client:c1", ["sam"], "?client=c1"],
			["client:c2", [], "?client=c2"],
			["", ["morgan", "sam", "kit", "robin"], ""],
		]) {
			fireEvent.change(filter, { target: { value } });
			await waitFor(() => expect(address()).toBe(`${PAGE}${place}`));
			expect(names()).toEqual(shown);
			expect(filter).toHaveValue(value);
			expect(
				screen.queryByText("Brightwell School has no users yet") !== null,
			).toBe(value === "client:c2");
		}
	});

	it("opens filtered from a link, and shows everybody for a client that is gone", async () => {
		const { unmount } = openApp(people().server, `${PAGE}?client=c1`);
		await screen.findAllByText("sam@coastline.example");
		expect(names()).toEqual(["sam"]);
		expect(screen.getByLabelText("Show users")).toHaveValue("client:c1");
		unmount();
		await open(people().server, `${PAGE}?client=gone`);
		expect(names()).toHaveLength(4);
	});

	it("finds people by the name of their client", async () => {
		openApp(people().server, `${PAGE}?search=coastline%20c`);
		await waitFor(() => expect(names()).toEqual(["sam"]));
	});

	it("names the clients from the users for somebody who may not see hosts", async () => {
		const { server } = createStaffServer({
			permissions: { can_view_users: true },
		});
		await open(server);
		expect(row("sam@coastline.example")).toHaveTextContent("Coastline Cars");
		expect(screen.getByLabelText("Show users")).toHaveTextContent(
			"Coastline Cars",
		);
		expect(server.calls).not.toContain("GET /msp/clients");
	});
});

describe("a server without client logins", () => {
	const plain = () =>
		createStaffServer({
			modules: { pmvas: "active" },
			users: [STAFF, USERS[2]],
		});

	it("keeps its users page", async () => {
		const { server } = plain();
		await open(server, `${PAGE}?client=c1&access=external&add=1`);
		expect(names()).toEqual(["morgan", "kit"]);
		expect(screen.queryByRole("dialog")).toBeNull();
		expect(screen.queryByLabelText("Show users")).toBeNull();
		expect(screen.queryByRole("columnheader", { name: "Access" })).toBeNull();
		expect(screen.queryByText(/^(internal|external)$/i)).toBeNull();
		expect(server.calls.filter((call) => call.includes("/msp/"))).toEqual([]);

		fireEvent.click(screen.getByRole("button", { name: "Add User" }));
		await dialog().findByLabelText(/^Username/);
		expect(dialog().queryByRole("radio")).toBeNull();
		press("Cancel");
		fireEvent.click(screen.getAllByLabelText("Edit kit")[0]);
		expect(await screen.findByLabelText(/^Role/)).toBeInTheDocument();
		expect(dialog().queryByText("Access")).toBeNull();
	});
});

describe("adding a user", () => {
	const openAdd = async (server, path) => {
		await open(server, path);
		if (!screen.queryByRole("dialog")) {
			fireEvent.click(screen.getByRole("button", { name: "Add User" }));
		}
		await screen.findByRole("dialog");
	};
	const choose = (name) =>
		fireEvent.click(dialog().getByRole("radio", { name }));

	it("asks first whether the user is internal or external", async () => {
		const { server, sent } = createStaffServer();
		await openAdd(server);
		expect(dialog().getByRole("radio", { name: "Internal" })).toHaveFocus();
		for (const option of dialog().getAllByRole("radio")) {
			expect(option).not.toBeChecked();
		}
		expect(dialog().queryByLabelText(/^Username/)).toBeNull();
		expect(dialog().getByRole("button", { name: "Add user" })).toBeDisabled();
		submit();
		expect(sent).toEqual([]);
	});

	it("adds an internal user, who gets no client", async () => {
		const { server, sent } = createStaffServer();
		await openAdd(server);
		choose("Internal");
		expect(dialog().queryByLabelText(/^Client/)).toBeNull();
		expect(dialog().queryByRole("switch")).toBeNull();
		await dialog().findByRole("option", { name: "Admin" });
		submit();
		expect(
			dialog().getByText("Choose a role", { selector: "p" }),
		).toBeInTheDocument();
		expect(sent).toEqual([]);
		fillPerson();
		fill(/^Role/, "auditor");
		submit();
		await closed();
		expect(sent).toEqual([
			["POST /auth/admin/users", { ...PERSON, role: "auditor" }],
		]);
	});

	it("adds an external user with a client and a role that explains itself", async () => {
		const { server, sent } = createStaffServer();
		await openAdd(server);
		choose("External");
		await dialog().findByRole("option", { name: "Host manager" });
		expect(optionsOf(/^Role/)).toEqual([
			"Choose a role",
			"Host manager",
			"Auditor",
		]);
		fill(/^Role/, "auditor");
		expect(
			dialog().getByText(/Nothing in this role works for external users/),
		).toBeInTheDocument();
		fill(/^Role/, "host_manager");
		for (const text of [
			"Works for external users: View Dashboard, View Hosts.",
			"Has no effect for external users in this version: Manage Hosts.",
			'Only with "May patch and reboot" on: Manage Patching.',
		]) {
			expect(dialog().getByText(text)).toBeInTheDocument();
		}
		submit();
		expect(
			dialog().getByText("Choose a client", { selector: "p" }),
		).toBeInTheDocument();
		expect(sent).toEqual([]);
		fillPerson();
		fill(/^Client/, "c2");
		submit();
		await closed();
		expect(sent).toEqual([
			["POST /msp/clients/c2/users", { ...PERSON, role: "host_manager" }],
		]);
	});

	it("lets an external user patch and reboot only when switched on", async () => {
		const { server, sent } = createStaffServer();
		await openAdd(server, `${PAGE}?client=c1`);
		await dialog().findByRole("option", { name: "Host manager" });
		fillPerson();
		fill(/^Role/, "host_manager");
		const control = dialog().getByRole("switch", { name: MAY_ACT });
		expect(control).not.toBeChecked();
		expect(control).toHaveAccessibleDescription(
			"Only for hosts of this client, and only what the role allows.",
		);
		fireEvent.click(control);
		expect(
			dialog().getByText(
				"Works for external users: View Dashboard, View Hosts, Manage Patching.",
			),
		).toBeInTheDocument();
		submit();
		await closed();
		expect(sent).toEqual([
			[
				"POST /msp/clients/c1/users",
				{ ...PERSON, role: "host_manager", may_act: true },
			],
		]);
	});

	it("keeps what was typed when the answer changes, but not the role", async () => {
		const { server, sent } = createStaffServer();
		await openAdd(server);
		choose("Internal");
		await dialog().findByRole("option", { name: "Superadmin" });
		fillPerson();
		fill(/^Role/, "superadmin");
		choose("External");
		expect(dialog().getByLabelText(/^Username/)).toHaveValue(" alex ");
		expect(dialog().getByLabelText(/^Role/)).toHaveValue("");
		fill(/^Client/, "c1");
		submit();
		expect(
			dialog().getByText("Choose a role", { selector: "p" }),
		).toBeInTheDocument();
		expect(sent).toEqual([]);
	});

	it("opens from a client with that client chosen, once", async () => {
		const { server } = createStaffServer();
		openApp(server, `${PAGE}?client=c2&add=1`);
		await screen.findByRole("dialog", { name: "Add user" });
		expect(dialog().getByRole("radio", { name: "External" })).toBeChecked();
		expect(await dialog().findByLabelText(/^Client/)).toHaveValue("c2");
		await waitFor(() => expect(address()).toBe(`${PAGE}?client=c2`));
		press("Cancel");
		await closed();
		await settle();
		expect(screen.queryByRole("dialog")).toBeNull();
	});

	it("says where to add a client when there is none", async () => {
		const { server, sent } = createStaffServer({
			clients: clientsAnswer({ clients: [] }),
			clientUsers: [],
			users: [STAFF],
		});
		await openAdd(server);
		choose("External");
		expect(
			await dialog().findByRole("link", {
				name: "Add a client on the Fleet page",
			}),
		).toHaveAttribute("href", "/fleet");
		expect(dialog().queryByLabelText(/^Username/)).toBeNull();
		expect(dialog().getByRole("button", { name: "Add user" })).toBeDisabled();
		submit();
		expect(sent).toEqual([]);
		choose("Internal");
		expect(dialog().getByLabelText(/^Username/)).toBeInTheDocument();
	});

	it("says why a server cannot have external users", async () => {
		const message = "Client logins need a direct connection to PostgreSQL.";
		const { server } = createStaffServer({
			clients: clientsAnswer({ logins: { state: "unsupported", message } }),
		});
		await openAdd(server);
		choose("External");
		expect(await dialog().findByText(message)).toBeInTheDocument();
		expect(dialog().queryByRole("combobox")).toBeNull();
		expect(dialog().getByRole("button", { name: "Add user" })).toBeDisabled();
	});

	it.each([
		[
			"a name that is taken",
			{ error: "Username or email already in use" },
			"Username or email already in use",
		],
		[
			"a database that needs an administrator",
			{
				code: "logins_not_ready",
				error: "Client logins are not ready",
				logins: { state: "needs_admin", message: "", sql: "CREATE ROLE x;" },
			},
			"CREATE ROLE x;",
		],
	])("shows a refusal because of %s in the form", async (_, data, text) => {
		const { server } = createStaffServer({
			writes: { "POST /msp/clients/c1/users": { status: 409, data } },
		});
		await openAdd(server, `${PAGE}?client=c1`);
		await dialog().findByRole("option", { name: "Host manager" });
		fillPerson();
		fill(/^Role/, "host_manager");
		submit();
		expect(await dialog().findByText(text)).toBeInTheDocument();
		expect(dialog().getByLabelText(/^Username/)).toHaveValue(" alex ");
	});

	it("offers only external users while SSO decides the roles", async () => {
		const { server } = createStaffServer({
			more: { "GET /auth/oidc/config": { enabled: true, syncRoles: true } },
		});
		await openAdd(server);
		expect(
			screen.getByRole("dialog", { name: "Add external user" }),
		).toBeInTheDocument();
		expect(dialog().queryByRole("radio")).toBeNull();
		expect(await dialog().findByLabelText(/^Client/)).toHaveValue("");
	});

	it.each([
		[
			"may not manage hosts",
			{ permissions: { ...ALL, can_manage_hosts: false } },
		],
		[
			"has no licence for clients",
			{
				more: {
					"GET /license/entitlements": { modules: {}, had_clients: true },
				},
			},
		],
	])("does not ask somebody who %s", async (_, options) => {
		const { server } = createStaffServer(options);
		await openAdd(server, `${PAGE}?client=c1&add=1`);
		expect(await dialog().findByLabelText(/^Username/)).toBeInTheDocument();
		expect(dialog().queryByRole("radio")).toBeNull();
	});
});

describe("editing a user", () => {
	const openEdit = async (server, name) => {
		await open(server);
		fireEvent.click(screen.getAllByLabelText(`Edit ${name}`)[0]);
		await screen.findByRole("dialog");
		await settle();
	};

	it("moves an external user to another client and changes the role", async () => {
		const { server, sent } = createStaffServer();
		await openEdit(server, "sam");
		expect(dialog().getByLabelText(/^Client/)).toHaveValue("c1");
		expect(dialog().getByLabelText(/^Role/)).toHaveValue("host_manager");
		fill(/^Client/, "c2");
		fill(/^Role/, "auditor");
		press("Save changes");
		await closed();
		expect(sent).toEqual([
			["PUT /msp/client-users/u-sam", { client_id: "c2", role: "auditor" }],
		]);
	});

	it("leads to the name, email and status, without a role", async () => {
		const { server } = createStaffServer();
		await openEdit(server, "sam");
		press("Name, email and status");
		expect(await screen.findByLabelText(/^Username/)).toHaveValue("sam");
		expect(screen.queryByLabelText(/^Role/)).toBeNull();
		expect(dialog().queryByText("Access")).toBeNull();
	});

	it.each([
		[undefined, true],
		[false, true],
		[true, false],
	])("changes may_act %s in the form", async (saved, next) => {
		const { server, sent } = createStaffServer({
			clientUsers: [{ ...SAM_ENTRY, may_act: saved }],
		});
		await openEdit(server, "sam");
		const control = dialog().getByRole("switch", { name: MAY_ACT });
		expect(control).toHaveAttribute("aria-checked", String(!next));
		fireEvent.click(control);
		press("Save changes");
		await closed();
		expect(sent).toEqual([
			[
				"PUT /msp/client-users/u-sam",
				{ client_id: "c1", role: "host_manager", may_act: next },
			],
		]);
	});

	it("saves nothing while the present rights of the user are not loaded", async () => {
		const writes = {
			"GET /msp/client-users": { status: 503, data: { error: "Busy" } },
		};
		const { server, sent } = createStaffServer({ writes });
		await openEdit(server, "sam");
		await waitFor(() =>
			expect(document.querySelector('[role="dialog"]')).toHaveTextContent(
				/what this user has now\. Busy/,
			),
		);
		fill(/^Client/, "c2");
		fill(/^Role/, "auditor");
		const save = dialog().getByRole("button", { name: /^Assign|Save changes/ });
		expect(save).toBeDisabled();
		submit();
		await settle();
		expect(sent.filter(([route]) => !route.startsWith("GET"))).toEqual([]);
		delete writes["GET /msp/client-users"];
		press("Try again");
		await waitFor(() =>
			expect(
				dialog().getByRole("button", { name: "Save changes" }),
			).toBeEnabled(),
		);
	});

	it("makes an external user internal only with a chosen role", async () => {
		const { server, sent } = createStaffServer();
		await openEdit(server, "sam");
		press("Make internal");
		await dialog().findByRole("option", { name: "Admin" });
		expect(dialog().getByText(/not limited to one client/)).toHaveTextContent(
			"The user is signed out everywhere.",
		);
		press("Make internal");
		expect(
			dialog().getByText("Choose a role", { selector: "p" }),
		).toBeInTheDocument();
		expect(sent).toEqual([]);
		fill(/^Role/, "host_manager");
		press("Make internal");
		await closed();
		expect(sent).toEqual([
			["DELETE /msp/client-users/u-sam", { role: "host_manager" }],
		]);
	});

	it("makes an internal user external, after saying what they lose", async () => {
		const { server, sent } = createStaffServer();
		await openEdit(server, "kit");
		press("Make external");
		await screen.findByRole("dialog", { name: "Make kit external" });
		expect(dialog().getByText(/signed out everywhere/)).toHaveTextContent(
			"loses their remembered devices, calendar feeds and AI assistant connections",
		);
		await dialog().findByRole("option", { name: "Host manager" });
		press("Make external");
		expect(sent).toEqual([]);
		fill(/^Client/, "c1");
		fill(/^Role/, "host_manager");
		press("Make external");
		await closed();
		expect(sent).toEqual([
			[
				"PUT /msp/client-users/u-kit",
				{ client_id: "c1", role: "host_manager" },
			],
		]);
	});

	it("shows why somebody cannot become external", async () => {
		const error =
			"This user owns active API tokens. Delete or disable them first";
		const { server } = createStaffServer({
			writes: {
				"PUT /msp/client-users/u-kit": { status: 409, data: { error } },
			},
		});
		await openEdit(server, "kit");
		press("Make external");
		await dialog().findByRole("option", { name: "Host manager" });
		fill(/^Client/, "c1");
		fill(/^Role/, "host_manager");
		press("Make external");
		expect(await dialog().findByText(error)).toBeInTheDocument();
	});

	it.each([
		["yourself", "morgan", {}],
		[
			"somebody with the same role",
			"kit",
			{ users: [STAFF, { ...USERS[2], role: STAFF.role }] },
		],
		["without a client", "kit", { clients: clientsAnswer({ clients: [] }) }],
		[
			"without the right to manage hosts",
			"kit",
			{ permissions: { ...ALL, can_manage_hosts: false } },
		],
	])("does not offer to make external: %s", async (_, name, options) => {
		const { server } = createStaffServer(options);
		await openEdit(server, name);
		expect(await screen.findByLabelText(/^Role/)).toBeInTheDocument();
		expect(
			dialog().queryByRole("button", { name: "Make external" }),
		).toBeNull();
	});

	it("does not offer to make internal without the right to manage hosts", async () => {
		const { server } = createStaffServer({
			permissions: { ...ALL, can_manage_hosts: false },
		});
		await openEdit(server, "sam");
		expect(dialog().getByLabelText(/^Username/)).toHaveValue("sam");
		expect(
			dialog().queryByRole("button", { name: "Make internal" }),
		).toBeNull();
	});

	it("still makes a user internal without a licence for clients", async () => {
		const { server, sent } = createStaffServer({
			more: {
				"GET /license/entitlements": { modules: {}, had_clients: true },
			},
		});
		await openEdit(server, "sam");
		expect(dialog().getByLabelText(/^Username/)).toHaveValue("sam");
		expect(
			dialog().getByText("External: sees only the hosts of Coastline Cars."),
		).toBeInTheDocument();
		press("Make internal");
		await screen.findByRole("dialog", { name: "Make sam internal" });
		await dialog().findByRole("option", { name: "Auditor" });
		fill(/^Role/, "auditor");
		press("Make internal");
		await closed();
		expect(sent).toEqual([
			["DELETE /msp/client-users/u-sam", { role: "auditor" }],
		]);
	});
});

describe("the switch in the list", () => {
	const control = () =>
		within(row("sam@coastline.example")).getByRole("switch", {
			name: `${MAY_ACT}: sam`,
		});

	it("shows what is saved", async () => {
		const clientUsers = [{ ...SAM_ENTRY, may_act: false }];
		const { server, sent } = createStaffServer({ clientUsers });
		await open(server);
		expect(control()).not.toBeChecked();
		clientUsers[0] = { ...SAM_ENTRY, may_act: true };
		fireEvent.click(control());
		await waitFor(() => expect(control()).toBeChecked());
		await settle();
		expect(control()).toBeEnabled();
		expect(control()).toBeChecked();
		expect(sent).toEqual([
			[
				"PUT /msp/client-users/u-sam",
				{ client_id: "c1", role: "host_manager", may_act: true },
			],
		]);
	});

	it("goes back after a refusal", async () => {
		const error = "You may not change this user";
		const { server } = createStaffServer({
			writes: {
				"PUT /msp/client-users/u-sam": { status: 403, data: { error } },
			},
		});
		await open(server);
		fireEvent.click(control());
		expect(await screen.findByText(error)).toBeInTheDocument();
		expect(control()).not.toBeChecked();
	});

	it("is a label for somebody who may not change users", async () => {
		const { server } = createStaffServer({
			permissions: { can_view_hosts: true, can_view_users: true },
			clientUsers: [{ ...SAM_ENTRY, may_act: true }],
		});
		await open(server);
		const line = within(row("sam@coastline.example"));
		expect(line.getByText(MAY_ACT)).toBeInTheDocument();
		expect(line.queryByRole("switch")).toBeNull();
	});
});

describe("accounts that wait for access", () => {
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
	const notice = (count = "2 accounts are") =>
		screen.findByRole("region", { name: `${count} waiting for access` });
	const pressIn = async (region, name) =>
		fireEvent.click(await within(region).findByRole("button", { name }));

	it("are listed first, and get a client and a role", async () => {
		const { server, sent } = withStrangers();
		await open(server);
		const region = await notice();
		expect(region).toHaveTextContent("robin@elsewhere.example");
		expect(region).toHaveTextContent("lee@elsewhere.example");
		expect(region).not.toHaveTextContent(/old@|sam@/);
		await pressIn(region, "Assign robin to a client");
		await dialog().findByRole("option", { name: "Auditor" });
		press("Assign");
		expect(
			dialog().getByText("Choose a client", { selector: "p" }),
		).toBeInTheDocument();
		expect(sent).toEqual([]);
		fill(/^Client/, "c2");
		fill(/^Role/, "host_manager");
		press("Assign");
		await closed();
		expect(sent).toEqual([
			[
				"PUT /msp/client-users/u-robin",
				{ client_id: "c2", role: "host_manager" },
			],
		]);
	});

	it("can become internal", async () => {
		const { server, sent } = withStrangers();
		await open(server);
		await pressIn(await notice(), "Make lee internal");
		await dialog().findByRole("option", { name: "Admin" });
		fill(/^Role/, "host_manager");
		press("Make internal");
		await closed();
		expect(sent).toEqual([
			["DELETE /msp/client-users/u-lee", { role: "host_manager" }],
		]);
	});

	it("are gone from the notice once nobody waits", async () => {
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
		await open(server);
		await pressIn(await notice("1 account is"), "Assign robin to a client");
		await dialog().findByRole("option", { name: "Auditor" });
		fill(/^Client/, "c1");
		fill(/^Role/, "auditor");
		press("Assign");
		await waitFor(() =>
			expect(screen.queryByText(/waiting for access/i)).toBeNull(),
		);
	});

	it("open the same form from the list", async () => {
		const { server } = withStrangers();
		await open(server);
		fireEvent.click(screen.getAllByLabelText("Edit robin")[0]);
		expect(
			await screen.findByRole("dialog", { name: "Assign robin to a client" }),
		).toBeInTheDocument();
	});

	it("are without buttons for somebody who may not change users", async () => {
		const { server } = withStrangers({
			permissions: { can_view_hosts: true, can_view_users: true },
		});
		await open(server);
		expect(within(await notice()).queryAllByRole("button")).toEqual([]);
	});

	it("can only become internal while there is no client", async () => {
		const { server } = withStrangers({
			clients: clientsAnswer({ clients: [] }),
		});
		await open(server);
		expect(
			within(await notice())
				.getAllByRole("button")
				.map((control) => control.getAttribute("aria-label")),
		).toEqual(["Make robin internal", "Make lee internal"]);
		fireEvent.click(screen.getAllByLabelText("Edit robin")[0]);
		await screen.findByRole("dialog");
		expect(
			await dialog().findByRole("link", { name: /Add a client/ }),
		).toBeInTheDocument();
		expect(dialog().getByRole("button", { name: "Assign" })).toBeDisabled();
		expect(
			dialog().getByRole("button", { name: "Make internal" }),
		).toBeEnabled();
	});

	it("show the SQL when client logins are not ready yet", async () => {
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
		await open(server);
		await pressIn(await notice(), "Assign robin to a client");
		await dialog().findByRole("option", { name: "Auditor" });
		fill(/^Client/, "c1");
		fill(/^Role/, "auditor");
		press("Assign");
		expect(await dialog().findByText(sql)).toBeInTheDocument();
	});

	it("stay on the page after the last client and the licence are gone", async () => {
		const { server, sent } = createStaffServer({
			more: {
				"GET /license/entitlements": { modules: {}, had_clients: true },
			},
			clients: clientsAnswer({
				clients: [],
				logins: { state: "unlicensed", message: "" },
			}),
			users: [STAFF, stranger("robin")],
			clientUsers: [unassigned("u-robin")],
		});
		await open(server);
		const region = await notice("1 account is");
		expect(region).toHaveTextContent(
			"They see nothing until you make them internal.",
		);
		expect(within(region).getAllByRole("button")).toHaveLength(1);
		await pressIn(region, "Make robin internal");
		await dialog().findByRole("option", { name: "Auditor" });
		fill(/^Role/, "auditor");
		press("Make internal");
		await closed();
		expect(sent).toEqual([
			["DELETE /msp/client-users/u-robin", { role: "auditor" }],
		]);
	});
});

describe("what new accounts can do", () => {
	const PAGES = {
		[PAGE]: "Enable user self-registration",
		"/settings/oidc-auth": "Auto-create users",
	};
	const SSO_NOTE =
		"An account that gets its role from an SSO group is internal.";
	const NONE = clientsAnswer({ clients: [] });
	const openPage = async (path, { entitlements, ...options } = {}) => {
		const { server } = createStaffServer({
			...options,
			permissions: { ...ALL, can_manage_settings: true },
			more: {
				"GET /settings": { signup_enabled: true },
				"GET /auth/oidc/settings": { oidc_auto_create_users: true },
				...(entitlements && { "GET /license/entitlements": entitlements }),
			},
		});
		openApp(server, path);
		return screen.findByRole("switch", { name: PAGES[path] });
	};

	it.each(
		Object.keys(PAGES).flatMap((path) => [
			[
				path,
				"with a client",
				{},
				"assign them to a client or make them internal",
			],
			[
				path,
				"after the last client",
				{
					clients: NONE,
					entitlements: { modules: { msp: "active" }, had_clients: true },
				},
				"assign them to a client or make them internal",
			],
			[
				path,
				"without a licence",
				{ clients: NONE, entitlements: { modules: {}, had_clients: true } },
				"make them internal",
			],
		]),
	)("%s says it %s", async (path, _, options, text) => {
		const toggle = await openPage(path, options);
		const note = `New accounts have no access until you ${text}.`;
		await waitFor(() => expect(pageText()).toContain(note));
		expect(pageText().includes(SSO_NOTE)).toBe(path !== PAGE);
		if (path !== PAGE) return;
		expect(toggle).toHaveAccessibleDescription(expect.stringContaining(note));
		expect(
			await screen.findByText(/Not used, because new accounts wait/),
		).toBeInTheDocument();
	});

	it.each(Object.keys(PAGES))(
		"%s says nothing on a server that never had a client",
		async (path) => {
			await openPage(path, { clients: NONE, clientUsers: [], users: [STAFF] });
			await settle();
			expect(pageText()).not.toMatch(/New accounts have no access|Not used,/);
		},
	);
});

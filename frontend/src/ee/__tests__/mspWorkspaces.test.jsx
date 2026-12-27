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
import { settingsActiveHref } from "../../components/settings/settingsNav";
import { copyText } from "../../utils/clipboard";
import { pageLoaders } from "../../utils/routePrefetch";
import { fleet } from "./fleetServer";
import { address, openApp, pageText } from "./mspApp";
import { createWorkspaceServer, creating, workspace } from "./workspaceServer";

vi.mock("../../utils/clipboard", () => ({ copyText: vi.fn(async () => true) }));
vi.mock("canvas-confetti", () => ({ default: vi.fn() }));
vi.mock("react-chartjs-2", () => ({
	Bar: () => null,
	Doughnut: () => null,
	Line: () => null,
	Pie: () => null,
}));

const LIST = "/settings/clients";
const PAGE = "/settings/clients/workspaces/w1";
const button = (name) => screen.getByRole("button", { name });
const actionNames = () =>
	[
		"Continue creation",
		"Suspend again",
		"Resume",
		"New first password",
		"Suspend",
		"Release the address",
		"Delete",
	].filter((name) => screen.queryByRole("button", { name }));
const dialog = () => within(document.querySelector('[role="dialog"]'));

beforeAll(() =>
	Promise.all([
		pageLoaders.MspClients(),
		pageLoaders.MspWorkspaces(),
		pageLoaders.Fleet(),
	]),
);
beforeEach(() => copyText.mockClear());
afterEach(() => {
	vi.unstubAllGlobals();
	vi.useRealTimers();
});

describe("own workspaces on the Clients page", () => {
	it("lists them with address, state, hosts and size, and links to each", async () => {
		const { mock } = createWorkspaceServer({
			workspaces: [
				workspace(),
				creating(2, { id: "w2", name: "Beta" }),
				creating(1, { id: "w3", name: "Gamma" }, { running: false }),
				workspace({ id: "w4", name: "Delta", served: false }),
				workspace({ id: "w5", name: "Eps", state: "deleted", served: false }),
			],
		});
		openApp(mock, LIST);
		const section = within(
			await screen.findByRole("region", { name: "Own workspaces" }),
		);
		const line = section
			.getAllByRole("link", { name: "Acme Ltd" })
			.map((link) => link.closest("tr"))
			.find(Boolean);
		for (const text of ["acme.example.com", "Active", "12", "24.0 MB"]) {
			expect(line).toHaveTextContent(text);
		}
		expect(within(line).getByRole("link")).toHaveAttribute("href", PAGE);
		for (const text of ["Being created", "Creation stopped", "Not reachable"]) {
			expect(section.getAllByText(text).length).toBeGreaterThan(0);
		}
		expect(section.queryByText("Eps")).toBeNull();
		fireEvent.click(
			section.getByRole("button", { name: "Deleted workspaces (1)" }),
		);
		expect(section.getAllByText("Eps").length).toBeGreaterThan(0);
		expect(section.getByText(/Check your backup/)).toBeInTheDocument();
		expect(pageText()).not.toMatch(/tenant|\bcontext\b/i);
	});

	it.each([
		["there is no such page on this server", null],
		["there are none", []],
	])("shows nothing when %s", async (_, workspaces) => {
		const { mock } = createWorkspaceServer({ workspaces });
		openApp(mock, LIST);
		await screen.findByText("No clients yet");
		await waitFor(() => expect(mock.calls).toContain("GET /msp/workspaces"));
		expect(screen.queryByText("Own workspaces")).toBeNull();
		expect(screen.queryByText(/could not load/i)).toBeNull();
	});

	it("asks where the client should live, and opens the shared form", async () => {
		const { mock } = createWorkspaceServer({ workspaces: [] });
		openApp(mock, LIST);
		await screen.findByText("No clients yet");
		await waitFor(() => expect(mock.calls).toContain("GET /msp/workspaces"));
		fireEvent.click(screen.getAllByRole("button", { name: "Add client" })[0]);
		expect(
			dialog().getByRole("radio", { name: "Shared workspace" }),
		).toBeChecked();
		expect(
			dialog().getByRole("radio", { name: "Own workspace" }),
		).toBeEnabled();
		fireEvent.click(dialog().getByRole("button", { name: "Continue" }));
		expect(await dialog().findByLabelText(/^Name/)).toBeInTheDocument();
	});

	it("opens the form at once where own workspaces are switched off", async () => {
		const { mock } = createWorkspaceServer({
			workspaces: [],
			server: { state: "off", message: "Switched off.", room: 0 },
		});
		openApp(mock, LIST);
		await screen.findByText("No clients yet");
		await waitFor(() => expect(mock.calls).toContain("GET /msp/workspaces"));
		fireEvent.click(screen.getAllByRole("button", { name: "Add client" })[0]);
		expect(dialog().getByLabelText(/^Name/)).toBeInTheDocument();
		expect(dialog().queryByRole("radio")).toBeNull();
	});

	it("says why an own workspace cannot be made here", async () => {
		const message = "This server's database user may not create databases.";
		const { mock } = createWorkspaceServer({
			workspaces: [],
			server: { state: "no_rights", message, room: 0 },
		});
		openApp(mock, LIST);
		await screen.findByText("No clients yet");
		await waitFor(() => expect(mock.calls).toContain("GET /msp/workspaces"));
		fireEvent.click(screen.getAllByRole("button", { name: "Add client" })[0]);
		expect(
			dialog().getByRole("radio", { name: "Own workspace" }),
		).toBeDisabled();
		expect(dialog().getByText(message)).toBeInTheDocument();
	});

	it("does not ask staff who cannot make one", async () => {
		const { mock } = createWorkspaceServer({ canManage: false });
		openApp(mock, LIST);
		await screen.findByRole("region", { name: "Own workspaces" });
		expect(screen.queryByText(/Check your backup/)).toBeNull();
		fireEvent.click(screen.getAllByRole("button", { name: "Add client" })[0]);
		expect(dialog().getByLabelText(/^Name/)).toBeInTheDocument();
	});
});

describe("the choice on the Fleet page", () => {
	const ask = async (over = {}) => {
		const { mock } = createWorkspaceServer({
			permissions: {
				can_view_hosts: true,
				can_view_users: true,
				can_view_fleet: true,
				can_manage_fleet: true,
			},
			...over,
			writes: { "GET /fleet/clients": { status: 200, data: fleet([]) } },
		});
		openApp(mock, "/fleet");
		fireEvent.click(
			(await screen.findAllByRole("button", { name: "Add client" }))[0],
		);
		await waitFor(() => expect(mock.calls).toContain("GET /msp/workspaces"));
		await act(async () => {
			await new Promise((done) => setTimeout(done, 50));
		});
		return dialog()
			.getAllByRole("radio")
			.map((radio) => radio.getAttribute("aria-label"));
	};

	it("offers an own workspace on this server and opens the form", async () => {
		expect(await ask()).toEqual([
			"Shared workspace",
			"Own workspace",
			"Own server",
		]);
		fireEvent.click(dialog().getByRole("radio", { name: "Own workspace" }));
		fireEvent.click(dialog().getByRole("button", { name: "Continue" }));
		expect(
			await screen.findByLabelText(/^Name of the client/),
		).toBeInTheDocument();
		expect(address()).toBe("/settings/clients/workspaces/new");
	});

	it.each([
		["the server has no such page", { workspaces: null }],
		[
			"they are switched off",
			{ server: { state: "off", message: "Switched off.", room: 0 } },
		],
		["the person is no superadmin", { canManage: false }],
	])("does not offer it when %s", async (_, over) => {
		expect(await ask(over)).toEqual(["Shared workspace", "Own server"]);
	});
});

describe("one workspace", () => {
	it.each([
		["active", workspace(), ["New first password", "Suspend"]],
		[
			"active, administrator has signed in",
			workspace({
				administrator: { username: "ana", email: "a@b.c", signed_in: true },
			}),
			["Suspend"],
		],
		[
			"not served",
			workspace({ served: false, problem: "not_served", last_error: "x" }),
			["Resume", "Suspend"],
		],
		[
			"its database cannot be opened",
			workspace({ served: false, problem: "database", last_error: "x" }),
			["Suspend"],
		],
		[
			"its address is in CORS_ORIGIN",
			workspace({
				served: false,
				problem: "address_in_cors_origin",
				last_error: "x",
			}),
			["Suspend"],
		],
		[
			"suspended, its address is in CORS_ORIGIN",
			workspace({
				state: "suspended",
				served: false,
				problem: "address_in_cors_origin",
				last_error: "x",
			}),
			["Delete"],
		],
		[
			"suspended",
			workspace({ state: "suspended", served: false }),
			["Resume", "Delete"],
		],
		[
			"suspended but still open",
			workspace({ state: "suspended", served: true }),
			["Suspend again"],
		],
		["being created", creating(2), []],
		[
			"creation stopped",
			creating(2, {}, { running: false, error: "It took too long." }),
			["Continue creation", "Delete"],
		],
		["deleting", workspace({ state: "deleting", served: false }), ["Delete"]],
		[
			"deleted",
			workspace({ state: "deleted", served: false }),
			["Release the address"],
		],
		["released", workspace({ state: "released", served: false }), []],
	])("offers what fits: %s", async (_, entry, expected) => {
		const { mock } = createWorkspaceServer({ workspaces: [entry] });
		openApp(mock, PAGE);
		await screen.findByRole("heading", { level: 1, name: "Acme Ltd" });
		await waitFor(() =>
			expect(screen.queryByText(/Only a superadmin/)).toBeNull(),
		);
		expect(actionNames()).toEqual(expected);
	});

	it("shows its facts and leaves out what is not known", async () => {
		const { mock } = createWorkspaceServer({
			workspaces: [workspace({ connections: null, size_bytes: null })],
		});
		openApp(mock, PAGE);
		expect(
			await screen.findByText("ana (ana@acme.example), has not signed in yet"),
		).toBeInTheDocument();
		expect(
			screen.getByRole("link", { name: /Open workspace/ }),
		).toHaveAttribute("href", "https://acme.example.com");
		expect(screen.queryByText("Database size")).toBeNull();
		expect(screen.queryByText("Database connections")).toBeNull();
		expect(screen.queryByText("Suspended")).toBeNull();
	});

	it("says before a suspension what does not come back", async () => {
		const { mock } = createWorkspaceServer({ workspaces: [workspace()] });
		openApp(mock, PAGE);
		fireEvent.click(await screen.findByRole("button", { name: "Suspend" }));
		expect(
			await screen.findByText(/are not made up for afterwards/),
		).toBeInTheDocument();
	});

	it("does not call idle database connections in use", async () => {
		const { mock } = createWorkspaceServer({
			workspaces: [workspace({ connections: { used: 5, limit: 5 } })],
		});
		openApp(mock, PAGE);
		expect(await screen.findByText("5 open, at most 5")).toBeInTheDocument();
	});

	it("shows the server's reason once, and resumes", async () => {
		const reason =
			"This server does not serve the workspace. Resume it to try again.";
		const { mock, sent } = createWorkspaceServer({
			workspaces: [
				workspace({ served: false, problem: "not_served", last_error: reason }),
			],
		});
		openApp(mock, PAGE);
		expect(await screen.findByText(reason)).toBeInTheDocument();
		expect(screen.queryByText(/should be open/)).toBeNull();
		fireEvent.click(await screen.findByRole("button", { name: "Resume" }));
		await waitFor(() =>
			expect(sent.map(([route]) => route)).toEqual([
				"POST /msp/workspaces/w1/resume",
			]),
		);
	});

	it("suspends only after a yes, and resumes", async () => {
		const { mock, sent } = createWorkspaceServer();
		openApp(mock, PAGE);
		fireEvent.click(await screen.findByRole("button", { name: "Suspend" }));
		expect(dialog().getByText(/Nothing is deleted/)).toBeInTheDocument();
		fireEvent.click(dialog().getByRole("button", { name: "Cancel" }));
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
		expect(sent).toEqual([]);
		fireEvent.click(button("Suspend"));
		fireEvent.click(dialog().getByRole("button", { name: "Suspend" }));
		fireEvent.click(await screen.findByRole("button", { name: "Resume" }));
		await screen.findByRole("button", { name: "Suspend" });
		expect(sent.map(([route]) => route)).toEqual([
			"POST /msp/workspaces/w1/suspend",
			"POST /msp/workspaces/w1/resume",
		]);
	});

	it("deletes only with the name typed in", async () => {
		const { mock, sent } = createWorkspaceServer({
			workspaces: [workspace({ state: "suspended", served: false })],
		});
		openApp(mock, PAGE);
		fireEvent.click(await screen.findByRole("button", { name: "Delete" }));
		expect(dialog().getByText(/It cannot be undone/)).toBeInTheDocument();
		const submit = () => fireEvent.submit(document.querySelector("form"));
		const type = (value) =>
			fireEvent.change(dialog().getByLabelText(/^Type Acme Ltd to confirm/), {
				target: { value },
			});
		type("acme ltd");
		expect(
			dialog().getByRole("button", { name: "Delete workspace" }),
		).toBeDisabled();
		submit();
		expect(sent).toEqual([]);
		type("Acme Ltd");
		submit();
		expect(
			await screen.findByRole("button", { name: "Release the address" }),
		).toBeInTheDocument();
		expect(sent).toEqual([
			["DELETE /msp/workspaces/w1", { confirm: "Acme Ltd" }],
		]);
		expect(screen.getByText(/The address stays reserved/)).toBeInTheDocument();
	});

	it("shows the server's refusal and stays as it was", async () => {
		const error = "The change is stored but not in force yet. Try again.";
		const { mock } = createWorkspaceServer({
			workspaces: [workspace({ state: "suspended", served: false })],
			writes: {
				"POST /msp/workspaces/w1/resume": {
					status: 503,
					data: { code: "reload_failed", error },
				},
			},
		});
		openApp(mock, PAGE);
		fireEvent.click(await screen.findByRole("button", { name: "Resume" }));
		expect(await screen.findByRole("alert")).toHaveTextContent(error);
		expect(button("Resume")).toBeEnabled();
	});

	it("without a licence only suspending and deleting are left", async () => {
		const message = "Own workspaces need an active licence that includes them.";
		const { mock } = createWorkspaceServer({
			workspaces: [workspace({ state: "suspended", served: false })],
			server: { state: "unlicensed", message, room: 0 },
		});
		openApp(mock, PAGE);
		expect(await screen.findByText(message)).toBeInTheDocument();
		expect(button("Resume")).toBeDisabled();
		expect(button("Delete")).toBeEnabled();
	});

	it("staff who may only look have no buttons", async () => {
		const { mock } = createWorkspaceServer({ canManage: false });
		openApp(mock, PAGE);
		expect(
			await screen.findByText("Only a superadmin can change workspaces."),
		).toBeInTheDocument();
		expect(actionNames()).toEqual([]);
	});

	it.each(["w1", "new"])("%s keeps Clients marked in the menu", (page) => {
		expect(settingsActiveHref(`${LIST}/workspaces/${page}`)).toBe(LIST);
		expect(settingsActiveHref("/settings/users")).toBe("/settings/users");
	});

	it("says so when it is not there", async () => {
		const { mock } = createWorkspaceServer({ workspaces: [] });
		openApp(mock, PAGE);
		expect(
			await screen.findByText(
				"This workspace could not be found.",
				{},
				{ timeout: 4000 },
			),
		).toBeInTheDocument();
	});
});

describe("without a licence", () => {
	const message = "Own workspaces need an active licence that includes them.";
	const unlicensed = (over = {}) =>
		createWorkspaceServer({
			modules: {},
			server: { state: "unlicensed", message, room: 0, connections: null },
			...over,
		});

	it("a workspace can still be suspended and deleted", async () => {
		const { mock, sent } = unlicensed();
		openApp(mock, PAGE);
		fireEvent.click(await screen.findByRole("button", { name: "Suspend" }));
		expect(screen.queryByText(/needs a licence/)).toBeNull();
		fireEvent.click(dialog().getByRole("button", { name: "Suspend" }));
		expect(
			await screen.findByRole("button", { name: "Resume" }),
		).toBeDisabled();
		expect(screen.getByText(message)).toBeInTheDocument();
		fireEvent.click(button("Delete"));
		fireEvent.change(dialog().getByLabelText(/^Type Acme Ltd to confirm/), {
			target: { value: "Acme Ltd" },
		});
		fireEvent.submit(document.querySelector("form"));
		await screen.findByRole("button", { name: "Release the address" });
		expect(sent.map(([route]) => route)).toEqual([
			"POST /msp/workspaces/w1/suspend",
			"DELETE /msp/workspaces/w1",
		]);
	});

	it("the menu and the list stay while the server has workspaces", async () => {
		const { mock } = unlicensed({ entitlements: { has_workspaces: true } });
		openApp(mock, LIST);
		await screen.findByRole("region", { name: "Own workspaces" });
		expect(
			screen.getAllByRole("link").map((link) => link.getAttribute("href")),
		).toContain(LIST);
		expect(screen.queryByRole("button", { name: "Add client" })).toBeNull();
		expect(screen.queryByText(/needs a licence/)).toBeNull();
		expect(mock.calls).not.toContain("GET /msp/clients");
	});

	it("the users list does not get a client column for them", async () => {
		const { mock } = unlicensed({ entitlements: { has_workspaces: true } });
		openApp(mock, "/settings/users");
		await screen.findAllByText("morgan@provider.example");
		expect(screen.queryByRole("columnheader", { name: "Client" })).toBeNull();
		expect(mock.calls.filter((call) => /msp\/client/.test(call))).toEqual([]);
	});

	it.each([
		["there are none", []],
		["the server does not know them", null],
	])("asks for a licence when %s", async (_, workspaces) => {
		const { mock } = unlicensed({ workspaces });
		openApp(mock, PAGE);
		expect(await screen.findByText(/needs a licence/)).toBeInTheDocument();
	});
});

describe("too many database connections", () => {
	const over = { needed: 120, allowed: 100 };
	const text = "may open 120 database connections, but PostgreSQL allows 100";
	const open = async (options) => {
		openApp(createWorkspaceServer(options).mock, LIST);
		return within(
			await screen.findByRole("region", { name: "Own workspaces" }),
		);
	};

	it("shows the server's words", async () => {
		const message = `This server and its workspaces ${text}. From the server.`;
		const section = await open({
			server: { state: "full", message, room: 0, connections: over },
		});
		expect(section.getByText(message)).toBeInTheDocument();
	});

	it("warns too when the message is about something else", async () => {
		const section = await open({
			server: {
				state: "unlicensed",
				message: "Own workspaces need an active licence.",
				room: 0,
				connections: over,
			},
		});
		expect(section.getByText(new RegExp(text))).toBeInTheDocument();
		expect(section.queryByText(/need an active licence/)).toBeNull();
	});

	it.each([
		["there is room", { needed: 100, allowed: 100 }],
		["the server does not say", null],
	])("does not warn when %s", async (_, connections) => {
		const section = await open({
			server: { state: "full", message: "No room.", room: 0, connections },
		});
		expect(section.queryByText(/database connections|No room/)).toBeNull();
	});
});

describe("the first password", () => {
	const PASSWORD = "Renewed-Pass-3";
	const renew = async () => {
		const app = createWorkspaceServer();
		const view = openApp(app.mock, PAGE);
		fireEvent.click(
			await screen.findByRole("button", { name: "New first password" }),
		);
		fireEvent.click(
			dialog().getByRole("button", { name: "Make new password" }),
		);
		await screen.findByText(PASSWORD);
		return { ...app, ...view };
	};

	it("is shown with a warning and a copy button", async () => {
		await renew();
		expect(screen.getByRole("alert")).toHaveTextContent(
			"It is shown only this once",
		);
		await act(async () => {
			fireEvent.click(button("Copy password"));
		});
		expect(copyText).toHaveBeenCalledWith(PASSWORD);
		expect(button("Copied")).toBeInTheDocument();
	});

	it("is gone after leaving the page, and is kept nowhere", async () => {
		const { client } = await renew();
		const kept = () =>
			JSON.stringify([
				client
					.getQueryCache()
					.getAll()
					.map((query) => query.state.data),
				client
					.getMutationCache()
					.getAll()
					.map((mutation) => mutation.state),
				{ ...localStorage },
				{ ...sessionStorage },
				window.history.state,
				address(),
			]);
		await waitFor(() => expect(kept()).not.toContain(PASSWORD));
		fireEvent.click(screen.getByRole("link", { name: "Back to Clients" }));
		fireEvent.click(
			(await screen.findAllByRole("link", { name: "Acme Ltd" }))[0],
		);
		await screen.findByRole("heading", { level: 1, name: "Acme Ltd" });
		expect(screen.queryByText(PASSWORD)).toBeNull();
	});

	it("warns before a reload until it is copied", async () => {
		await renew();
		const leaves = () =>
			window.dispatchEvent(new Event("beforeunload", { cancelable: true }));
		expect(leaves()).toBe(false);
		await act(async () => {
			fireEvent.click(button("Copy password"));
		});
		expect(leaves()).toBe(true);
	});

	it("comes with a continued creation, once the workspace is ready", async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		const { mock, state } = createWorkspaceServer({
			workspaces: [
				creating(2, {}, { running: false, error: "It took too long." }),
			],
		});
		openApp(mock, PAGE);
		expect(await screen.findByText("It took too long.")).toBeInTheDocument();
		expect(screen.getByText(/stopped here/).closest("li")).toHaveTextContent(
			"Create the tables",
		);
		fireEvent.click(button("Continue creation"));
		expect(
			await screen.findByText(/Stay on this page: the first password/),
		).toBeInTheDocument();
		expect(pageText()).not.toContain("Second-Pass-2");
		state.workspaces = [workspace()];
		await act(async () => {
			await vi.advanceTimersByTimeAsync(3000);
		});
		expect(screen.getByText("Second-Pass-2")).toBeInTheDocument();
		const asked = mock.calls.length;
		await act(async () => {
			await vi.advanceTimersByTimeAsync(10 * 1000);
		});
		expect(
			mock.calls.slice(asked).filter((call) => call.includes("/workspaces")),
		).toEqual([]);
	});
});
describe("making an own workspace", () => {
	const NEW = "/settings/clients/workspaces/new";
	const PASSWORD = "First-Pass-1";
	const check = (over = {}) => ({
		id: "k1",
		address: "acme.example.com",
		state: "waiting",
		link: "https://acme.example.com/api/v1/msp/address-check/abc",
		problem: "connect",
		message: "This server could not open the address by itself.",
		expires_at: "2026-12-26T12:00:00Z",
		...over,
	});
	const passed = check({
		state: "passed",
		problem: null,
		message: "The address reaches this server.",
	});
	const ok = (data, status = 200) => ({ status, data });
	const setUp = (over = {}) =>
		createWorkspaceServer({
			workspaces: [],
			...over,
			writes: {
				"POST /msp/workspaces/address-checks": ok({ check: passed }),
				...over.writes,
			},
		});
	const type = (label, value) =>
		fireEvent.change(screen.getByLabelText(label), { target: { value } });
	const fill = () => {
		type(/^Name of the client/, " Acme Ltd ");
		type(/^First name/, "Ana");
		type(/^Last name/, "Reed");
		type(/^Username/, "ana");
		type(/^Email/, "ana@acme.example");
	};
	const checkAddress = async (name = "acme.example.com") => {
		type(/^Address/, name);
		fireEvent.click(button("Check address"));
		await screen.findByRole("button", { name: "Check again" });
	};
	const open = async (app) => {
		const view = openApp(app.mock, NEW);
		await screen.findByLabelText(/^Name of the client/);
		return view;
	};
	const create = () => fireEvent.click(button("Create workspace"));
	const seconds = (count) =>
		act(async () => {
			await vi.advanceTimersByTimeAsync(count * 1000);
		});

	it("goes from the Clients page to a ready workspace with its password", async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		const app = setUp();
		app.state.writes["POST /msp/workspaces"] = {
			get status() {
				app.state.workspaces = [creating(1)];
				return 202;
			},
			data: { workspace: creating(0), password: PASSWORD },
		};
		openApp(app.mock, LIST);
		await screen.findByText("No clients yet");
		await waitFor(() =>
			expect(app.mock.calls).toContain("GET /msp/workspaces"),
		);
		fireEvent.click(screen.getAllByRole("button", { name: "Add client" })[0]);
		fireEvent.click(dialog().getByRole("radio", { name: "Own workspace" }));
		fireEvent.click(dialog().getByRole("button", { name: "Continue" }));
		await screen.findByLabelText(/^Name of the client/);
		expect(address()).toBe(NEW);
		expect(
			screen.getByRole("heading", { level: 1, name: "New own workspace" }),
		).toBeInTheDocument();
		expect(
			screen.getByText("Room for 9 more on this database server."),
		).toBeInTheDocument();
		fill();
		await checkAddress();
		expect(
			screen.getByText("The address reaches this server."),
		).toBeInTheDocument();
		create();
		await waitFor(() => expect(address()).toBe(PAGE));
		expect(app.sent.at(-1)).toEqual([
			"POST /msp/workspaces",
			{
				name: "Acme Ltd",
				address: "acme.example.com",
				check_id: "k1",
				administrator: {
					first_name: "Ana",
					last_name: "Reed",
					username: "ana",
					email: "ana@acme.example",
				},
			},
		]);
		expect(await screen.findByText(/in progress/)).toBeInTheDocument();
		expect(pageText()).not.toContain(PASSWORD);
		app.state.workspaces = [workspace()];
		await seconds(3);
		expect(screen.getByText(PASSWORD)).toBeInTheDocument();
		expect(screen.getByText("https://acme.example.com")).toBeInTheDocument();
	});

	it.each([
		[
			"Northgate IT",
			"Northgate IT",
			{ licence: { customer: " Northgate IT " } },
		],
		["Your provider", "your provider", { licence: null }],
	])(
		"lists the terms to pass on in the name of %s, and opens the licence text",
		async (first, name, status) => {
			const app = setUp({
				writes: { "GET /license/status": { status: 200, data: status } },
			});
			await open(app);
			const terms = within(
				screen.getByRole("region", { name: "Tell your client" }),
			);
			expect(
				terms.getByText(
					"Your client does not see the terms for the paid features, so please tell your client about them.",
				),
			).toBeInTheDocument();
			await terms.findByText(new RegExp(`^${first} runs this server`));
			expect(
				terms.getAllByRole("listitem").map((li) => li.textContent),
			).toEqual([
				expect.stringMatching(/^About once a day, this server tells PatchMon/),
				"If CVE scanning is on, package names and versions are sent too.",
				`${first} runs this server and its database, so it can see and change everything in your workspace. Your agreement on data protection is with ${name}.`,
				`If ${name} suspends the workspace, you cannot sign in and your hosts are no longer patched from it. If ${name} deletes it, your data is gone. Ask for a copy first.`,
				`If ${name}'s licence ends, PRO features stop for your workspace too.`,
				`Your contract for this licence is with ${name}. Ask them for support.`,
			]);
			fireEvent.click(
				terms.getByRole("button", { name: "PatchMon Enterprise Licence" }),
			);
			const text = await screen.findByRole("dialog", {
				name: "PatchMon Enterprise Licence",
			});
			fireEvent.submit(text.querySelector("form"));
			expect(screen.queryByText("Enter the name of the client")).toBeNull();
			expect(app.sent).toEqual([]);
		},
	);

	it("goes straight to the form when client logins are not possible here", async () => {
		const app = setUp({ logins: "unsupported" });
		openApp(app.mock, LIST);
		await screen.findByText("No clients");
		fireEvent.click(
			(await screen.findAllByRole("button", { name: "Add client" }))[0],
		);
		await screen.findByLabelText(/^Name of the client/);
		expect(address()).toBe(NEW);
	});

	it("sends nothing until everything is filled in and the address is checked", async () => {
		const app = setUp();
		await open(app);
		create();
		for (const text of [
			"Enter the name of the client",
			"Check the address first, until it is green",
			"Enter a first name",
			"Enter a last name",
			"Enter a username",
		]) {
			expect(screen.getByText(text)).toBeInTheDocument();
		}
		expect(app.sent).toEqual([]);
		fill();
		type(/^Address/, "acme.example.com");
		create();
		expect(app.sent).toEqual([]);
	});

	it("asks for a new check when the address changes", async () => {
		const app = setUp();
		await open(app);
		fill();
		await checkAddress();
		type(/^Address/, "other.example.com");
		expect(screen.queryByText("The address reaches this server.")).toBeNull();
		create();
		expect(
			screen.getByText("Check the address first, until it is green"),
		).toBeInTheDocument();
		expect(app.sent).toHaveLength(1);
	});

	it("waits for the browser's own check, then turns green by itself", async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		const app = setUp({
			writes: {
				"POST /msp/workspaces/address-checks": ok({ check: check() }),
				"GET /msp/workspaces/address-checks/k1": ok({ check: check() }),
			},
		});
		await open(app);
		await checkAddress();
		expect(
			screen.getByText("This server could not open the address by itself."),
		).toBeInTheDocument();
		const link = screen.getByRole("link", { name: /Check from this browser/ });
		expect(link).toHaveAttribute("href", check().link);
		expect(link).toHaveAttribute("rel", "noopener noreferrer");
		app.state.writes["GET /msp/workspaces/address-checks/k1"] = ok({
			check: passed,
		});
		await seconds(3);
		expect(
			screen.getByText("The address reaches this server."),
		).toBeInTheDocument();
		const asked = app.mock.calls.length;
		await seconds(10);
		expect(
			app.mock.calls.slice(asked).filter((call) => call.includes("checks")),
		).toEqual([]);
	});

	it("shows one reason when an address is refused after an empty form", async () => {
		const app = setUp({
			writes: {
				"POST /msp/workspaces/address-checks": {
					status: 409,
					data: { code: "address_is_main", error: "This server uses it" },
				},
			},
		});
		await open(app);
		create();
		type(/^Address/, "main.example.com");
		fireEvent.click(button("Check address"));
		expect(await screen.findByText("This server uses it")).toBeInTheDocument();
		expect(screen.queryByText(/until it is green/)).toBeNull();
	});

	it("offers no link when the proxy has to be put right first", async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		const message =
			"The address reaches this server, but the proxy does not set its name itself.";
		const refused = ok({ check: check({ problem: "wrong_host", message }) });
		const app = setUp({
			writes: {
				"POST /msp/workspaces/address-checks": ok({ check: check() }),
				"GET /msp/workspaces/address-checks/k1": ok({ check: check() }),
			},
		});
		await open(app);
		await checkAddress();
		const link = () =>
			screen.queryByRole("link", { name: /Check from this browser/ });
		expect(link()).toBeInTheDocument();
		app.state.writes["GET /msp/workspaces/address-checks/k1"] = refused;
		await seconds(3);
		expect(screen.getByText(message)).toBeInTheDocument();
		expect(link()).toBeNull();
		expect(screen.queryByText(/turns green by itself/)).toBeNull();
		app.state.writes["POST /msp/workspaces/address-checks"] = ok({
			check: { ...passed, id: "k2" },
		});
		fireEvent.click(screen.getByRole("button", { name: "Check again" }));
		expect(
			await screen.findByText("The address reaches this server."),
		).toBeInTheDocument();
	});

	it("says when a check has ended, and stops asking", async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		const app = setUp({
			writes: {
				"POST /msp/workspaces/address-checks": ok({ check: check() }),
				"GET /msp/workspaces/address-checks/k1": {
					status: 404,
					data: {
						code: "check_not_found",
						error: "This check has ended. Start a new one.",
					},
				},
			},
		});
		await open(app);
		await checkAddress();
		await seconds(5);
		expect(
			screen.getByText("This check has ended. Start a new one."),
		).toBeInTheDocument();
		const asked = app.mock.calls.length;
		await seconds(20);
		expect(
			app.mock.calls.slice(asked).filter((call) => call.includes("checks")),
		).toEqual([]);
	});

	it.each([
		["name_in_use", "Another workspace has that name", /^Name of the client/],
		["check_missing", "Check the address first.", /^Address/],
	])(
		"shows the refusal %s at its field and keeps the form",
		async (code, error, label) => {
			const app = setUp({
				writes: {
					"POST /msp/workspaces": { status: 409, data: { code, error } },
				},
			});
			await open(app);
			fill();
			await checkAddress();
			create();
			await waitFor(() =>
				expect(screen.getByLabelText(label)).toHaveAccessibleDescription(error),
			);
			expect(screen.getByLabelText(/^Username/)).toHaveValue("ana");
			expect(address()).toBe(NEW);
		},
	);

	it.each([
		["invalid_administrator", 400, "Username may only contain letters"],
		["busy", 409, "Another workspace is being created or deleted."],
	])("shows the refusal %s", async (code, status, error) => {
		const app = setUp({
			writes: { "POST /msp/workspaces": { status, data: { code, error } } },
		});
		await open(app);
		fill();
		await checkAddress();
		create();
		expect(await screen.findByText(error)).toBeInTheDocument();
	});

	it("refuses an address the server refuses", async () => {
		const error = "This server itself uses that address";
		const app = setUp({
			writes: {
				"POST /msp/workspaces/address-checks": {
					status: 409,
					data: { code: "address_is_main", error },
				},
			},
		});
		await open(app);
		type(/^Address/, "main.example.com");
		fireEvent.click(button("Check address"));
		expect(await screen.findByText(error)).toBeInTheDocument();
	});

	it("cannot be sent while the server has no room", async () => {
		const message = "The database server has no room for another workspace.";
		const app = setUp({ server: { state: "full", message, room: 0 } });
		await open(app);
		expect(screen.getByText(message)).toBeInTheDocument();
		expect(button("Create workspace")).toBeDisabled();
	});

	it("is not there for staff who are no superadmin, or on a server without it", async () => {
		const looker = setUp({ canManage: false });
		const { unmount } = openApp(looker.mock, NEW);
		expect(
			await screen.findByText("Only a superadmin can create workspaces."),
		).toBeInTheDocument();
		unmount();
		openApp(setUp({ workspaces: null }).mock, NEW);
		await waitFor(() => expect(address()).toBe(LIST));
	});
});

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
		"Open again",
		"Suspend again",
		"Resume",
		"New first password",
		"Suspend",
		"Release the address",
		"Delete",
	].filter((name) => screen.queryByRole("button", { name }));
const dialog = () => within(document.querySelector('[role="dialog"]'));

beforeAll(() =>
	Promise.all([pageLoaders.MspClients(), pageLoaders.MspWorkspaces()]),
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

	it("says why an own workspace cannot be made here", async () => {
		const message = "Own workspaces are switched off on this server.";
		const { mock } = createWorkspaceServer({
			workspaces: [],
			server: { state: "off", message, room: 0 },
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
		["not reachable", workspace({ served: false }), ["Open again", "Suspend"]],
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

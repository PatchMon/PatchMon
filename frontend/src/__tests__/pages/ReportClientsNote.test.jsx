import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ReportClientsNote from "../../ee/msp/manage/ReportClientsNote";
import api from "../../utils/api";

const auth = vi.hoisted(() => ({ current: null }));
vi.mock("../../contexts/AuthContext", () => ({ useAuth: () => auth.current }));
vi.mock("../../ee/msp/workspaces/useInWorkspace", () => ({
	useInWorkspace: () => false,
}));

const signedIn = ({
	modules = { msp: "active" },
	hadClients,
	users = true,
} = {}) => ({
	entitlements: { modules, had_clients: hadClients },
	canViewUsers: () => users,
	canViewHosts: () => true,
	canManageUsers: () => true,
	canManageHosts: () => true,
});
const CLIENTS = [
	{ id: "a", name: "Alpha", host_groups: [{ id: "a1" }, { id: "a2" }] },
	{ id: "b", name: "Beta", host_groups: [{ id: "b1" }] },
];

let get;
beforeEach(() => {
	vi.restoreAllMocks();
	auth.current = signedIn();
	get = vi
		.spyOn(api, "get")
		.mockResolvedValue({ data: { clients: CLIENTS, conflicts: [] } });
});

const show = (groupIds, saved, groupsLoaded = true) => {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	render(
		<QueryClientProvider client={client}>
			<ReportClientsNote
				groupIds={groupIds}
				hostGroups={["a1", "a2", "b1", "x"].map((id) => ({ id }))}
				groupsLoaded={groupsLoaded}
				saved={saved}
			/>
		</QueryClientProvider>,
	);
	return client;
};
const loaded = (client) =>
	waitFor(() => expect(client.isFetching()).toBe(0)).then(() =>
		expect(get).toHaveBeenCalled(),
	);

describe("who a scheduled report shows", () => {
	it.each([
		["no group", [], "contains the hosts of every client"],
		["groups of two clients", ["a1", "b1"], "hosts of more than one client"],
		[
			"a client's and a staff group",
			["a1", "x"],
			"do not belong to the client",
		],
	])("warns on %s", async (_, groupIds, text) => {
		show(groupIds);
		expect(await screen.findByRole("status")).toHaveTextContent(text);
	});

	it.each([
		["groups of one client", ["a1", "a2"]],
		["a staff group", ["x"]],
		["a client's and a deleted group", ["a1", "gone"]],
	])("does not warn on %s", async (_, groupIds) => {
		await loaded(show(groupIds));
		expect(screen.queryByRole("status")).toBeNull();
	});

	it("does not warn on a server without clients", async () => {
		get.mockResolvedValue({ data: { clients: [], conflicts: [] } });
		await loaded(show([]));
		expect(screen.queryByRole("status")).toBeNull();
	});

	it("says that a report stopped because its group went to another client", async () => {
		show(["b1"], { client_id: "a", host_group_ids: ["b1"] });
		expect(await screen.findByRole("status")).toHaveTextContent(
			"no longer belong to the client it was saved for",
		);
	});

	it.each([
		[
			"still belong to its client",
			["a1"],
			{ client_id: "a", host_group_ids: ["a1"] },
		],
		[
			"still belong to its client, and one is deleted",
			["a1", "gone"],
			{ client_id: "a", host_group_ids: ["a1", "gone"] },
		],
		["were chosen anew", ["a1"], { client_id: "a", host_group_ids: ["b1"] }],
	])("says nothing when the groups %s", async (_, groupIds, saved) => {
		await loaded(show(groupIds, saved));
		expect(screen.queryByRole("status")).toBeNull();
	});

	it("does not say that a report stopped while the host groups are not known", async () => {
		await loaded(
			show(["gone"], { client_id: "a", host_group_ids: ["gone"] }, false),
		);
		expect(screen.queryByRole("status")).toBeNull();
	});

	it("asks to check the destinations when the report goes to another client", async () => {
		show(["b1"], { client_id: "a", host_group_ids: ["a1"] });
		expect(await screen.findByRole("status")).toHaveTextContent(
			"saved for another client",
		);
	});

	it("does not ask without the MSP module", () => {
		auth.current = signedIn({ modules: {} });
		show([]);
		expect(get).not.toHaveBeenCalled();
		expect(screen.queryByRole("status")).toBeNull();
	});

	it("says so when the clients cannot be read", async () => {
		get.mockRejectedValue(new Error("no"));
		show(["a1"]);
		expect(await screen.findByRole("status")).toHaveTextContent(
			"could not check",
		);
	});

	it("warns somebody who may not see the clients", () => {
		auth.current = signedIn({ hadClients: true, users: false });
		show([]);
		expect(screen.getByRole("status")).toHaveTextContent("every client");
		expect(get).not.toHaveBeenCalled();
	});
});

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
import { ToastProvider } from "../../contexts/ToastContext";
import {
	client,
	clientRow,
	fleet,
	member,
	ownServer,
	refuse,
	serve,
} from "./fleetServer";

const auth = vi.hoisted(() => ({ msp: "active" }));
const saveBlobResponse = vi.hoisted(() => vi.fn());
vi.mock("../../utils/saveBlob", () => ({ saveBlobResponse }));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		entitlements: { modules: { msp: auth.msp } },
		hasModule: () => true,
		hasPermission: (p) => p === "can_view_fleet",
		canViewUsers: () => false,
		canViewHosts: () => false,
		canManageSettings: () => false,
		canManageLicense: () => false,
	}),
}));

import Fleet from "../msp/fleet/Fleet";

const LIST = "GET /fleet/clients";
const TOTALS = "GET /fleet/client-totals";
const ONE = "GET /fleet/clients/c-1";
const ALL = "Clients on all servers";
const OPENED = "Clients on the server of Harbour Dental";

const open = () =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<ToastProvider>
					<ConfirmProvider>
						<Fleet />
					</ConfirmProvider>
				</ToastProvider>
			</MemoryRouter>
		</QueryClientProvider>,
	);
const lines = async (name) =>
	within(await screen.findByRole("table", { name }))
		.getAllByRole("row")
		.slice(1)
		.map((row) =>
			within(row)
				.getAllByRole("cell")
				.map((cell) => cell.textContent),
		);
const sharing = client("joined", { member: member({ client_count: 2 }) });
const quiet = client("joined", {
	id: "c-2",
	name: "Riverside Vets",
	member: member({ membership_id: "m-2" }),
});
const tableRow = (server, row, serverId = "c-1") => ({
	server_id: serverId,
	server,
	licence: "own",
	...row,
});
const PAGE = {
	rows: [
		tableRow("Harbour Dental", clientRow("Acme Bakery", 40)),
		tableRow("Riverside Vets", clientRow("Riverside Vets", 22), "c-2"),
		tableRow("patchmon.msp.example", clientRow("Coastline Cars", 9), null),
		tableRow("Harbour Dental", clientRow(null, 3)),
	],
	total: 4,
};
const toggle = async () =>
	(await screen.findAllByRole("button", { name: OPENED }))[0];

beforeEach(() => {
	auth.msp = "active";
	saveBlobResponse.mockReset();
});

describe("the clients on all servers", () => {
	it("lists them with their server, and a server that shares nothing as one line", async () => {
		const server = serve({ [LIST]: fleet([sharing, quiet]), [TOTALS]: PAGE });
		open();
		expect(await lines(ALL)).toEqual([
			["Acme Bakery", "Harbour Dental", "40", "41", "2", "1"],
			["All of its hosts", "Riverside Vets", "22", "23", "2", "1"],
			["Coastline Cars", "patchmon.msp.example", "9", "10", "2", "1"],
			["Not assigned to a client", "Harbour Dental", "3", "4", "2", "1"],
		]);
		expect(server.asked(TOTALS)).toEqual([
			{ search: "", offset: 0, limit: 50 },
		]);
	});

	it("searches and turns pages on the server", async () => {
		const server = serve({
			[LIST]: fleet([sharing]),
			[TOTALS]: (_, { search }) => ({
				rows: search === "none" ? [] : PAGE.rows,
				total: search === "none" ? 0 : 120,
			}),
		});
		open();
		fireEvent.click(await screen.findByRole("button", { name: "Next page" }));
		expect(await screen.findByText("51-100 of 120")).toBeInTheDocument();
		fireEvent.change(screen.getByLabelText("Search clients or servers"), {
			target: { value: " none " },
		});
		expect(
			await screen.findByText("No clients or servers match your search"),
		).toBeInTheDocument();
		expect(server.asked(TOTALS).slice(0, 2)).toEqual([
			{ search: "", offset: 0, limit: 50 },
			{ search: "", offset: 50, limit: 50 },
		]);
		expect(server.asked(TOTALS).at(-1)).toEqual({
			search: "none",
			offset: 0,
			limit: 50,
		});
	});

	it("goes back to the last page when the list has become shorter", async () => {
		let total = 120;
		serve({
			[LIST]: fleet([sharing]),
			[TOTALS]: (_, { offset }) => {
				if (offset > 0) total = 40;
				return { rows: offset < total ? PAGE.rows : [], total };
			},
		});
		open();
		fireEvent.click(await screen.findByRole("button", { name: "Next page" }));
		expect(await screen.findByText("40 results")).toBeInTheDocument();
		expect(await lines(ALL)).toHaveLength(4);
	});

	it("shows the home's own clients without any member", async () => {
		serve({
			[LIST]: fleet([], { own: ownServer([clientRow("Coastline Cars", 5)]) }),
			[TOTALS]: PAGE,
		});
		open();
		expect(await lines(ALL)).toHaveLength(4);
	});

	it.each([
		[
			"nobody shares them",
			fleet([quiet], { own: ownServer([clientRow(null, 5)]) }),
		],
		["the server does not know them", fleet([quiet], { own: undefined })],
	])("is not there when %s", async (_, answer) => {
		const server = serve({ [LIST]: answer });
		open();
		await screen.findByRole("table", { name: "Clients" });
		expect(screen.queryByRole("heading", { name: ALL })).toBeNull();
		expect(screen.queryByRole("button", { name: /^Clients on/ })).toBeNull();
		expect(server.count(TOTALS)).toBe(0);
	});

	it("can be loaded again after an error", async () => {
		let fail = true;
		serve({
			[LIST]: fleet([sharing]),
			[TOTALS]: () => (fail ? refuse(503, "unavailable") : PAGE),
		});
		open();
		const again = await screen.findByRole("button", { name: "Try again" });
		fail = false;
		fireEvent.click(again);
		expect(await lines(ALL)).toHaveLength(4);
	});
});

describe("the clients of one server", () => {
	const withRows = (rows) => ({
		client: { ...sharing, member: { ...sharing.member, clients: rows } },
	});

	it("opens and closes, with the hosts of nobody last", async () => {
		const server = serve({
			[LIST]: fleet([sharing, quiet]),
			[TOTALS]: PAGE,
			[ONE]: withRows([clientRow("Acme Bakery", 40), clientRow(null, 60)]),
		});
		open();
		expect(await toggle()).toHaveTextContent("2 clients");
		expect(await toggle()).toHaveAttribute("aria-expanded", "false");
		expect(server.count(ONE)).toBe(0);
		fireEvent.click(await toggle());
		expect((await screen.findAllByRole("table", { name: OPENED })).length).toBe(
			2,
		);
		const [table] = screen.getAllByRole("table", { name: OPENED });
		expect(
			within(table)
				.getAllByRole("row")
				.slice(1)
				.map((row) => within(row).getAllByRole("cell")[0].textContent),
		).toEqual(["Acme Bakery", "Not assigned to a client"]);
		expect(server.count(ONE)).toBe(1);
		fireEvent.click(await toggle());
		expect(screen.queryAllByRole("table", { name: OPENED })).toEqual([]);
	});

	it("shows many clients in pages", async () => {
		const many = Array.from({ length: 60 }, (_, i) =>
			clientRow(`Client ${i}`, 1),
		);
		serve({
			[LIST]: fleet([sharing]),
			[TOTALS]: { rows: [], total: 0 },
			[ONE]: withRows(many),
		});
		open();
		fireEvent.click(await toggle());
		expect((await screen.findAllByText("1-50 of 60")).length).toBeGreaterThan(
			0,
		);
		expect(screen.queryByText("Client 55")).toBeNull();
		fireEvent.click(screen.getAllByRole("button", { name: "Next page" })[0]);
		await waitFor(() =>
			expect(screen.getAllByText("Client 55").length).toBeGreaterThan(0),
		);
	});

	it("says so when the server has stopped sharing", async () => {
		serve({
			[LIST]: fleet([sharing]),
			[TOTALS]: PAGE,
			[ONE]: { client: quiet },
		});
		open();
		fireEvent.click(await toggle());
		expect(
			(await screen.findAllByText(/does not share totals per client now/))[0],
		).toBeInTheDocument();
	});
});

describe("the CSV file", () => {
	const CSV = "GET /fleet/clients.csv";
	const TEXT =
		"Hosts count for 30 days after they last reported, also when they were deleted. For a server with several clients the file shows that server's own numbers. The number we bill is at the top of this page.";
	const button = () => screen.findByRole("button", { name: "Download CSV" });

	it.each(["active", "read_only"])(
		"is saved with the name from the server, licence %s",
		async (msp) => {
			auth.msp = msp;
			const server = serve({
				[LIST]: fleet([quiet], { family: { hosts: 12 } }),
				[CSV]: "client,server",
			});
			open();
			expect(await screen.findByText(TEXT)).toBeInTheDocument();
			fireEvent.click(await button());
			await waitFor(() => expect(saveBlobResponse).toHaveBeenCalledTimes(1));
			expect(saveBlobResponse.mock.calls[0]).toEqual([
				expect.objectContaining({ data: "client,server" }),
				"patchmon-fleet.csv",
			]);
			expect(server.count(CSV)).toBe(1);
		},
	);

	it("does not point to a billed number that is not on the page", async () => {
		serve({ [LIST]: fleet([quiet], { family: { hosts: null } }) });
		open();
		expect(await screen.findByText(/own numbers\.$/)).toBeInTheDocument();
		expect(screen.queryByText(/The number we bill/)).toBeNull();
	});

	it("says when the file could not be made", async () => {
		serve({ [LIST]: fleet([quiet]), [CSV]: refuse(500, "x") });
		open();
		fireEvent.click(await button());
		expect(
			await screen.findByText("Could not make the file. Try again."),
		).toBeInTheDocument();
		expect(saveBlobResponse).not.toHaveBeenCalled();
		expect(await button()).toBeEnabled();
	});

	it.each([
		["nobody has joined", fleet([client("no_code")])],
		["the server cannot make one", fleet([quiet], { own: undefined })],
	])("is not offered when %s", async (_, answer) => {
		serve({ [LIST]: answer });
		open();
		await screen.findByRole("table", { name: "Clients" });
		expect(screen.queryByRole("button", { name: "Download CSV" })).toBeNull();
	});
});

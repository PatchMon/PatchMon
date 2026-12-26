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
	family,
	fleet,
	member,
	openCode,
	refuse,
	serve,
	unconfirmed,
} from "./fleetServer";

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		entitlements: { modules: { msp: "active" }, catalogue: [] },
		hasModule: () => true,
		hasPermission: (p) => p === "can_manage_fleet",
		canManageSettings: () => false,
		canManageLicense: () => false,
		canViewUsers: () => false,
		canViewHosts: () => false,
		canManageUsers: () => false,
		canManageHosts: () => false,
	}),
}));

import Fleet from "../msp/fleet/Fleet";

const LIST = "GET /fleet/clients";
const CREATE = "POST /fleet/clients";
const CODE = "POST /fleet/clients/c-1/code";
const OFF =
	"Licences for clients are switched off at the moment. Servers that already have one keep working.";

const open = (routes) => {
	const server = serve(routes);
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
	return server;
};
const click = (name, scope = screen) =>
	fireEvent.click(scope.getByRole("button", { name }));
const table = () => screen.findByRole("table", { name: "Clients" });
const row = async () => within(await table()).getAllByRole("row")[1];
const dialog = async () => within(await screen.findByRole("dialog"));

const licence = (state, over = {}) => ({
	state,
	reason: null,
	install_error: null,
	hosts: null,
	last_reported_at: null,
	...over,
});
const provided = (state, over = {}, owner = "none") =>
	client("ok", {
		provide_licence: true,
		reference: "0B7F8F0A",
		licence: licence(state, over),
		member: member({
			summary: {
				licence: {
					state: owner === "none" ? "unlicensed" : "active",
					owner,
				},
			},
		}),
	});
const issuedTo = (entry) => ({
	client: { ...entry, name: "Riverside Vets", code: openCode() },
	code: "pmjoin1_c2VjcmV0",
	expires_at: "2027-01-01T19:30:00Z",
});

const addForm = async () => {
	fireEvent.click(
		(await screen.findAllByRole("button", { name: "Add client" }))[0],
	);
	const question = await dialog();
	fireEvent.click(question.getByRole("radio", { name: "Own server" }));
	click("Continue", question);
	await screen.findByLabelText("Client name");
	return dialog();
};
const provideSwitch = (box) =>
	box.getByRole("switch", { name: "Provide the licence" });

beforeEach(() => {
	document.body.innerHTML = "";
});

describe("Provide the licence on Add client", () => {
	it("is on, says what it costs, and goes with the code", async () => {
		const server = open({
			[LIST]: fleet([]),
			[CREATE]: issuedTo(client("waiting", { provide_licence: true })),
		});
		const box = await addForm();
		expect(provideSwitch(box)).toBeChecked();
		expect(provideSwitch(box)).toHaveAccessibleDescription(
			"The licence goes on your account and its hosts go on your bill. For businesses and other organisations only, not home users.",
		);
		expect(box.queryByText(/share/i, { selector: "label" })).toBeNull();
		fireEvent.change(box.getByLabelText("Client name"), {
			target: { value: "Riverside Vets" },
		});
		click("Create join code", box);
		await screen.findByTestId("join-code");
		expect(server.sent(CREATE)).toEqual([
			{
				name: "Riverside Vets",
				confirms_itself: false,
				provide_licence: true,
			},
		]);
		expect(
			screen.getByText(/It then gets a licence from you/),
		).toBeInTheDocument();
	});

	it("warns that a code that confirms itself hands out a licence", async () => {
		open({ [LIST]: fleet([]) });
		const box = await addForm();
		const confirms = box.getByRole("switch", { name: "Code confirms itself" });
		expect(confirms).toHaveAccessibleDescription(
			/address behind Open, and gets a licence on your bill/,
		);
		fireEvent.click(provideSwitch(box));
		expect(confirms).not.toHaveAccessibleDescription(/licence/);
	});

	it.each([
		["unknown", "Checking whether licences can be provided..."],
		["switched_off", OFF],
		["offline_licence", /offline licence/],
		["no_msp_licence", /does not include licences for clients/],
		["licence_inactive", /is not active/],
		[
			"copy_suspected",
			"This server's licence seems to be in use on two servers, so new and ended licences for clients wait. On the right server, choose Connect my server in the portal, or enter the licence key again. That also shuts the copy out.",
		],
		[
			"server_copied",
			"This looks like a copy of another server, so it sends nothing about client licences. If you moved PatchMon here, choose Connect my server in the portal, or enter your licence key again under Licence.",
		],
	])("is off and locked on %s, with the reason", async (notice, text) => {
		const server = open({
			[LIST]: fleet([], { family: family({ notice }) }),
			[CREATE]: issuedTo(client("waiting")),
		});
		const box = await addForm();
		expect(provideSwitch(box)).not.toBeChecked();
		expect(provideSwitch(box)).toBeDisabled();
		expect(provideSwitch(box)).toHaveAccessibleDescription(text);
		fireEvent.change(box.getByLabelText("Client name"), {
			target: { value: "Riverside Vets" },
		});
		click("Create join code", box);
		await screen.findByTestId("join-code");
		expect(server.sent(CREATE)[0].provide_licence).toBe(false);
		expect(screen.queryByText(/gets a licence from you/)).toBeNull();
	});

	it("is not offered, nor sent, by a server that cannot provide licences", async () => {
		const server = open({
			[LIST]: fleet([], { family: undefined }),
			[CREATE]: issuedTo(client("waiting")),
		});
		const box = await addForm();
		expect(
			box.queryByRole("switch", { name: "Provide the licence" }),
		).toBeNull();
		fireEvent.change(box.getByLabelText("Client name"), {
			target: { value: "Riverside Vets" },
		});
		click("Create join code", box);
		await screen.findByTestId("join-code");
		expect(server.sent(CREATE)).toEqual([
			{ name: "Riverside Vets", confirms_itself: false },
		]);
	});

	it("stays possible while the portal does not answer", async () => {
		open({ [LIST]: fleet([], { family: family({ notice: "unreachable" }) }) });
		expect(provideSwitch(await addForm())).toBeEnabled();
	});
});

describe("a licence that is refused at the last moment", () => {
	const CHECKING = "Checking whether licences can be provided...";
	const NOTICES = {
		offline_licence: /^This server has an offline licence\./,
		no_msp_licence: /^This server's licence does not include licences/,
		licence_inactive: /^This server's licence is not active/,
		copy_suspected: /^This server's licence seems to be in use on two servers/,
		server_copied: /^This looks like a copy of another server/,
	};
	const ROWS = [
		["licences_unknown", "unknown", CHECKING],
		["licences_switched_off", "switched_off", OFF],
		...Object.entries(NOTICES).map(([notice, text]) => [
			"licences_unavailable",
			notice,
			text,
		]),
	];

	it.each(ROWS)(
		"%s with %s: same words, then a code without one",
		async (code, notice, text) => {
			let now = null;
			let answer = refuse(409, code);
			const entry = client("left", { provide_licence: true });
			const server = open({
				[LIST]: () => fleet([entry], { family: family({ notice: now }) }),
				[CODE]: () => answer,
			});
			click(/^New code/, within(await row()));
			const box = await dialog();
			now = notice;
			click("Create join code", box);
			const alert = await box.findByRole("alert");
			await waitFor(() => expect(alert).toHaveTextContent(text));
			expect(alert).toHaveTextContent(
				"You can create the code without a licence.",
			);
			await waitFor(() => expect(provideSwitch(box)).toBeDisabled());
			answer = issuedTo(entry);
			click("Create join code", box);
			await screen.findByTestId("join-code");
			expect(server.sent(CODE).map((sent) => sent.provide_licence)).toEqual([
				true,
				false,
			]);
		},
	);

	it("explains it on Add client too, also before the notice is known", async () => {
		open({
			[LIST]: fleet([]),
			[CREATE]: refuse(409, "licences_unavailable"),
		});
		const box = await addForm();
		fireEvent.change(box.getByLabelText("Client name"), {
			target: { value: "Riverside Vets" },
		});
		click("Create join code", box);
		expect(await box.findByRole("alert")).toHaveTextContent(
			"This server cannot provide licences for clients at the moment. You can create the code without a licence.",
		);
	});
});

describe("while the home does not know yet", () => {
	it("asks again soon, and an open form follows the answer", async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		try {
			let notice = "unknown";
			const server = open({
				[LIST]: () => fleet([], { family: family({ notice }) }),
			});
			const box = await addForm();
			expect(provideSwitch(box)).toBeDisabled();
			const asked = server.count(LIST);
			notice = null;
			await vi.advanceTimersByTimeAsync(5100);
			expect(server.count(LIST)).toBe(asked + 1);
			await waitFor(() => expect(provideSwitch(box)).toBeEnabled());
			expect(provideSwitch(box)).toBeChecked();
			await vi.advanceTimersByTimeAsync(5100);
			expect(server.count(LIST)).toBe(asked + 1);
		} finally {
			vi.useRealTimers();
		}
	});

	it("slows down when no answer comes", async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		try {
			const server = open({
				[LIST]: fleet([], { family: family({ notice: "unknown" }) }),
			});
			await screen.findByText("No clients yet");
			await vi.advanceTimersByTimeAsync(120_000);
			expect(server.count(LIST)).toBeGreaterThan(8);
			expect(server.count(LIST)).toBeLessThan(18);
		} finally {
			vi.useRealTimers();
		}
	});
});

describe("Provide the licence on New code", () => {
	it.each([true, false])("starts as the client has it: %s", async (now) => {
		const entry = client("left", { provide_licence: now });
		const server = open({ [LIST]: fleet([entry]), [CODE]: issuedTo(entry) });
		click(/^New code/, within(await row()));
		const box = await dialog();
		expect(provideSwitch(box).getAttribute("aria-checked")).toBe(String(now));
		fireEvent.click(provideSwitch(box));
		click("Create join code", box);
		await waitFor(() =>
			expect(server.sent(CODE)).toEqual([
				{ confirms_itself: false, provide_licence: !now },
			]),
		);
	});

	it("says that the licence of the current server ends", async () => {
		open({
			[LIST]: fleet([
				{ ...provided("issued", {}, "provided"), status: "not_answering" },
			]),
		});
		click(/^New code/, within(await row()));
		expect(
			(await dialog()).getByText(/Its licence from you ends then as well/),
		).toBeInTheDocument();
	});
});

describe("the licence of each client", () => {
	it.each([
		["queued", {}, "none", "Licence: On its way"],
		["waiting", {}, "none", "Licence: On its way"],
		[
			"waiting",
			{ reason: "overdue" },
			"none",
			"Licence: Waiting: your account has an unpaid invoice.",
		],
		[
			"waiting",
			{ reason: "review" },
			"none",
			"Licence: Waiting for PatchMon to approve this licence.",
		],
		["waiting", { reason: "constructor" }, "none", "Licence: On its way"],
		["issued", {}, "none", "Licence: On its way"],
		["issued", {}, "unknown", "Licence: Uses its own licence, or was moved"],
		[
			"waiting",
			{ reason: "review" },
			"unknown",
			"Licence: Waiting for PatchMon to approve this licence.",
		],
		[
			"issued",
			{ install_error: "claim_refused" },
			"none",
			"Licence: This client's server could not install the licence. Contact us.",
		],
		[
			"issued",
			{ install_error: "upgrade_required" },
			"none",
			"Licence: This client has to update PatchMon before it can use the licence.",
		],
		[
			"queued",
			{ install_error: "online_disabled" },
			"none",
			"Licence: Online licences are switched off on this client's server.",
		],
		[
			"issued",
			{ install_error: "clock_wrong" },
			"none",
			"Licence: The clock of this client's server is wrong. It has to be corrected first.",
		],
		[
			"issued",
			{ install_error: "licence_service_unreachable" },
			"none",
			"Licence: This client's server cannot reach the PatchMon licence service. It tries again by itself.",
		],
		["issued", { install_error: "constructor" }, "none", "Licence: On its way"],
		["queued", { install_error: "new_word" }, "none", "Licence: On its way"],
		[
			"queued",
			{ reason: "mismatch", install_error: "clock_wrong" },
			"none",
			"Licence: This server changed since it joined. Make a new code for this client.",
		],
		[
			"issued",
			{ reason: "suspended", install_error: "clock_wrong" },
			"none",
			"Licence: Paused by PatchMon. Contact us.",
		],
		[
			"ended",
			{ install_error: "clock_wrong" },
			"none",
			"Licence: This client's licence has ended. Make a new code to provide one again.",
		],
		[
			"waiting",
			{ reason: "overdue", install_error: "online_disabled" },
			"none",
			"Licence: Waiting: your account has an unpaid invoice.",
		],
		["issued", {}, "provided", "Licence: Provided by you"],
		[
			"issued",
			{ reason: "suspended" },
			"provided",
			"Licence: Paused by PatchMon. Contact us.",
		],
		[
			"queued",
			{ reason: "mismatch" },
			"none",
			"Licence: This server changed since it joined. Make a new code for this client.",
		],
		[
			"ended",
			{},
			"none",
			"Licence: This client's licence has ended. Make a new code to provide one again.",
		],
		["ended", {}, "own", "Licence: Client's own"],
		[
			"ended",
			{ reason: "cloud" },
			"none",
			"Licence: This is a PatchMon Cloud workspace. It can't use a licence from you.",
		],
	])("%s %o, reported as %s", async (state, over, owner, text) => {
		open({ [LIST]: fleet([provided(state, over, owner)]) });
		const cells = within(await row()).getAllByRole("cell");
		expect(cells[5].textContent.endsWith(text)).toBe(true);
	});

	it.each([
		["claim_refused", true],
		["licence_service_unreachable", false],
		["upgrade_required", true],
		["online_disabled", true],
		["clock_wrong", true],
	])("marks %s as something to act on: %s", async (word, marked) => {
		open({ [LIST]: fleet([provided("issued", { install_error: word })]) });
		const cell = within(await row()).getAllByRole("cell")[5];
		expect(cell.querySelector(".text-warning-700") !== null).toBe(marked);
	});

	it("shows the reference and the hosts on the MSP's licence", async () => {
		open({
			[LIST]: fleet([provided("issued", { hosts: 23 }, "provided")]),
		});
		const shown = await row();
		expect(shown).toHaveTextContent("Reference 0B7F8F0A");
		expect(within(shown).getAllByRole("cell")[2]).toHaveTextContent(
			"2224 in 30 days23 on your licence",
		);
	});

	it("leaves both out for a client that gets no licence", async () => {
		open({
			[LIST]: fleet([
				client("ok", { reference: "0B7F8F0A", member: member() }),
			]),
		});
		const shown = await row();
		expect(shown).not.toHaveTextContent("Reference");
		expect(shown).not.toHaveTextContent("on your licence");
	});

	it("says that an open code brings a licence", async () => {
		open({
			[LIST]: fleet([
				client("waiting", { provide_licence: true, code: openCode() }),
			]),
		});
		expect(await row()).toHaveTextContent(/Code ends .*, with a licence/);
	});

	it("says what Confirm does to the bill, but not for a new address", async () => {
		open({
			[LIST]: fleet([
				client("confirm", { provide_licence: true, member: unconfirmed() }),
				client("address_changed", {
					id: "c-2",
					name: "Moved",
					provide_licence: true,
					member: member({ new_address: "https://moved.example" }),
				}),
			]),
		});
		await table();
		click(/^Confirm: Harbour Dental/, within(await table()));
		const box = await dialog();
		expect(box.getByText(/its hosts go on your bill/)).toBeInTheDocument();
		click("Cancel", box);
		click(/^Confirm: Moved/, within(await table()));
		expect((await dialog()).queryByText(/on your bill/)).toBeNull();
	});

	it("says that Remove ends the licence it provides, and only that one", async () => {
		open({
			[LIST]: fleet([
				provided("issued", {}, "provided"),
				client("ok", { id: "c-2", name: "Own", member: member() }),
			]),
		});
		click(/^Remove: Harbour Dental/, within(await table()));
		let box = await dialog();
		const text = box.getByText(/it stops reporting to you/);
		expect(text).toHaveTextContent(
			"The client keeps its own PatchMon and hosts.",
		);
		expect(text).toHaveTextContent("PRO features stop within 37 days.");
		click("Cancel", box);
		click(/^Remove: Own/, within(await table()));
		box = await dialog();
		expect(box.getByText(/it stops reporting to you/)).toHaveTextContent(
			"The client keeps its own PatchMon, hosts and licence.",
		);
		expect(box.queryByText(/37 days/)).toBeNull();
	});
});

describe("the family total", () => {
	const pill = (title) => screen.getAllByTitle(title)[0];
	const TOTAL = {
		read_at: "2026-12-28T10:00:00Z",
		hosts: 130,
		home_hosts: 12,
		min_hosts: 50,
		billed_hosts: 130,
		pool: 200,
	};
	const show = async (over) => {
		open({
			[LIST]: fleet([provided("issued", {}, "provided")], {
				family: family(over),
			}),
		});
		await table();
	};

	it("shows the number of the licence, where it comes from and how hosts count", async () => {
		await show(TOTAL);
		expect(pill("Hosts on your licence, of 200")).toHaveTextContent(
			"130of 200",
		);
		expect(screen.queryByTitle("Hosts, 30 days")).toBeNull();
		const text = screen.getByText(/Hosts on your licence: 12 on this server/);
		expect(text).toHaveTextContent(
			"118 on servers that you provide a licence for",
		);
		expect(text).toHaveTextContent(
			"A host counts for 30 days after its last report. A host moved to another server can count twice in that time, and a deleted one can count for up to 30 more days.",
		);
		expect(text).toHaveTextContent(/Total read/);
		expect(text).not.toHaveTextContent("minimum");
		expect(screen.queryByText(/Nothing is switched off/)).toBeNull();
	});

	it("names the minimum when it is higher", async () => {
		await show({ ...TOTAL, hosts: 30, billed_hosts: 50 });
		expect(screen.getByText(/Your minimum is 50 hosts/)).toBeInTheDocument();
	});

	it("says so when the fleet is over its pool", async () => {
		await show({ ...TOTAL, hosts: 230, billed_hosts: 230 });
		expect(
			screen.getByText(
				"You use 230 of 200 hosts. Nothing is switched off. Talk to us about more.",
			),
		).toBeInTheDocument();
	});

	it("has no limit to be over without a pool", async () => {
		await show({ ...TOTAL, hosts: 9000, pool: null });
		expect(pill("Hosts on your licence")).toHaveTextContent("9000");
		expect(screen.queryByText(/Nothing is switched off/)).toBeNull();
	});

	it("shows the members' own count until there is a total", async () => {
		await show({});
		expect(pill("Hosts, 30 days")).toHaveTextContent("140");
	});

	it("shows a notice only where a client gets a licence", async () => {
		await show({ ...TOTAL, notice: "switched_off" });
		expect(screen.getByText(OFF)).toBeInTheDocument();
	});

	it("does not put the check itself on the page", async () => {
		await show({ ...TOTAL, notice: "unknown" });
		expect(screen.queryByText(/Checking whether/)).toBeNull();
	});

	it("keeps the notice off the page when no client gets a licence", async () => {
		open({
			[LIST]: fleet([client("ok", { member: member() })], {
				family: family({ notice: "switched_off" }),
			}),
		});
		await table();
		expect(screen.queryByText(OFF)).toBeNull();
	});
});

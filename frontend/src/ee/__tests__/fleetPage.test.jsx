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
	fleet,
	LICENCE_ENDED,
	member,
	openCode,
	refuse,
	serve,
	unconfirmed,
} from "./fleetServer";

const auth = vi.hoisted(() => ({
	permissions: [],
	msp: "active",
	need: undefined,
}));
const copyText = vi.hoisted(() => vi.fn());

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => {
		const has = (p) => auth.permissions.includes(p);
		return {
			entitlements: {
				modules: { msp: auth.msp },
				own_workspaces_need: auth.need,
				catalogue: [{ key: "msp", label: "Fleet" }],
			},
			hasModule: () => ["active", "read_only"].includes(auth.msp),
			hasPermission: has,
			canViewUsers: () => has("can_view_users"),
			canViewHosts: () => has("can_view_hosts"),
			canManageUsers: () => has("can_manage_users"),
			canManageHosts: () => has("can_manage_hosts"),
			canManageSettings: () => has("can_manage_settings"),
			canManageLicense: () => has("can_manage_license"),
		};
	},
}));
vi.mock("../../utils/clipboard", () => ({ copyText }));

import Fleet from "../msp/fleet/Fleet";

const LIST = "GET /fleet/clients";
const CODE = "pmjoin1_c2VjcmV0LXNlY3JldC1zZWNyZXQ";

let queryClient;
const open = () => {
	queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={queryClient}>
			<MemoryRouter>
				<ToastProvider>
					<ConfirmProvider>
						<Fleet />
					</ConfirmProvider>
				</ToastProvider>
			</MemoryRouter>
		</QueryClientProvider>,
	);
};
const table = () => screen.findByRole("table", { name: "Clients" });
const firstRow = async () => within(await table()).getAllByRole("row")[1];
const click = (name, scope = screen) =>
	fireEvent.click(scope.getByRole("button", { name }));
const dialog = () => screen.findByRole("dialog");
const chooseOwnServer = async () => {
	click("Add client");
	const question = within(await dialog());
	fireEvent.click(question.getByRole("radio", { name: "Own server" }));
	click("Continue", question);
	await screen.findByLabelText("Client name");
	return within(await dialog());
};
const rowButtons = (row) =>
	within(row)
		.queryAllByRole("button")
		.map((b) => b.textContent)
		.filter(Boolean);

beforeEach(() => {
	auth.permissions = ["can_manage_fleet"];
	auth.msp = "active";
	auth.need = undefined;
	copyText.mockReset().mockResolvedValue(true);
});

describe("own workspaces that the licence includes but that are off", () => {
	it.each([
		["restart", /^Restart this server once/, "docker compose restart server"],
		[
			"licence_ended",
			/off because your licence has ended\.$/,
			"docker compose restart server",
		],
		[
			"clock",
			/off because the clock of this server is wrong\.$/,
			"docker compose restart server",
		],
		[
			"cors_origin",
			/CORS_ORIGIN is \*\.$/,
			"docker compose up -d --force-recreate server",
		],
	])(
		"%s: says what to do, and how to leave them off",
		async (need, title, command) => {
			auth.need = need;
			serve({ [LIST]: fleet([]) });
			open();
			expect(await screen.findByText(title)).toBeInTheDocument();
			expect(screen.getByText(command)).toBeInTheDocument();
			expect(
				screen.getByText("MSP_WORKSPACES_ENABLED=false"),
			).toBeInTheDocument();
		},
	);

	it("says nothing otherwise", async () => {
		serve({ [LIST]: fleet([]) });
		open();
		await screen.findByText("No clients yet");
		expect(document.body).not.toHaveTextContent(/own workspaces/i);
	});
});

const STATUSES = [
	[
		"confirm",
		{ member: unconfirmed() },
		"Waiting for you",
		["Confirm", "Not ours"],
		false,
	],
	[
		"address_changed",
		{ member: member({ new_address: "https://new.example" }) },
		"Address changed",
		["Confirm", "Remove"],
		true,
	],
	[
		"paused",
		{
			member: member({
				paused: { at: "2026-12-25T19:50:00Z", ip: "198.51.100.9" },
			}),
		},
		"Paused",
		["Resume", "New code", "Remove"],
		true,
	],
	[
		"not_answering",
		{ member: member({ answering: false }) },
		"Not answering",
		["New code", "Remove"],
		true,
	],
	["ok", { member: member() }, "OK", ["Remove"], true],
	[
		"waiting",
		{ code: openCode() },
		"Waiting to join",
		["Cancel code", "Remove"],
		false,
	],
	["code_expired", {}, "Code expired", ["New code", "Remove"], false],
	["no_code", {}, "No code", ["New code", "Remove"], false],
	[
		"left",
		{ ended: { at: "2026-12-25T19:50:00Z", reason: "left" } },
		"Left",
		["New code", "Remove"],
		false,
	],
	[
		"not_ours",
		{ ended: { at: "2026-12-25T19:50:00Z", reason: "not_ours" } },
		"Not ours",
		["New code", "Remove"],
		false,
	],
	["something_new", {}, "Something new", ["Remove"], false],
];

const NEEDS_LICENCE = ["Confirm", "Resume", "New code"];

describe("each status", () => {
	it.each(STATUSES)(
		"%s shows its words and buttons",
		async (status, over, label, buttons, canOpen) => {
			serve({ [LIST]: fleet([client(status, over)]) });
			open();
			const row = await firstRow();
			expect(within(row).getAllByText(label)[0]).toBeInTheDocument();
			expect(rowButtons(row)).toEqual(buttons);
			expect(within(row).queryAllByRole("link")).toHaveLength(canOpen ? 1 : 0);
		},
	);

	it.each(STATUSES)(
		"%s has no buttons for somebody who can only view",
		async (status, over, _label, _buttons, canOpen) => {
			auth.permissions = ["can_view_fleet"];
			serve({ [LIST]: fleet([client(status, over)]) });
			open();
			const row = await firstRow();
			expect(rowButtons(row)).toEqual([]);
			expect(within(row).queryByRole("button", { name: /^Rename/ })).toBeNull();
			expect(within(row).queryAllByRole("link")).toHaveLength(canOpen ? 1 : 0);
			expect(screen.queryByRole("button", { name: "Add client" })).toBeNull();
		},
	);

	it.each(STATUSES)(
		"%s keeps only what works after the licence ended",
		async (status, over, _label, buttons) => {
			auth.msp = "read_only";
			serve({ [LIST]: fleet([client(status, over)]) });
			open();
			const row = await firstRow();
			expect(rowButtons(row)).toEqual(
				buttons.filter((b) => !NEEDS_LICENCE.includes(b)),
			);
			expect(within(row).queryByRole("button", { name: /^Rename/ })).toBeNull();
			expect(screen.getByText(/Your licence has ended/)).toBeInTheDocument();
			expect(screen.queryByRole("button", { name: "Add client" })).toBeNull();
		},
	);
});

describe("an open code next to a current member", () => {
	const KEY = "DELETE /fleet/clients/c-1/code";

	it.each(
		STATUSES.filter(([status]) => status !== "waiting").map(
			([status, over, , buttons]) => [status, over, buttons],
		),
	)("%s offers Cancel code, before Remove", async (status, over, buttons) => {
		serve({ [LIST]: fleet([client(status, { ...over, code: openCode() })]) });
		open();
		const shown = rowButtons(await firstRow());
		expect([...shown].sort()).toEqual([...buttons, "Cancel code"].sort());
		if (buttons.includes("Remove")) expect(shown.at(-1)).toBe("Remove");
	});

	it("still works after the licence ended", async () => {
		auth.msp = "read_only";
		serve({
			[LIST]: fleet([client("ok", { member: member(), code: openCode() })]),
		});
		open();
		expect(rowButtons(await firstRow())).toEqual(["Cancel code", "Remove"]);
	});

	it("says that the current server stays, then cancels", async () => {
		const server = serve({
			[LIST]: fleet([client("ok", { member: member(), code: openCode() })]),
			[KEY]: { client: client("ok", { member: member() }) },
		});
		open();
		click(/^Cancel code/, within(await firstRow()));
		const box = within(await dialog());
		expect(
			box.getByText(/The server that is in your fleet now stays/),
		).toBeInTheDocument();
		click("Cancel code", box);
		await waitFor(() => expect(server.count(KEY)).toBe(1));
	});
});

describe("the list", () => {
	it("shows the counts, sorts by name and explains the 30-day count", async () => {
		serve({
			[LIST]: fleet([
				client("paused", { id: "z", name: "Zebra", member: member() }),
				client("ok", { id: "a", name: "Acme", member: member() }),
			]),
		});
		open();
		const rows = within(await table()).getAllByRole("row");
		expect(rows[1]).toHaveTextContent("Acme");
		expect(rows[2]).toHaveTextContent("Zebra");
		const cells = within(rows[1])
			.getAllByRole("cell")
			.map((cell) => cell.textContent);
		expect(cells.slice(2, 5)).toEqual(["2224 in 30 days", "3", "17 packages"]);
		expect(cells[5]).toContain("Version: 2.2.0Licence: Client's own");
		expect(
			screen.getByText(
				/A host counts for 30 days after its last report\. A host moved to another server can count twice in that time, and a deleted one can count for up to 30 more days\./,
			),
		).toBeInTheDocument();
		fireEvent.focus(
			within(await table()).getByRole("button", {
				name: "About hosts in the last 30 days",
			}),
		);
		expect(screen.getByRole("tooltip")).toHaveTextContent(
			"A host counts for 30 days after its last report.",
		);
	});

	it.each([
		[{ state: "active", owner: "own" }, "Client's own"],
		[{ state: "grace", owner: "own" }, "Client's own, in its grace period"],
		[{ state: "read_only", owner: "own" }, "Client's own, read-only"],
		[{ state: "invalid", owner: "own" }, "Client's own, not valid"],
		[{ state: "unlicensed", owner: "none" }, "None"],
		[{ state: "active", owner: "provided" }, "Provided by you"],
		[
			{ state: "grace", owner: "provided" },
			"Provided by you, in its grace period",
		],
		[{ state: "unknown", owner: "unknown" }, "Unknown"],
		[{ state: "active", owner: "constructor" }, "Unknown"],
		[{ state: "unknown", owner: "own" }, "Client's own, state not known"],
		[{ state: "constructor", owner: "own" }, "Client's own, state not known"],
	])("shows licence %o as %s", async (licence, text) => {
		serve({
			[LIST]: fleet([
				client("ok", { member: member({ summary: { licence } }) }),
			]),
		});
		open();
		const cells = within(await firstRow()).getAllByRole("cell");
		expect(cells[5]).toHaveTextContent(new RegExp(`Licence: ${text}$`));
	});

	it.each([
		["198.51.100.9", "Reports came from 203.0.113.20 and 198.51.100.9."],
		["203.0.113.20", "Both reports came from 203.0.113.20."],
	])(
		"names both sides of a pause and accuses neither, %s",
		async (ip, text) => {
			serve({
				[LIST]: fleet([
					client("paused", {
						member: member({ paused: { at: "2026-12-25T19:50:00Z", ip } }),
					}),
				]),
			});
			open();
			const row = await firstRow();
			expect(row).toHaveTextContent(text);
			expect(row).not.toHaveTextContent(/other server|copy at|intruder/i);
			fireEvent.focus(
				within(row).getByRole("button", { name: 'About the status "Paused"' }),
			);
			expect(screen.getByRole("tooltip")).toHaveTextContent(
				/One of them may be a copy, a restored backup or an attacker\..*make a new code for the right one/,
			);
		},
	);

	it("marks a repeated server, a code that confirmed itself and an open rejoin code", async () => {
		serve({
			[LIST]: fleet([
				client("ok", {
					code: openCode({ confirms_itself: true }),
					member: member({ same_server: true, confirmed_by_code: true }),
				}),
			]),
		});
		open();
		const row = await firstRow();
		expect(row).toHaveTextContent("Same server as another client");
		expect(row).toHaveTextContent("Confirmed by its code");
		expect(row).toHaveTextContent(/New code ends .*, confirms itself/);
	});

	it("opens the confirmed address in a new tab, never the new one", async () => {
		serve({
			[LIST]: fleet([
				client("address_changed", {
					member: member({ new_address: "https://elsewhere.example" }),
				}),
			]),
		});
		const { container } = open();
		await table();
		const links = [...container.querySelectorAll("a[target]")];
		expect(links.length).toBeGreaterThan(0);
		for (const link of links) {
			expect(link).toHaveAttribute(
				"href",
				"https://patchmon.harbour-dental.example",
			);
			expect(link).toHaveAttribute("target", "_blank");
			expect(link).toHaveAttribute("rel", "noopener noreferrer");
		}
	});

	it.each([
		"javascript:alert(1)",
		"http://plain.example",
		"https://user:pass@evil.example",
		'"><img src=x onerror=alert(1)>',
	])("shows the address %s as text and never as a link", async (address) => {
		serve({
			[LIST]: fleet([
				client("ok", {
					name: "<b>Bold</b><script>alert(1)</script>",
					member: member({
						address,
						summary: { version: "<img src=x onerror=alert(1)>" },
					}),
				}),
			]),
		});
		const { container } = open();
		const row = await firstRow();
		expect(row).toHaveTextContent(address);
		expect(row).toHaveTextContent("<b>Bold</b><script>alert(1)</script>");
		expect(row).toHaveTextContent("<img src=x onerror=alert(1)>");
		expect(container.querySelector("a, img, script, b")).toBeNull();
	});

	it("shows an empty fleet with Add client", async () => {
		serve({ [LIST]: fleet([]) });
		open();
		expect(await screen.findByText("No clients yet")).toBeInTheDocument();
		expect(
			screen.getAllByRole("button", { name: "Add client" }).length,
		).toBeGreaterThan(0);
	});

	it.each([
		["https://patchmon.example-msp.example", "not listed in CORS_ORIGIN"],
		[
			null,
			"This server's URL in Settings is missing, or it does not start with https://.",
		],
	])("explains why a code cannot carry %s", async (address, text) => {
		auth.permissions = ["can_manage_fleet", "can_manage_settings"];
		serve({
			[LIST]: fleet([client("no_code")], {
				home: { address, usable: false },
			}),
		});
		open();
		const row = await firstRow();
		expect(
			screen.getByText(/You cannot make join codes yet/),
		).toHaveTextContent(text);
		expect(
			screen.getByRole("link", { name: "Change the server URL" }),
		).toHaveAttribute("href", "/settings/server-url");
		expect(
			within(row).getByRole("button", { name: /^New code/ }),
		).toBeDisabled();
		expect(within(row).getByRole("button", { name: /^Remove/ })).toBeEnabled();
	});

	it("needs the module", async () => {
		auth.msp = "absent";
		const server = serve({});
		open();
		expect(
			await screen.findByText("This needs a licence that includes Fleet."),
		).toBeInTheDocument();
		expect(server.count(LIST)).toBe(0);
	});

	it("says so when this server cannot have a fleet", async () => {
		serve({ [LIST]: refuse(404, "fleet_unavailable") });
		open();
		expect(
			await screen.findByText("Fleet is not available on this server."),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
	});

	it.each([
		[refuse(503, "unavailable"), "The database is not answering"],
		[
			refuse(429, "rate_limited", {}, { "retry-after": "120" }),
			"Try again in 2 minutes",
		],
		[refuse(403), "You do not have permission to do this."],
		[refuse(500), "Could not load your fleet."],
	])("shows a load error and loads again on request", async (answer, text) => {
		let next = answer;
		serve({ [LIST]: () => next });
		open();
		expect(await screen.findByRole("alert")).toHaveTextContent(text);
		next = fleet([client("ok", { member: member() })]);
		click("Try again");
		await table();
		await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
	});
});

describe("adding a client", () => {
	const start = async (answer) => {
		const server = serve({
			[LIST]: fleet([client("ok", { member: member() })]),
			"POST /fleet/clients": answer,
		});
		open();
		await table();
		return { server, form: await chooseOwnServer() };
	};
	const issued = (over) => ({
		client: client("waiting", { name: "Riverside Vets", code: openCode(over) }),
		code: CODE,
		expires_at: "2027-01-01T19:30:00Z",
	});

	it("says what a code that confirms itself lets in", async () => {
		const { form } = await start(issued());
		expect(
			form.getByRole("switch", { name: "Code confirms itself" }),
		).toHaveAccessibleDescription(
			/Whoever uses the code first is accepted as this client without a check, including the address behind Open/,
		);
	});

	it("asks for a name first", async () => {
		const { server, form } = await start(issued());
		click("Create join code", form);
		expect(form.getByRole("alert")).toHaveTextContent("Enter a name.");
		expect(server.count("POST /fleet/clients")).toBe(0);
	});

	it("shows the code once, and it is gone after closing", async () => {
		const { server, form } = await start(issued({ confirms_itself: true }));
		fireEvent.change(form.getByLabelText("Client name"), {
			target: { value: "  Riverside Vets " },
		});
		fireEvent.click(form.getByRole("switch", { name: "Code confirms itself" }));
		click("Create join code", form);

		expect(await screen.findByTestId("join-code")).toHaveTextContent(CODE);
		expect(server.sent("POST /fleet/clients")).toEqual([
			{ name: "Riverside Vets", confirms_itself: true, provide_licence: true },
		]);
		const shown = within(await dialog());
		expect(shown.getByText(/It cannot be shown again/)).toBeInTheDocument();
		expect(shown.getByText("PATCHMON_FLEET_JOIN")).toBeInTheDocument();
		expect(shown.getByText(/under Join a fleet/)).toBeInTheDocument();
		expect(shown.getByText(/confirmed at once/)).toBeInTheDocument();

		click("Copy code", shown);
		expect(await shown.findByText("Copied")).toBeInTheDocument();
		expect(copyText).toHaveBeenCalledWith(CODE);
		click("Done", shown);
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
		expect(document.body.innerHTML).not.toContain(CODE);
		await waitFor(() =>
			expect(
				JSON.stringify(
					[
						queryClient.getMutationCache().getAll(),
						queryClient.getQueryCache().getAll(),
					].map((all) => all.map((entry) => entry.state)),
				),
			).not.toContain(CODE),
		);

		expect((await chooseOwnServer()).getByLabelText("Client name")).toHaveValue(
			"",
		);
		expect(document.body.innerHTML).not.toContain(CODE);
	});

	it("warns before closing a code that was not copied", async () => {
		const { form } = await start(issued());
		fireEvent.change(form.getByLabelText("Client name"), {
			target: { value: "Riverside Vets" },
		});
		click("Create join code", form);
		await screen.findByTestId("join-code");
		click("Done");
		expect(
			await screen.findByText("Close without copying the code?"),
		).toBeInTheDocument();
		click("Go back");
		expect(screen.getByTestId("join-code")).toHaveTextContent(CODE);
	});

	it.each([
		[refuse(400, "name_invalid"), "up to 100 characters"],
		[refuse(409, "name_taken"), "already has this name"],
		[refuse(409, "home_address_unusable"), "list it in CORS_ORIGIN first"],
		[LICENCE_ENDED, "needs an active licence"],
		[refuse(403, "origin_mismatch"), "open at another address"],
		[refuse(404, "fleet_unavailable"), "not available on this server"],
		[refuse(429, "rate_limited"), "Try again in a few minutes"],
		[refuse(503, "unavailable"), "database is not answering"],
		[refuse(400, "invalid_request"), "Could not add the client."],
	])("explains the refusal %#", async (answer, text) => {
		const { form } = await start(answer);
		fireEvent.change(form.getByLabelText("Client name"), {
			target: { value: "Harbour Dental" },
		});
		click("Create join code", form);
		expect(await form.findByRole("alert")).toHaveTextContent(text);
		expect(screen.queryByTestId("join-code")).toBeNull();
		expect(form.getByLabelText("Client name")).toHaveValue("Harbour Dental");
	});
});

describe("where a client lives", () => {
	const ADDRESS = "https://clients.example-msp.example";
	const LOGINS = "GET /msp/clients";
	const install = (over = {}) =>
		client("ok", {
			name: "Client server",
			member: member({ address: ADDRESS, ...over }),
		});
	const ask = async (routes, permissions = []) => {
		auth.permissions = ["can_manage_fleet", ...permissions];
		const server = serve(routes);
		open();
		fireEvent.click(
			(await screen.findAllByRole("button", { name: "Add client" }))[0],
		);
		return { server, box: within(await dialog()) };
	};
	const chooseShared = async (routes, permissions) => {
		const { server, box } = await ask(routes, permissions);
		fireEvent.click(box.getByRole("radio", { name: "Shared workspace" }));
		click("Continue", box);
		await screen.findByRole("button", { name: "Back" });
		return { server, box: within(await dialog()) };
	};
	const HERE = ["can_view_users", "can_view_hosts"];

	it("asks first, with two choices and nothing chosen", async () => {
		const { box } = await ask({ [LIST]: fleet([install()]) });
		expect(
			box.getByRole("group", { name: "Where should this client live?" }),
		).toBeInTheDocument();
		const choices = box.getAllByRole("radio");
		expect(choices.map((c) => c.getAttribute("aria-label"))).toEqual([
			"Shared workspace",
			"Own server",
		]);
		expect(choices.some((c) => c.checked)).toBe(false);
		expect(box.getByRole("button", { name: "Continue" })).toBeDisabled();
		expect(
			box.getByText("Moving a client later means enrolling its hosts again."),
		).toBeInTheDocument();
		expect(box.queryByText(/own workspace|context/i)).toBeNull();
	});

	it("shows the texts for the client and goes back", async () => {
		await ask({ [LIST]: fleet([install()]) });
		fireEvent.keyDown(document, { key: "Escape" });
		const form = await chooseOwnServer();
		expect(form.getByLabelText("Client name")).toHaveAccessibleDescription(
			"For your own team.",
		);
		expect(
			form.getByText(
				"Create the code only if your client has agreed to connect its server and knows what is shared.",
			),
		).toBeInTheDocument();
		click("Back", form);
		expect(
			await screen.findByRole("radio", { name: "Own server" }),
		).toBeChecked();
	});

	it("hands over to the only server there is, and creates nothing", async () => {
		const { server, box } = await chooseShared({ [LIST]: fleet([install()]) });
		expect(box.getByRole("combobox")).toHaveDisplayValue(
			`Client server, ${ADDRESS}`,
		);
		expect(box.getAllByRole("listitem").map((li) => li.textContent)).toEqual([
			"Add the client.",
			"Choose its host groups.",
			"Add its users.",
		]);
		const link = box.getByRole("link", {
			name: "Open the Fleet page of Client server in a new tab",
		});
		expect(link).toHaveAttribute("href", `${ADDRESS}/fleet`);
		expect(link).toHaveAttribute("target", "_blank");
		expect(link).toHaveAttribute("rel", "noopener noreferrer");
		expect(server.count("POST /fleet/clients")).toBe(0);
		expect(server.count(LOGINS)).toBe(0);
	});

	it.each([
		["not licensed", { logins: { state: "unlicensed" } }],
		["not in this build", { logins: { state: "unsupported" } }],
		["not there at all", refuse(404)],
	])(
		"leaves this server out when client logins are %s",
		async (_why, answer) => {
			const { box } = await chooseShared(
				{ [LIST]: fleet([install()]), [LOGINS]: answer },
				HERE,
			);
			expect(await box.findByRole("combobox")).toHaveDisplayValue(
				`Client server, ${ADDRESS}`,
			);
			expect(box.queryByText("This server")).toBeNull();
		},
	);

	it.each([
		["nobody joined", client("waiting", { code: openCode() })],
		[
			"a server waits for confirmation",
			client("confirm", { member: unconfirmed() }),
		],
		["the address is not HTTPS", install({ address: "http://plain.example" })],
		["the address is a script", install({ address: "javascript:alert(1)" })],
		["there is no address", install({ address: null })],
		["an address is set but not confirmed", install({ confirmed_at: null })],
	])(
		"has no server to choose when %s, and offers the join code",
		async (_why, entry) => {
			const { box } = await chooseShared({ [LIST]: fleet([entry]) });
			expect(
				box.getByText(/has to be in your fleet first/),
			).toBeInTheDocument();
			expect(box.queryByRole("combobox")).toBeNull();
			expect(box.queryByRole("link")).toBeNull();
			click("Add the client install", box);
			expect(await screen.findByLabelText("Client name")).toBeInTheDocument();
		},
	);

	it("opens the confirmed address while a new one waits", async () => {
		const { box } = await chooseShared({
			[LIST]: fleet([
				{
					...install({ new_address: "https://evil.example" }),
					status: "address_changed",
				},
			]),
		});
		expect(box.getByRole("link")).toHaveAttribute("href", `${ADDRESS}/fleet`);
	});

	it("blocks only the join code while this server's URL cannot be used", async () => {
		const { box } = await ask({
			[LIST]: fleet([install()], { home: { address: null, usable: false } }),
		});
		expect(box.getByRole("radio", { name: "Own server" })).toBeDisabled();
		expect(box.getByRole("radio", { name: "Shared workspace" })).toBeEnabled();
	});
});

describe("confirming", () => {
	const CONFIRM = "POST /fleet/clients/c-1/confirm";
	const values = () => screen.getByTestId("confirm-values");
	const begin = async (routes) => {
		const server = serve(routes);
		open();
		click(/^Confirm/, within(await firstRow()));
		await dialog();
		return server;
	};

	it("sends the values that were on screen, even after the list moved on", async () => {
		let current = client("confirm", { member: unconfirmed() });
		const server = await begin({
			[LIST]: () => fleet([current]),
			[CONFIRM]: { client: client("ok", { member: member() }) },
		});
		expect(values()).toHaveTextContent(
			"https://patchmon.harbour-dental.example",
		);
		expect(values()).toHaveTextContent("203.0.113.20");
		expect(values()).toHaveTextContent("22");

		current = client("confirm", {
			member: unconfirmed({
				membership_id: "m-2",
				new_address: "https://evil.example",
			}),
		});
		queryClient.invalidateQueries();
		await waitFor(async () =>
			expect(await table()).toHaveTextContent("https://evil.example"),
		);
		expect(values()).toHaveTextContent(
			"https://patchmon.harbour-dental.example",
		);
		click("Confirm client");
		await waitFor(() => expect(server.count(CONFIRM)).toBe(1));
		expect(server.sent(CONFIRM)).toEqual([
			{
				membership_id: "m-1",
				address: "https://patchmon.harbour-dental.example",
			},
		]);
		expect(
			await screen.findByText("Harbour Dental confirmed"),
		).toBeInTheDocument();
		expect(screen.queryByRole("dialog")).toBeNull();
	});

	it("sends null when the client gave no address", async () => {
		const server = await begin({
			[LIST]: fleet([
				client("confirm", { member: unconfirmed({ new_address: null }) }),
			]),
			[CONFIRM]: { client: client("ok", { member: member() }) },
		});
		expect(values()).toHaveTextContent("None given");
		click("Confirm client");
		await waitFor(() =>
			expect(server.sent(CONFIRM)).toEqual([
				{ membership_id: "m-1", address: null },
			]),
		);
	});

	it("shows both addresses when the address changed", async () => {
		const server = await begin({
			[LIST]: fleet([
				client("address_changed", {
					member: member({
						new_address: "https://moved.example",
						same_server: true,
					}),
				}),
			]),
			[CONFIRM]: { client: client("ok", { member: member() }) },
		});
		expect(values()).toHaveTextContent(
			"Address nowhttps://patchmon.harbour-dental.exampleNew addresshttps://moved.example",
		);
		expect(
			screen.getByText(/already in your fleet as another client/),
		).toBeInTheDocument();
		click("Confirm new address");
		await waitFor(() =>
			expect(server.sent(CONFIRM)).toEqual([
				{ membership_id: "m-1", address: "https://moved.example" },
			]),
		);
	});

	it("shows the new values after member_changed and waits for another click", async () => {
		let current = client("confirm", { member: unconfirmed() });
		let answer = refuse(409, "member_changed");
		const server = await begin({
			[LIST]: () => fleet([current]),
			[CONFIRM]: () => answer,
		});
		current = client("confirm", {
			member: unconfirmed({
				membership_id: "m-2",
				new_address: "https://second.example",
				ip: "198.51.100.7",
			}),
		});
		click("Confirm client");
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"These are the new values",
		);
		expect(values()).toHaveTextContent("https://second.example");
		expect(values()).toHaveTextContent("198.51.100.7");
		await waitFor(() =>
			expect(
				screen.getByRole("button", { name: "Confirm client" }),
			).toBeEnabled(),
		);
		expect(server.count(CONFIRM)).toBe(1);

		answer = { client: client("ok", { member: member() }) };
		click("Confirm client");
		await waitFor(() => expect(server.count(CONFIRM)).toBe(2));
		expect(server.sent(CONFIRM)[1]).toEqual({
			membership_id: "m-2",
			address: "https://second.example",
		});
	});

	it("closes when the changed client no longer waits", async () => {
		let current = client("confirm", { member: unconfirmed() });
		await begin({
			[LIST]: () => fleet([current]),
			[CONFIRM]: refuse(409, "member_changed"),
		});
		current = client("left", {
			ended: { at: "2026-12-25T19:50:00Z", reason: "left" },
		});
		click("Confirm client");
		expect(
			await screen.findByText(/is not waiting for you now/),
		).toBeInTheDocument();
		expect(screen.queryByRole("dialog")).toBeNull();
	});

	it.each([
		["nothing_to_confirm", 409, "already confirmed"],
		["client_not_found", 404, "no longer on the list"],
	])("closes and says why on %s", async (code, status, text) => {
		await begin({
			[LIST]: fleet([client("confirm", { member: unconfirmed() })]),
			[CONFIRM]: refuse(status, code),
		});
		click("Confirm client");
		expect(await screen.findByText(new RegExp(text))).toBeInTheDocument();
		expect(screen.queryByRole("dialog")).toBeNull();
	});

	it("keeps the dialog open when the licence has ended", async () => {
		await begin({
			[LIST]: fleet([client("confirm", { member: unconfirmed() })]),
			[CONFIRM]: LICENCE_ENDED,
		});
		click("Confirm client");
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"needs an active licence",
		);
	});
});

describe("row actions", () => {
	const ID = "/fleet/clients/c-1";
	const run = async (entry, button, key, answer) => {
		const server = serve({ [LIST]: fleet([entry]), [key]: answer });
		open();
		click(button, within(await firstRow()));
		return server;
	};

	it("says what Not ours does, then sends the membership that was on screen", async () => {
		const key = `POST ${ID}/not-ours`;
		const entry = client("confirm", { member: unconfirmed() });
		const server = await run(entry, /^Not ours/, key, {
			client: client("not_ours"),
		});
		const box = within(await dialog());
		expect(
			box.getByText(/ends for good and it stops reporting to you/),
		).toHaveTextContent("https://patchmon.harbour-dental.example");
		expect(server.count(key)).toBe(0);
		click("Not ours", box);
		await waitFor(() =>
			expect(server.sent(key)).toEqual([{ membership_id: "m-1" }]),
		);
	});

	it("says what Remove does and does nothing on Cancel", async () => {
		const key = `DELETE ${ID}`;
		const entry = client("ok", { member: member(), code: openCode() });
		const server = await run(entry, /^Remove/, key, { removed: true });
		let box = within(await dialog());
		expect(box.getByText(/ends and it stops reporting/)).toHaveTextContent(
			"The client keeps its own PatchMon, hosts and licence. The code that is open now stops working.",
		);
		click("Cancel", box);
		expect(server.count(key)).toBe(0);

		click(/^Remove/, within(await firstRow()));
		box = within(await dialog());
		click("Remove client", box);
		await waitFor(() => expect(server.count(key)).toBe(1));
		expect(
			await screen.findByText("Harbour Dental removed"),
		).toBeInTheDocument();
	});

	it("cancels a code after asking", async () => {
		const key = `DELETE ${ID}/code`;
		const server = await run(
			client("waiting", { code: openCode() }),
			/^Cancel code/,
			key,
			{ client: client("no_code") },
		);
		click("Cancel code", within(await dialog()));
		await waitFor(() => expect(server.count(key)).toBe(1));
	});

	it("resumes a paused client", async () => {
		const key = `POST ${ID}/resume`;
		const server = await run(
			client("paused", { member: member() }),
			/^Resume/,
			key,
			{ client: client("ok", { member: member() }) },
		);
		await waitFor(() =>
			expect(server.sent(key)).toEqual([{ membership_id: "m-1" }]),
		);
	});

	it.each([
		["member_changed", 409, "changed while you were looking"],
		["not_paused", 409, "not paused any more"],
		["client_not_found", 404, "no longer on the list"],
		["unavailable", 503, "database is not answering"],
		["something_else", 500, "That did not work"],
	])("explains %s and loads the list again", async (code, status, text) => {
		const server = await run(
			client("paused", { member: member() }),
			/^Resume/,
			`POST ${ID}/resume`,
			refuse(status, code),
		);
		expect(await screen.findByText(new RegExp(text))).toBeInTheDocument();
		await waitFor(() => expect(server.count(LIST)).toBeGreaterThan(1));
	});

	it("explains no_open_code", async () => {
		await run(
			client("waiting", { code: openCode() }),
			/^Cancel code/,
			`DELETE ${ID}/code`,
			refuse(409, "no_open_code"),
		);
		click("Cancel code", within(await dialog()));
		expect(
			await screen.findByText("This client has no open code any more."),
		).toBeInTheDocument();
	});

	it("says what a new code does to the current server, then shows it once", async () => {
		const key = `POST ${ID}/code`;
		const entry = client("not_answering", {
			member: member(),
			code: openCode(),
		});
		const server = await run(entry, /^New code/, key, {
			client: entry,
			code: CODE,
			expires_at: "2027-01-01T19:30:00Z",
		});
		const box = within(await dialog());
		expect(
			box.getByText(/stays in your fleet until the new code is used/),
		).toBeInTheDocument();
		expect(
			box.getByText("The code that is open now stops working."),
		).toBeInTheDocument();
		expect(
			box.getByText(/only if your client has agreed to connect its server/),
		).toBeInTheDocument();
		expect(server.count(key)).toBe(0);
		click("Create join code", box);
		expect(await screen.findByTestId("join-code")).toHaveTextContent(CODE);
		expect(server.sent(key)).toEqual([
			{ confirms_itself: false, provide_licence: false },
		]);
	});

	it("shows why a new code was refused", async () => {
		await run(
			client("left"),
			/^New code/,
			`POST ${ID}/code`,
			refuse(409, "home_address_unusable"),
		);
		click("Create join code", within(await dialog()));
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"HTTPS address in Settings",
		);
	});

	it("renames a client and shows a taken name in the form", async () => {
		const key = `PUT ${ID}`;
		let answer = refuse(409, "name_taken");
		const server = await run(
			client("ok", { member: member() }),
			/^Rename/,
			key,
			() => answer,
		);
		const box = within(await dialog());
		const field = box.getByLabelText("Client name");
		expect(field).toHaveValue("Harbour Dental");
		fireEvent.change(field, { target: { value: "Harbour Dental Ltd" } });
		click("Save name", box);
		expect(await box.findByRole("alert")).toHaveTextContent(
			"already has this name",
		);
		answer = { client: client("ok", { member: member() }) };
		click("Save name", box);
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
		expect(server.sent(key)[1]).toEqual({ name: "Harbour Dental Ltd" });
	});
});

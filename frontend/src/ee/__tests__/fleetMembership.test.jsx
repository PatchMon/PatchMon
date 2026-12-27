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
	clientTotals,
	HOME,
	joined,
	lookupAnswer,
	membership,
	refuse,
	serve,
	sharing,
} from "./fleetServer";

const auth = vi.hoisted(() => ({ permissions: [] }));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ hasPermission: (p) => auth.permissions.includes(p) }),
}));

import FleetMembershipCard from "../msp/fleet/FleetMembershipCard";

const GET = "GET /fleet-membership";
const LOOKUP = "POST /fleet-membership/lookup";
const JOIN = "POST /fleet-membership/join";
const LEAVE = "POST /fleet-membership/leave";
const CODE = "pmjoin1_c2VjcmV0";

const open = (routes) => {
	const server = serve(routes);
	const view = render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<ToastProvider>
					<ConfirmProvider>
						<FleetMembershipCard />
					</ConfirmProvider>
				</ToastProvider>
			</MemoryRouter>
		</QueryClientProvider>,
	);
	return { server, ...view };
};
const click = (name, scope = screen) =>
	fireEvent.click(scope.getByRole("button", { name }));
const dialog = async () => within(await screen.findByRole("dialog"));

const enterCode = async (code = CODE) => {
	fireEvent.click(await screen.findByRole("button", { name: "Join a fleet" }));
	fireEvent.change(
		(await dialog()).getByLabelText("Join code from your provider"),
		{ target: { value: code } },
	);
	click("Look up");
};
const reachConfirm = async () => {
	await enterCode();
	return screen.findByTestId("home-host");
};

beforeEach(() => {
	auth.permissions = ["can_manage_license"];
});

describe("who sees the card", () => {
	it("asks for nothing without can_manage_license", async () => {
		auth.permissions = ["can_manage_fleet"];
		const { server } = open({ [GET]: membership() });
		await Promise.resolve();
		expect(server.count(GET)).toBe(0);
		expect(screen.queryByText("Join a fleet")).toBeNull();
	});

	it.each([
		["available is false", membership({ available: false, shares: null })],
		["the server has no such route", refuse(404, "fleet_unavailable")],
	])("stays hidden when %s", async (_why, answer) => {
		const { server, container } = open({ [GET]: answer });
		await waitFor(() => expect(server.count(GET)).toBe(1));
		await waitFor(() => expect(screen.queryByRole("heading")).toBeNull());
		expect(container.querySelector(".card")).toBeNull();
	});

	it("offers to check again after a failure", async () => {
		let answer = refuse(503, "unavailable");
		open({ [GET]: () => answer });
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"The database is not answering",
		);
		answer = membership();
		click("Check again");
		expect(
			await screen.findByRole("button", { name: "Join a fleet" }),
		).toBeInTheDocument();
	});
});

describe("joining", () => {
	it("shows the host first, marks the name and lists what is shared before it joins", async () => {
		let current = membership();
		const { server } = open({
			[GET]: () => current,
			[LOOKUP]: lookupAnswer({
				shares: ["address", "host_counts", "moon_phase"],
			}),
			[JOIN]: () => {
				current = joined();
				return current;
			},
		});
		await enterCode(" pmjoin1_c2Vj\n cmV0 ");
		const host = await screen.findByTestId("home-host");
		expect(host).toHaveTextContent(HOME.host);
		expect(server.sent(LOOKUP)).toEqual([{ code: CODE }]);
		const box = await dialog();
		expect(box.getByText("It calls itself Example MSP")).toBeInTheDocument();
		expect(box.getByText("Not verified")).toBeInTheDocument();
		expect(
			host.compareDocumentPosition(
				box.getByText("It calls itself Example MSP"),
			),
		).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
		expect(box.getAllByRole("listitem").map((li) => li.textContent)).toEqual([
			"The address of this server",
			"How many hosts it has, in total and in the last 30 days",
			"Moon phase",
		]);
		expect(server.count(JOIN)).toBe(0);

		click("Join this fleet", box);
		expect(
			await screen.findByText(`Joined the fleet at ${HOME.host}`),
		).toBeInTheDocument();
		expect(server.sent(JOIN)).toEqual([
			{ code: CODE, licence_included: false },
		]);
		expect(screen.queryByRole("dialog")).toBeNull();
		expect(
			await screen.findByRole("button", { name: "Leave fleet" }),
		).toBeInTheDocument();
	});

	it("says when a code confirms itself", async () => {
		open({
			[GET]: membership(),
			[LOOKUP]: lookupAnswer({ confirms_itself: true }),
		});
		await reachConfirm();
		expect(
			screen.getByText(/in the fleet as soon as you join/),
		).toBeInTheDocument();
	});

	it("renders a hostile name and host as text", async () => {
		const evil = '<img src=x onerror=alert(1)><a href="javascript:1">x</a>';
		open({
			[GET]: membership(),
			[LOOKUP]: lookupAnswer({ home: { ...HOME, name: evil, host: evil } }),
		});
		expect(await reachConfirm()).toHaveTextContent(evil);
		expect(document.querySelector("img, a")).toBeNull();
	});

	it("names the host a failed lookup could not reach", async () => {
		open({
			[GET]: membership(),
			[LOOKUP]: refuse(502, "home_unreachable", { home_host: HOME.host }),
		});
		await enterCode();
		expect(await screen.findByRole("alert")).toHaveTextContent(
			`Could not reach ${HOME.host}.`,
		);
	});

	it("asks for a code first", async () => {
		const { server } = open({ [GET]: membership() });
		await enterCode("");
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"Paste the join code first.",
		);
		expect(server.count(LOOKUP)).toBe(0);
	});

	const REFUSALS = [
		[400, "code_invalid", "This is not a valid join code. Copy it again."],
		[409, "already_joined", "Leave the current fleet first."],
		[409, "code_used", "This code was already used on this server."],
		[422, "code_refused", "did not accept this code. Ask for a new one."],
		[
			502,
			"home_unreachable",
			"Check that it opens over HTTPS from this server",
		],
		[503, "encryption_unavailable", "Set AI_ENCRYPTION_KEY"],
		[503, "unavailable", "The database is not answering"],
		[403, "origin_mismatch", "open at another address"],
		[404, "fleet_unavailable", "not available on this server"],
		[429, "rate_limited", "Too many attempts"],
		[500, undefined, "Try again."],
	];

	it.each(REFUSALS)("lookup %s %s", async (status, code, text) => {
		open({ [GET]: membership(), [LOOKUP]: refuse(status, code) });
		await enterCode();
		expect(await screen.findByRole("alert")).toHaveTextContent(text);
		expect(screen.getByLabelText("Join code from your provider")).toHaveValue(
			CODE,
		);
		expect(screen.queryByTestId("home-host")).toBeNull();
	});

	it.each(REFUSALS)("join %s %s", async (status, code, text) => {
		open({
			[GET]: membership(),
			[LOOKUP]: lookupAnswer(),
			[JOIN]: refuse(status, code),
		});
		await reachConfirm();
		click("Join this fleet");
		expect(await screen.findByRole("alert")).toHaveTextContent(text);
		const dead = ["code_invalid", "code_used", "code_refused"].includes(code);
		expect(Boolean(screen.queryByTestId("home-host"))).toBe(!dead);
		expect(screen.queryByRole("button", { name: "Leave fleet" })).toBeNull();
	});

	it("names the host it could not reach and sends the same code again", async () => {
		let answer = refuse(502, "home_unreachable");
		const { server } = open({
			[GET]: membership(),
			[LOOKUP]: lookupAnswer(),
			[JOIN]: () => answer,
		});
		await reachConfirm();
		click("Join this fleet");
		expect(await screen.findByRole("alert")).toHaveTextContent(
			`Could not reach ${HOME.host}.`,
		);
		answer = joined();
		await waitFor(() =>
			expect(
				screen.getByRole("button", { name: "Join this fleet" }),
			).toBeEnabled(),
		);
		click("Join this fleet");
		await waitFor(() =>
			expect(server.sent(JOIN)).toEqual([
				{ code: CODE, licence_included: false },
				{ code: CODE, licence_included: false },
			]),
		);
	});
});

describe("a join that brings a licence", () => {
	const found = (over) => lookupAnswer({ licence_included: true, ...over });

	it("shows the agreed points, with the provider's name", async () => {
		open({ [GET]: membership(), [LOOKUP]: found() });
		await reachConfirm();
		const terms = within(
			screen.getByRole("region", { name: "The licence you get" }),
		);
		expect(
			terms.getByText("Example MSP provides a PRO licence for this server."),
		).toBeInTheDocument();
		expect(terms.getAllByRole("listitem")).toHaveLength(5);
		for (const text of [
			/^About once a day, this server tells PatchMon \(9 Technology Group Ltd\) its installation ID and fingerprint, its version, its number of hosts \(in total, active in the last 30 days, by platform and by module\), how many hosts are read-only, since when, and when they get a warning and are removed, its number of active users, and which licence keys and formats it accepts\. PatchMon also sees and stores its IP address\. No host names or user names are sent\.$/,
			/If CVE scanning is on, package names and versions are sent too\./,
			/Example MSP sees this server's address, installation ID, version, licence state, why a licence could not be installed, and how many hosts and updates it has\./,
			/If you leave the fleet, PRO features stop straight away\. If Example MSP ends the licence, they stop within 37 days\. PatchMon and your data stay\./,
			/Your contract for this licence is with Example MSP\. Ask them for support\./,
		]) {
			expect(terms.getByText(text)).toBeInTheDocument();
		}
		expect(terms.getByText(/By joining you accept the/)).toHaveTextContent(
			"By joining you accept the PatchMon Enterprise Licence for the PRO features.",
		);
		expect(terms.getByRole("link", { name: "Privacy Policy" })).toHaveAttribute(
			"href",
			"https://patchmon.net/legal/privacy-policy",
		);
		expect(screen.queryByText(/Your licence stays as it is/)).toBeNull();
		expect(screen.getByText(/it keeps that one/)).toBeInTheDocument();
	});

	it("sends back what the screen said about the licence", async () => {
		const { server } = open({
			[GET]: membership(),
			[LOOKUP]: found(),
			[JOIN]: joined(),
		});
		await reachConfirm();
		click("Join this fleet");
		await waitFor(() =>
			expect(server.sent(JOIN)).toEqual([
				{ code: CODE, licence_included: true },
			]),
		);
	});

	it.each([
		[
			"promised and coming",
			true,
			{ state: "on_its_way", last_error: null },
			false,
		],
		["promised and not coming", true, null, true],
		["never promised", false, null, false],
	])("a licence that was %s", async (_what, promised, licence, warned) => {
		open({
			[GET]: membership(),
			[LOOKUP]: found({ licence_included: promised }),
			[JOIN]: joined({ licence }),
		});
		await reachConfirm();
		click("Join this fleet");
		expect(
			await screen.findByText(
				warned
					? `You joined the fleet, but ${HOME.host} does not provide a licence with this code.`
					: `Joined the fleet at ${HOME.host}`,
			),
		).toBeInTheDocument();
		expect(screen.queryByRole("dialog")).toBeNull();
	});

	it("uses the host when the provider has no name", async () => {
		open({
			[GET]: membership(),
			[LOOKUP]: found({ home: { ...HOME, name: null } }),
		});
		await reachConfirm();
		expect(
			screen.getByText(`${HOME.host} provides a PRO licence for this server.`),
		).toBeInTheDocument();
	});

	it("says nothing about it without a licence", async () => {
		open({ [GET]: membership(), [LOOKUP]: lookupAnswer() });
		await reachConfirm();
		expect(
			screen.queryByRole("region", { name: "The licence you get" }),
		).toBeNull();
	});

	it.each([
		["env", 1],
		["page", 0],
	])(
		"repeats the points on the Licence page after a join by %s",
		async (how, times) => {
			open({
				[GET]: joined({
					joined_with: how,
					licence: { state: "installed", last_error: null },
				}),
			});
			await screen.findByRole("button", { name: "Leave fleet" });
			expect(
				screen.queryAllByRole("region", { name: "The licence you get" }),
			).toHaveLength(times);
		},
	);

	it.each([
		[
			"on_its_way",
			null,
			/^Licence on its way from patchmon\.example-msp\.example\. If it takes more than a day, ask them\.$/,
		],
		[
			"on_its_way",
			"claim_refused",
			/^The licence could not be installed\. Ask patchmon\.example-msp\.example\.$/,
		],
		["on_its_way", "licence_service_unreachable", /tries again by itself/],
		["on_its_way", "upgrade_required", /Update PatchMon on this server/],
		["on_its_way", "online_disabled", /switched off on this server/],
		[
			"on_its_way",
			"clock_wrong",
			/^The clock of this server is wrong\. Correct it, then the licence can be installed\.$/,
		],
		["own", null, /has its own licence, so it does not use one/],
		[
			"own_suspended",
			null,
			/which is suspended\. Remove it to use the one from .*\. If it takes more than a day, ask patchmon\.example-msp\.example\.$/,
		],
		[
			"own_file",
			null,
			/remove that setting and restart PatchMon, then choose Remove licence under Apply licence\. If it takes more/,
		],
		["clock_wrong", null, /^The clock of this server is wrong/],
		["upgrade_required", null, /Update PatchMon on this server/],
	])("explains %s %s", async (state, error, text) => {
		open({ [GET]: joined({ licence: { state, last_error: error } }) });
		expect(await screen.findByText(text)).toBeInTheDocument();
	});

	const STATUS = "GET /license/status";
	it.each(
		[
			["clock_wrong", null],
			["on_its_way", "clock_wrong"],
		].flatMap(([state, error]) => [
			[state, error, { flags: ["clock_rollback"] }, false],
			[
				state,
				error,
				{ flags: ["refresh_failing"], online: { last_error: "clock_slow" } },
				false,
			],
			[state, error, { flags: [], online: { last_error: "clock_slow" } }, true],
			[
				state,
				error,
				{ flags: ["refresh_failing"], online: { last_error: "other" } },
				true,
			],
		]),
	)(
		"%s %s with %o: says it itself: %s",
		async (state, error, status, shown) => {
			const { server } = open({
				[GET]: joined({ licence: { state, last_error: error } }),
				[STATUS]: status,
			});
			await screen.findByRole("button", { name: "Leave fleet" });
			await waitFor(() => expect(server.count(STATUS)).toBe(1));
			await waitFor(() =>
				expect(Boolean(screen.queryByText(/clock of this server/))).toBe(shown),
			);
			expect(Boolean(screen.queryByText(/Licence on its way/))).toBe(
				state === "on_its_way",
			);
		},
	);

	it.each([
		[
			"installed",
			"PRO features stop straight away, unless you apply your own licence first.",
		],
		["own", "Your hosts, data and licence stay as they are."],
	])("Leave says what happens to a licence that is %s", async (state, text) => {
		open({
			[GET]: joined({
				licence: { state, last_error: null },
				leaves_only_here: false,
			}),
		});
		fireEvent.click(await screen.findByRole("button", { name: "Leave fleet" }));
		const message = (await dialog()).getByText(/stops sending its summary/);
		expect(message).toHaveTextContent(text);
		expect(message).not.toHaveTextContent("moved or restored");
	});

	it.each([
		[
			"installed",
			"The licence they provide stays on this server until you choose Remove licence.",
		],
		["own", "Your hosts, data and licence stay as they are."],
	])(
		"Leave on a server that was moved, with a licence that is %s",
		async (state, text) => {
			open({
				[GET]: joined({
					licence: { state, last_error: null },
					leaves_only_here: true,
				}),
			});
			fireEvent.click(
				await screen.findByRole("button", { name: "Leave fleet" }),
			);
			const message = (await dialog()).getByText(/stops sending its summary/);
			expect(message).toHaveTextContent(text);
			expect(message).toHaveTextContent(
				`It was moved or restored from a backup, so ${HOME.host} is not told.`,
			);
			expect(message).not.toHaveTextContent("straight away");
		},
	);
});

describe("the states of the card", () => {
	it("shows a join with no answer yet, and cancels it", async () => {
		let current = membership({ state: "joining", home: HOME });
		const { server } = open({
			[GET]: () => current,
			[LEAVE]: () => {
				current = membership();
				return current;
			},
		});
		expect(await screen.findByText(/Waiting for an answer/)).toHaveTextContent(
			HOME.host,
		);
		click("Cancel joining");
		expect(await screen.findByText(/^Join cancelled/)).toBeInTheDocument();
		expect(server.count(LEAVE)).toBe(1);
		expect(
			await screen.findByRole("button", { name: "Join a fleet" }),
		).toBeInTheDocument();
	});

	it("shows the home, the reports and what is shared once joined", async () => {
		open({ [GET]: joined({ joined_with: "env" }) });
		expect(
			await screen.findByRole("heading", { name: "Fleet" }),
		).toBeInTheDocument();
		expect(screen.getByText(HOME.host)).toBeInTheDocument();
		expect(
			screen.getByText(/which calls itself Example MSP \(not verified\)/),
		).toBeInTheDocument();
		expect(screen.getByText(/with PATCHMON_FLEET_JOIN/)).toBeInTheDocument();
		expect(screen.getByText("Last report")).toBeInTheDocument();
		expect(
			screen.getAllByRole("listitem").map((item) => item.textContent),
		).toEqual([
			"The address of this server",
			"Installation ID",
			"Its PatchMon version",
			"The state of its licence, and whose licence it is",
			"How many hosts it has, in total and in the last 30 days",
			"How many hosts have updates waiting",
			"How many security updates are waiting, and on how many hosts",
		]);
		expect(screen.queryByRole("button", { name: "Join a fleet" })).toBeNull();
	});

	it.each([
		["home_unreachable", "Could not reach patchmon.example-msp.example."],
		["refused", "Your provider may have paused it"],
		["rate_limited", "getting too many requests"],
		[
			"token_unreadable",
			"This server can no longer read its fleet token. Leave the fleet and join again.",
		],
	])("explains the report error %s", async (code, text) => {
		open({
			[GET]: joined({
				reports: {
					last_ok_at: null,
					next_at: null,
					failures: 3,
					last_error: code,
				},
			}),
		});
		expect(await screen.findByText(new RegExp(text))).toBeInTheDocument();
		expect(screen.getByText("None yet")).toBeInTheDocument();
	});

	it("leaves only after saying what happens", async () => {
		let current = joined();
		const { server } = open({
			[GET]: () => current,
			[LEAVE]: () => {
				current = membership({
					last: {
						home: HOME,
						ended_at: "2026-12-25T20:00:00Z",
						reason: "left",
					},
				});
				return current;
			},
		});
		fireEvent.click(await screen.findByRole("button", { name: "Leave fleet" }));
		const box = await dialog();
		expect(box.getByText(/stops sending its summary/)).toHaveTextContent(
			"Your hosts, data and licence stay as they are.",
		);
		expect(server.count(LEAVE)).toBe(0);
		click("Leave fleet", box);
		expect(
			await screen.findByText(/This server left the fleet at/),
		).toBeInTheDocument();
		expect(server.count(LEAVE)).toBe(1);
	});

	it("explains a refused leave", async () => {
		open({ [GET]: joined(), [LEAVE]: refuse(409, "not_joined") });
		fireEvent.click(await screen.findByRole("button", { name: "Leave fleet" }));
		click("Leave fleet", await dialog());
		expect(
			await screen.findByText("This server is not in a fleet."),
		).toBeInTheDocument();
	});

	it.each([
		[false, true],
		[true, false],
		[undefined, false],
	])(
		"asks to tell the provider when home_told is %s: %s",
		async (told, shown) => {
			open({
				[GET]: membership({
					last: {
						home: HOME,
						ended_at: "2026-12-25T20:00:00Z",
						reason: "left",
						home_told: told,
					},
				}),
			});
			await screen.findByText(/This server left the fleet at/);
			expect(
				screen.queryAllByText(
					`This server was moved or restored from a backup, so ${HOME.host} was not told. Ask them to remove it from their fleet.`,
				),
			).toHaveLength(shown ? 1 : 0);
		},
	);

	it("says when the provider removed this server", async () => {
		open({
			[GET]: membership({
				last: {
					home: HOME,
					ended_at: "2026-12-25T20:00:00Z",
					reason: "removed",
				},
			}),
		});
		expect(
			await screen.findByText(/removed this server from its fleet on/),
		).toHaveTextContent(HOME.host);
	});

	it.each([
		["code_refused", `Could not join: ${HOME.host} did not accept the code.`],
		["home_unreachable", `Could not join: ${HOME.host} could not be reached.`],
		["rate_limited", `${HOME.host} was getting too many requests.`],
	])("shows the last failed join, %s", async (code, text) => {
		open({
			[GET]: membership({
				join_error: {
					code,
					home_host: HOME.host,
					at: "2026-12-25T19:40:00Z",
				},
			}),
		});
		const notice = await screen.findByText(/^Could not join/);
		expect(notice).toHaveTextContent(text);
		expect(notice).toHaveTextContent(/Last try: .*2026/);
	});

	it("blames PATCHMON_FLEET_JOIN for a damaged code, without a date", async () => {
		open({
			[GET]: membership({
				join_error: { code: "code_invalid", home_host: null, at: null },
			}),
		});
		expect(await screen.findByText(/^Could not join/)).toHaveTextContent(
			/^Could not join: the code in PATCHMON_FLEET_JOIN is not a valid join code\.$/,
		);
	});

	it("shows a failed try while it is still joining", async () => {
		open({
			[GET]: membership({
				state: "joining",
				home: HOME,
				join_error: {
					code: "home_unreachable",
					home_host: HOME.host,
					at: "2026-12-25T19:40:00Z",
				},
			}),
		});
		expect(await screen.findByText(/^No success yet/)).toHaveTextContent(
			"could not be reached",
		);
		expect(
			screen.getByRole("button", { name: "Enter the code again" }),
		).toBeInTheDocument();
	});
});

describe("sharing totals per client", () => {
	const SHARE = "PUT /fleet-membership/client-totals";
	const LINE = "Totals per client, with their names";
	const control = () =>
		screen.findByRole("switch", { name: "Share totals per client" });

	it("is off, says what it sends, and can be switched on and off", async () => {
		let now = joined();
		const { server } = open({
			[GET]: () => now,
			[SHARE]: ({ enabled }) => {
				now = enabled ? sharing() : joined();
				return now;
			},
		});
		expect(await control()).not.toBeChecked();
		expect(await control()).toHaveAccessibleDescription(
			`Sends ${HOME.host} the names of your clients and how many hosts and updates each has. No host names.`,
		);
		expect(screen.queryByText(LINE)).toBeNull();

		fireEvent.click(await control());
		expect(await screen.findByText(LINE)).toBeInTheDocument();
		expect(await control()).toBeChecked();
		await waitFor(async () => expect(await control()).toBeEnabled());
		fireEvent.click(await control());
		await waitFor(() => expect(screen.queryByText(LINE)).toBeNull());
		expect(await control()).not.toBeChecked();
		expect(server.sent(SHARE)).toEqual([{ enabled: true }, { enabled: false }]);
	});

	it("says why the server cannot send them", async () => {
		open({ [GET]: sharing({ clients: 1204, problem: "too_many_clients" }) });
		expect(
			await screen.findByText(
				/This server has 1204 clients.*too many.*too long/,
			),
		).toBeInTheDocument();
		expect(await control()).toBeChecked();
	});

	it("goes back after a refusal", async () => {
		open({ [GET]: joined(), [SHARE]: refuse(409, "not_joined") });
		fireEvent.click(await control());
		expect(
			await screen.findByText("This server is not in a fleet."),
		).toBeInTheDocument();
		await waitFor(async () => expect(await control()).not.toBeChecked());
	});

	it.each([
		[
			"without clients",
			joined({ client_totals: clientTotals({ clients: 0 }) }),
		],
		["on a server that does not know it", joined({ client_totals: undefined })],
	])("is not offered %s", async (_, answer) => {
		open({ [GET]: answer });
		await screen.findByText("What is shared");
		expect(screen.queryByRole("switch")).toBeNull();
	});
});

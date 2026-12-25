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
	HOME,
	joined,
	lookupAnswer,
	membership,
	refuse,
	serve,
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
		expect(server.sent(JOIN)).toEqual([{ code: CODE }]);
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
			expect(server.sent(JOIN)).toEqual([{ code: CODE }, { code: CODE }]),
		);
	});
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
		expect(screen.getAllByRole("listitem")).toHaveLength(6);
		expect(screen.queryByRole("button", { name: "Join a fleet" })).toBeNull();
	});

	it.each([
		["home_unreachable", "Could not reach patchmon.example-msp.example."],
		["refused", "Your provider may have paused it"],
		["rate_limited", "getting too many requests"],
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

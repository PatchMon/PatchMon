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
import { pageLoaders } from "../../utils/routePrefetch";
import { address, openApp, pageText } from "./mspApp";
import { createMspServer, MAY_ACT, run, VIEW_ALL } from "./mspServer";

vi.mock("canvas-confetti", () => ({ default: vi.fn() }));
vi.mock("react-chartjs-2", () => ({
	Bar: () => null,
	Doughnut: () => null,
	Line: () => null,
	Pie: () => null,
}));

const ACTIONS = ["Approve and patch", "Decline", "Stop run", "Retry"];
const NOT_YOURS = "Your provider started this run, so only they can change it.";
const SECOND = "This host needs a second approval from your provider.";
const DECLINED = "Your provider declined this run. Ask them why.";
const CAN = { can_approve: true, reason: null };
const cannot = (reason) => ({ can_approve: false, reason });

const own = (over = {}) =>
	run({
		id: "r7",
		triggered_by_username: "sam",
		completed_at: null,
		reboot_required: null,
		reboot_policy: "never",
		...over,
	});
const checked = (over = {}) =>
	own({
		status: "validated",
		dry_run: true,
		patch_type: "patch_package",
		package_names: ["nginx"],
		packages_affected: ["nginx"],
		approval: CAN,
		...over,
	});

const createServer = (theRun, { permissions = MAY_ACT, answers = {} } = {}) => {
	const sent = [];
	const server = createMspServer({
		permissions,
		answer: (route, body) => {
			if (/^POST \/(patching|hosts)/.test(route)) {
				sent.push([route, body]);
			}
			if (route === `GET /patching/runs/${theRun.id}`) {
				return { status: 200, data: { ...theRun } };
			}
			if (route === "GET /patching/runs/r8") {
				return { status: 200, data: own({ id: "r8", status: "queued" }) };
			}
			return answers[route];
		},
	});
	return { server, sent };
};

const settle = () =>
	act(async () => {
		await new Promise((resolve) => setTimeout(resolve, 60));
	});
const openRun = async (server) => {
	const view = openApp(server, "/patching/runs/r7");
	await screen.findByText("Run summary");
	return view;
};
const actions = () =>
	screen
		.queryAllByRole("button")
		.map((button) => button.textContent.trim())
		.filter((name) => ACTIONS.includes(name));
const press = (name) => fireEvent.click(screen.getByRole("button", { name }));
const dialog = () => within(screen.getByRole("dialog"));

beforeAll(() => pageLoaders.MspClientRoutes());
beforeEach(() => {
	global.WebSocket.mockClear();
});
afterEach(() => {
	vi.unstubAllGlobals();
	vi.useRealTimers();
});

describe("which buttons a run has", () => {
	it.each([
		["checked", checked(), ["Approve and patch", "Decline"]],
		[
			"waiting for approval",
			own({ status: "pending_approval", approval: CAN }),
			["Approve and patch", "Decline"],
		],
		[
			"waiting for the provider",
			own({
				status: "pending_approval",
				approval: cannot("staff_approval_required"),
			}),
			["Decline"],
		],
		["being checked", own({ status: "pending_validation" }), ["Stop run"]],
		["queued", own({ status: "queued" }), ["Stop run"]],
		["scheduled", own({ status: "scheduled" }), ["Stop run"]],
		["running", own({ status: "running" }), ["Stop run"]],
		["failed", own({ status: "failed" }), ["Retry"]],
		["stopped", own({ status: "cancelled" }), ["Retry"]],
		["already retried", own({ status: "failed", retried_as_run_id: "r8" }), []],
		["a failed check", own({ status: "failed", dry_run: true }), []],
		["completed", own({ status: "completed" }), []],
		["approved", own({ status: "approved" }), []],
		["declined", own({ status: "declined" }), []],
	])("%s", async (_, theRun, names) => {
		const { server } = createServer(theRun);
		await openRun(server);
		expect(actions()).toEqual(names);
		expect(screen.queryByText(NOT_YOURS)).toBeNull();
		await settle();
		expect(server.refused).toEqual([]);
		expect(global.WebSocket).not.toHaveBeenCalled();
	});

	it.each([
		"validated",
		"pending_approval",
		"pending_validation",
		"queued",
		"running",
		"failed",
	])("a %s run of the provider can only be read", async (status) => {
		const { server } = createServer(
			own({
				status,
				triggered_by_username: null,
				approval: cannot("not_your_run"),
			}),
		);
		await openRun(server);
		expect(screen.getByText(NOT_YOURS)).toBeVisible();
		expect(actions()).toEqual([]);
	});

	it.each([
		[true, null, ["Stop run"]],
		[false, "sam", []],
	])("goes by own: %s when the server sends it", async (mine, name, names) => {
		const { server } = createServer(
			own({ status: "queued", own: mine, triggered_by_username: name }),
		);
		await openRun(server);
		expect(actions()).toEqual(names);
		expect(screen.queryAllByText(NOT_YOURS)).toHaveLength(mine ? 0 : 1);
	});

	it.each([
		[null, MAY_ACT, DECLINED],
		["sam", MAY_ACT, "You declined patching coastline-web."],
		["alex", MAY_ACT, "alex declined patching coastline-web."],
		[null, VIEW_ALL, "Someone declined patching coastline-web."],
	])("a run declined by %s", async (by, permissions, text) => {
		const { server } = createServer(
			own({ status: "declined", declined_by_username: by }),
			{ permissions },
		);
		await openRun(server);
		expect(screen.getByText(text)).toBeVisible();
		expect(screen.queryAllByText(DECLINED)).toHaveLength(
			text === DECLINED ? 1 : 0,
		);
	});

	it("says nothing about a completed run of the provider", async () => {
		const { server } = createServer(own({ triggered_by_username: null }));
		await openRun(server);
		expect(screen.queryByText(NOT_YOURS)).toBeNull();
	});

	it.each([
		["only view", VIEW_ALL],
		["only reboot", { ...VIEW_ALL, can_reboot_hosts: true }],
	])("a user who may %s sees the page as before", async (_, permissions) => {
		const { server } = createServer(
			checked({
				packages_removed: ["apache2"],
				packages_removed_truncated: true,
			}),
			{ permissions },
		);
		await openRun(server);
		expect(actions()).toEqual([]);
		expect(screen.queryByTestId("removed-packages")).toBeNull();
		expect(pageText()).not.toMatch(/approving|asked for this patch|apache2/i);
	});
});

describe("before approving", () => {
	it("lists the packages that will be removed", async () => {
		const { server } = createServer(
			checked({ packages_removed: ["apache2", "libapache2-mod-php"] }),
		);
		await openRun(server);
		const notice = screen.getByTestId("removed-packages");
		expect(notice).toHaveTextContent("This run will remove 2 packages");
		expect(notice).toHaveTextContent("apache2");
		expect(notice).toHaveTextContent("libapache2-mod-php");
		expect(notice).not.toHaveTextContent("cut short");
	});

	it.each([
		[["apache2"], "This run will remove more than 1 package"],
		[undefined, "Some removals could not be listed"],
	])("says so when the list is cut short", async (removed, title) => {
		const { server } = createServer(
			checked({ packages_removed: removed, packages_removed_truncated: true }),
		);
		await openRun(server);
		const notice = screen.getByTestId("removed-packages");
		expect(notice).toHaveTextContent(title);
		expect(notice).toHaveTextContent(
			"The list is cut short. Your provider can see all of it.",
		);
		expect(pageText()).not.toMatch(/shell output/i);
	});

	it("sums up a checked run", async () => {
		const { server } = createServer(
			checked({
				packages_affected: ["nginx", "nginx-common"],
				reboot_policy: "if_required",
			}),
		);
		await openRun(server);
		const card = screen.getByRole("region", {
			name: "Review before approving",
		});
		for (const line of [
			"You asked for this patch.",
			"1 package will be installed.",
			"Checked first: it will also install 1 other package.",
			"PatchMon reboots the host after patching if a reboot is needed.",
		]) {
			expect(within(card).getByText(line)).toBeVisible();
		}
		expect(pageText()).not.toMatch(/\bpolic(y|ies)\b/i);
	});

	it("does not promise a list for a Proxmox host that was not checked", async () => {
		const { server } = createServer(
			own({
				status: "pending_approval",
				triggered_by_username: "alex",
				approval: CAN,
				hosts: { friendly_name: "pve", os_type: "Proxmox VE" },
			}),
		);
		await openRun(server);
		expect(screen.getByText("alex asked for this patch.")).toBeVisible();
		expect(screen.getByText(/can also remove packages/)).toBeVisible();
	});

	it.each([
		["staff_approval_required", SECOND],
		["approver_is_requester", SECOND],
		["window_closed", /can no longer start/],
		["unknown", /could not check who may approve/],
	])("explains why it cannot be approved: %s", async (reason, text) => {
		const { server } = createServer(checked({ approval: cannot(reason) }));
		await openRun(server);
		const card = screen.getByRole("region", { name: "Waiting for approval" });
		expect(within(card).getByText(text)).toBeVisible();
		expect(actions()).toEqual(["Decline"]);
	});
});

it.each(["validated", "pending_approval", "pending_validation"])(
	"offers nothing on a %s run once the right is gone",
	async (status) => {
		const { server } = createServer(
			checked({ status, approval: cannot("no_permission") }),
		);
		await openRun(server);
		expect(
			screen.getByText(
				"Your access has changed. Load the page again to see what you can do.",
			),
		).toBeVisible();
		expect(actions()).toEqual([]);
		expect(screen.queryByText(NOT_YOURS)).toBeNull();
	},
);

describe("acting on a run", () => {
	it("approves and opens the new run", async () => {
		const { server, sent } = createServer(checked(), {
			answers: {
				"POST /patching/runs/r7/approve": {
					status: 200,
					data: { patch_run_id: "r8" },
				},
			},
		});
		await openRun(server);
		press("Approve and patch");
		await waitFor(() => expect(address()).toBe("/patching/runs/r8"));
		expect(sent).toEqual([["POST /patching/runs/r7/approve", {}]]);
	});

	it("declines with a reason", async () => {
		const { server, sent } = createServer(checked(), {
			answers: {
				"POST /patching/runs/r7/decline": {
					status: 200,
					data: { status: "declined" },
				},
			},
		});
		await openRun(server);
		press("Decline");
		expect(
			dialog().getByRole("button", { name: "Decline run" }),
		).toBeDisabled();
		fireEvent.change(dialog().getByLabelText("Reason"), {
			target: { value: "  After Friday " },
		});
		fireEvent.click(dialog().getByRole("button", { name: "Decline run" }));
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
		expect(sent).toEqual([
			["POST /patching/runs/r7/decline", { reason: "After Friday" }],
		]);
	});

	it.each([
		["running", {}, /that step runs to its end first/],
		["scheduled", {}, /will not start/],
		["running", { dry_run: true }, /only a check/],
	])("stops a %s run after asking", async (status, over, text) => {
		const { server, sent } = createServer(own({ status, ...over }), {
			answers: {
				"POST /patching/runs/r7/stop": { status: 200, data: { ok: true } },
			},
		});
		await openRun(server);
		press("Stop run");
		expect(dialog().getByText(text)).toBeVisible();
		fireEvent.click(dialog().getByRole("button", { name: "Go back" }));
		await settle();
		expect(sent).toEqual([]);
		press("Stop run");
		fireEvent.click(dialog().getByRole("button", { name: "Stop run" }));
		expect(await screen.findByText("Run stopped")).toBeInTheDocument();
		expect(sent.map(([route]) => route)).toEqual([
			"POST /patching/runs/r7/stop",
		]);
	});

	it.each([
		["a new run", 200, { patch_run_id: "r8", queued: true }, "Patch requested"],
		[
			"the run that already is the retry",
			409,
			{ code: "already_retried", patch_run_id: "r8", error: "x" },
			"This run was already retried",
		],
	])("retries and opens %s", async (_, status, data, text) => {
		const { server } = createServer(own({ status: "failed" }), {
			answers: { "POST /patching/runs/r7/retry": { status, data } },
		});
		await openRun(server);
		press("Retry");
		await waitFor(() => expect(address()).toBe("/patching/runs/r8"));
		expect(await screen.findByText(text)).toBeInTheDocument();
	});
});

describe("why a run failed", () => {
	const failed = (cause, over = {}) =>
		own({
			status: "failed",
			failure: { cause, evidence: "error processing package HOST-TEXT" },
			...over,
		});
	const LOCKED =
		/^Likely cause: Another update was already running on the host/;

	it.each([
		["package_manager_locked", LOCKED],
		[
			"install_script_failed",
			"Likely cause: A package's install script failed.",
		],
	])("says so in fixed words: %s", async (cause, text) => {
		const { server } = createServer(failed(cause));
		await openRun(server);
		expect(screen.getByText(text)).toBeVisible();
		expect(actions()).toEqual(["Retry"]);
		expect(pageText()).not.toContain("HOST-TEXT");
	});

	it.each([
		["the server does not know", failed("unknown"), MAY_ACT],
		["the word is new", failed("SOMETHING NEW"), MAY_ACT],
		["there is none", failed(undefined, { failure: null }), MAY_ACT],
		[
			"the provider started the run",
			failed("disk_full", { triggered_by_username: null }),
			MAY_ACT,
		],
		["the user may not patch", failed("disk_full"), VIEW_ALL],
	])("says nothing when %s", async (_, theRun, permissions) => {
		const { server } = createServer(theRun, { permissions });
		await openRun(server);
		expect(pageText()).not.toMatch(/likely cause|SOMETHING NEW|HOST-TEXT/i);
	});
});

describe("a run that waits for the provider", () => {
	it.each(["pending_approval", "validated"])(
		"shows the answer to a %s run without a reload",
		async (status) => {
			vi.useFakeTimers({ shouldAdvanceTime: true });
			const theRun = own({
				status,
				approval: cannot("staff_approval_required"),
			});
			const { server } = createServer(theRun);
			await openRun(server);
			expect(screen.getByText(SECOND)).toBeVisible();
			Object.assign(theRun, { status: "declined", approval: null });
			await act(() => vi.advanceTimersByTimeAsync(16 * 1000));
			expect(screen.getByText(DECLINED)).toBeVisible();
			expect(actions()).toEqual([]);
		},
	);
});

describe("a refused action is a calm note", () => {
	const REFUSED = [
		["not_your_run", NOT_YOURS],
		["staff_approval_required", SECOND],
		["approver_is_requester", SECOND],
	];

	it.each([
		["approve", "Approve and patch", checked()],
		["stop", "Stop run", own({ status: "running" })],
		["retry", "Retry", own({ status: "failed" })],
		["decline", "Decline", checked()],
	])("%s", async (action, name, theRun) => {
		for (const [code, text] of REFUSED) {
			const { server } = createServer(theRun, {
				answers: {
					[`POST /patching/runs/r7/${action}`]: {
						status: 403,
						data: { code, error: "SERVER TEXT" },
					},
				},
			});
			const view = await openRun(server);
			press(name);
			if (action === "stop") {
				fireEvent.click(dialog().getByRole("button", { name }));
			}
			if (action === "decline") {
				fireEvent.change(dialog().getByLabelText("Reason"), {
					target: { value: "No" },
				});
				fireEvent.click(dialog().getByRole("button", { name: "Decline run" }));
			}
			const note = await screen.findByText(text);
			const box = note.closest('[role="status"]') ?? note;
			expect(box.outerHTML).not.toMatch(/danger/);
			expect(screen.queryByRole("alert")).toBeNull();
			expect(pageText()).not.toContain("SERVER TEXT");
			expect(address()).toBe("/patching/runs/r7");
			view.unmount();
		}
	});
});

describe("the right to patch is taken away while the page is open", () => {
	const CHANGED =
		"Your access has changed. Load the page again to see what you can do.";
	it.each([
		["stop", "Stop run", own({ status: "running" }), 403, {}],
		["retry", "Retry", own({ status: "failed" }), 403, {}],
		[
			"approve",
			"Approve and patch",
			checked(),
			409,
			{ code: "access_changed" },
		],
		["decline", "Decline", checked(), 403, {}],
	])(
		"%s is refused once and every button goes",
		async (action, name, theRun, status, data) => {
			const { server } = createServer(theRun, {
				answers: { [`POST /patching/runs/r7/${action}`]: { status, data } },
			});
			await openRun(server);
			press(name);
			if (action === "stop")
				fireEvent.click(dialog().getByRole("button", { name }));
			if (action === "decline") {
				fireEvent.change(dialog().getByLabelText("Reason"), {
					target: { value: "No" },
				});
				fireEvent.click(dialog().getByRole("button", { name: "Decline run" }));
				expect(await dialog().findByText(CHANGED)).toBeVisible();
				fireEvent.click(dialog().getByRole("button", { name: "Cancel" }));
			}
			await waitFor(() => expect(actions()).toEqual([]));
			expect(screen.getAllByText(CHANGED)).toHaveLength(1);
		},
	);
});

it("offers no Approve on a run that reboots to someone who may not reboot", async () => {
	const { server } = createServer(
		checked({
			reboot_policy: "always",
			approval: cannot("reboot_permission_required"),
		}),
	);
	await openRun(server);
	expect(actions()).toEqual(["Decline"]);
	expect(screen.getByText("Your account may not reboot hosts.")).toBeVisible();
});

it("keeps the decline text when a refresh fails, and drops a run that is gone", async () => {
	let status = 200;
	const server = createMspServer({
		permissions: MAY_ACT,
		answer: (route) =>
			route === "GET /patching/runs/r7"
				? { status, data: status === 200 ? checked() : { error: "x" } }
				: undefined,
	});
	await openRun(server);
	press("Decline");
	fireEvent.change(dialog().getByLabelText("Reason"), {
		target: { value: "Not this week" },
	});
	const refresh = screen.getByRole("button", {
		name: "Refresh this run",
		hidden: true,
	});
	status = 500;
	fireEvent.click(refresh);
	await settle();
	expect(dialog().getByLabelText("Reason")).toHaveValue("Not this week");
	status = 404;
	await waitFor(() => expect(refresh).toBeEnabled());
	fireEvent.click(refresh);
	expect(
		await screen.findByText("This patch run could not be found."),
	).toBeVisible();
});

it.each([
	["approve", checked(), ["Decline"]],
	["retry", own({ status: "failed" }), ["Retry"]],
])(
	"says when the window opens before a client can %s",
	async (_, theRun, names) => {
		const { server } = createServer({
			...theRun,
			maintenance_window: { open: false, opens_at: "2027-01-03T02:00:00Z" },
		});
		await openRun(server);
		expect(actions()).toEqual(names);
		expect(screen.getByText(/is closed\. It opens .*2027/)).toBeVisible();
		if (names[0] === "Retry")
			expect(screen.getByRole("button", { name: "Retry" })).toBeDisabled();
	},
);

it.each([
	["never", false],
	["if_required", true],
])(
	"says that a reboot after the run can come after the window, policy %s",
	async (reboot_policy, said) => {
		const { server } = createServer({
			...checked({ reboot_policy }),
			maintenance_window: { open: true, closes_at: "2027-01-03T03:00:00Z" },
		});
		await openRun(server);
		const line = screen.getByText(
			/It has to start before the maintenance window/,
		);
		expect(/The reboot after it can come later/.test(line.textContent)).toBe(
			said,
		);
	},
);

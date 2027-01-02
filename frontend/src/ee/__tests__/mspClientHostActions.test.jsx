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
import {
	createMspServer,
	hostDetail,
	MAY_ACT,
	run,
	VIEW_ALL,
} from "./mspServer";

vi.mock("canvas-confetti", () => ({ default: vi.fn() }));
vi.mock("react-chartjs-2", () => ({
	Bar: () => null,
	Doughnut: () => null,
	Line: () => null,
	Pie: () => null,
}));

const PATCH_ONLY = { ...VIEW_ALL, can_manage_patching: true };
const REBOOT_ONLY = { ...VIEW_ALL, can_reboot_hosts: true };
const HOST = { ...hostDetail, reboot_available: true };

const row = (name, over = {}) => ({
	id: `hp-${name}`,
	package_id: `p-${name}`,
	current_version: "1.0",
	available_version: "1.1",
	needs_update: true,
	packages: { name },
	...over,
});

const windowsHost = (over) => ({
	hostId: "h1",
	currentVersion: "1.0",
	availableVersion: "1.1",
	needsUpdate: true,
	isSecurityUpdate: true,
	...over,
});
const windowsPackages = {
	status: 200,
	data: {
		packages: [
			{ name: "KB5031", packageHosts: [windowsHost({ patchable: true })] },
			{
				name: "Old app",
				packageHosts: [
					windowsHost({ patchable: false, notPatchableReason: "no_winget_id" }),
				],
			},
		],
	},
};

const createServer = ({
	permissions = MAY_ACT,
	host = HOST,
	connected = true,
	answers = {},
	...options
} = {}) => {
	const sent = [];
	const server = createMspServer({
		permissions,
		answer: (route, body) => {
			if (route.startsWith("POST /") && !route.startsWith("POST /auth")) {
				sent.push([route, body]);
				return answers[route];
			}
			if (route === "GET /dashboard/hosts/h1") {
				return { status: 200, data: host };
			}
			if (route === "GET /ws/status/api-1") {
				return { status: 200, data: { data: { connected } } };
			}
			return answers[route];
		},
		...options,
	});
	return { server, sent };
};

const started = (id = "r7", over = {}) => ({
	"POST /patching/trigger": {
		status: 200,
		data: { patch_run_id: id, queued: true },
	},
	[`GET /patching/runs/${id}`]: {
		status: 200,
		data: run({ id, status: "queued", completed_at: null, ...over }),
	},
});

const settle = () =>
	act(async () => {
		await new Promise((resolve) => setTimeout(resolve, 60));
	});
const dialog = () => within(screen.getByRole("dialog"));
const openDialog = async (server, name) => {
	openApp(server, "/hosts/h1");
	const control = await screen.findByRole("button", { name });
	await waitFor(() => expect(control).toBeEnabled());
	fireEvent.click(control);
	return screen.findByRole("dialog");
};

beforeAll(() =>
	Promise.all([pageLoaders.MspClientRoutes(), pageLoaders.PackageDetail()]),
);
beforeEach(() => {
	global.WebSocket.mockClear();
});
afterEach(() => {
	vi.unstubAllGlobals();
});

describe("which buttons a client host has", () => {
	it.each([
		["neither right", VIEW_ALL, []],
		["the right to patch", PATCH_ONLY, ["Patch"]],
		["the right to reboot", REBOOT_ONLY, ["Reboot host"]],
		["both rights", MAY_ACT, ["Patch", "Reboot host"]],
	])("with %s", async (_, permissions, names) => {
		const { server } = createServer({ permissions });
		openApp(server, "/hosts/h1");
		await screen.findByText("Host information");
		await settle();
		expect(
			screen
				.queryAllByRole("button", { name: /^(patch|reboot host)\b/i })
				.map((button) => button.getAttribute("aria-label"))
				.filter((label) => label !== null),
		).toEqual(names);
		expect(server.refused).toEqual([]);
	});

	it("cannot patch without updates or without a connection, and says why", async () => {
		const upToDate = createServer({
			host: { ...HOST, stats: { ...HOST.stats, outdated_packages: 0 } },
		});
		const first = openApp(upToDate.server, "/hosts/h1");
		expect(
			await screen.findByRole("button", {
				name: "Patch (Every package is up to date)",
			}),
		).toBeDisabled();
		first.unmount();

		openApp(createServer({ connected: false }).server, "/hosts/h1");
		expect(
			await screen.findByRole("button", {
				name: "Patch (This host is not connected)",
			}),
		).toBeDisabled();
	});

	it("a read-only host has neither", async () => {
		const { server } = createServer({
			host: { ...HOST, read_only_at: "2026-12-20T09:00:00Z" },
		});
		openApp(server, "/hosts/h1");
		await screen.findByText("This host is read-only");
		await settle();
		expect(
			screen.queryByRole("button", { name: /^(patch$|patch \(|reboot host)/i }),
		).toBeNull();
	});
});

describe("patching a host", () => {
	it("installs all pending updates and opens the run", async () => {
		const { server, sent } = createServer({ answers: started() });
		await openDialog(server, "Patch");
		expect(dialog().getByText(/starts without a check first/)).toBeVisible();
		expect(dialog().queryByRole("switch")).toBeNull();
		fireEvent.click(
			dialog().getByRole("radio", { name: "Reboot if the updates need it" }),
		);
		fireEvent.click(dialog().getByRole("button", { name: "Patch" }));
		await waitFor(() => expect(address()).toBe("/patching/runs/r7"));
		expect(sent).toEqual([
			[
				"POST /patching/trigger",
				{
					host_id: "h1",
					patch_type: "patch_all",
					reboot_policy: "if_required",
				},
			],
		]);
		await settle();
		expect(server.refused).toEqual([]);
		expect(global.WebSocket).not.toHaveBeenCalled();
	});

	it("checks chosen packages first", async () => {
		const { server, sent } = createServer({
			host: { ...HOST, host_packages: [row("curl"), row("openssl")] },
			answers: started("r8", { status: "pending_validation", dry_run: true }),
		});
		await openDialog(server, "Patch");
		fireEvent.click(
			dialog().getByRole("radio", { name: "Only packages I choose" }),
		);
		expect(dialog().getByRole("switch", { name: "Check first" })).toBeChecked();
		expect(
			dialog().getByRole("button", { name: "Start check" }),
		).toBeDisabled();

		const search = dialog().getByLabelText("Search packages");
		fireEvent.change(search, { target: { value: "SSL" } });
		expect(dialog().queryByRole("checkbox", { name: /curl/ })).toBeNull();
		fireEvent.click(dialog().getByRole("checkbox", { name: /openssl/ }));
		expect(fireEvent.keyDown(search, { key: "Enter" })).toBe(false);
		fireEvent.click(dialog().getByRole("button", { name: "Start check" }));
		await waitFor(() => expect(address()).toBe("/patching/runs/r8"));
		expect(sent).toEqual([
			[
				"POST /patching/trigger",
				{
					host_id: "h1",
					patch_type: "patch_package",
					package_names: ["openssl"],
					dry_run: true,
				},
			],
		]);
	});

	it("patches chosen packages without a check when that is switched off", async () => {
		const { server, sent } = createServer({ answers: started() });
		await openDialog(server, "Patch");
		fireEvent.click(
			dialog().getByRole("radio", { name: "Only packages I choose" }),
		);
		fireEvent.click(dialog().getByRole("checkbox", { name: /openssl/ }));
		fireEvent.click(dialog().getByRole("switch", { name: "Check first" }));
		fireEvent.click(dialog().getByRole("button", { name: "Patch" }));
		await waitFor(() => expect(sent).toHaveLength(1));
		expect(sent[0][1]).not.toHaveProperty("dry_run");
	});

	it("offers no check for more packages than the host can check", async () => {
		const names = ["a1", "b2", "c3", "d4", "e5", "f6"];
		const { server } = createServer({
			host: { ...HOST, host_packages: names.map((name) => row(name)) },
		});
		await openDialog(server, "Patch");
		fireEvent.click(
			dialog().getByRole("radio", { name: "Only packages I choose" }),
		);
		for (const name of names.slice(0, 5)) {
			fireEvent.click(
				dialog().getByRole("checkbox", { name: new RegExp(name) }),
			);
		}
		expect(dialog().getByRole("switch")).toBeInTheDocument();
		fireEvent.click(dialog().getByRole("checkbox", { name: /f6/ }));
		expect(dialog().queryByRole("switch")).toBeNull();
		expect(
			dialog().getByText(/A check is possible for up to 5 chosen packages/),
		).toBeVisible();
		expect(dialog().getByRole("button", { name: "Patch" })).toBeEnabled();
	});

	it("can check all updates of a Windows host, and lists only what can be patched", async () => {
		const { server, sent } = createServer({
			host: {
				...HOST,
				os_type: "Windows Server 2022",
				host_packages: [row("KB5031"), row("Old app")],
			},
			answers: {
				...started("r8", { status: "pending_validation", dry_run: true }),
				"GET /packages": windowsPackages,
			},
		});
		await openDialog(server, "Patch");
		fireEvent.click(
			await dialog().findByRole("radio", { name: "Only packages I choose" }),
		);
		expect(dialog().getAllByRole("checkbox")).toHaveLength(1);
		expect(
			dialog().getByRole("checkbox", { name: /KB5031.*Security/ }),
		).toBeInTheDocument();
		fireEvent.click(
			dialog().getByRole("radio", { name: /^All pending updates/ }),
		);
		fireEvent.click(dialog().getByRole("button", { name: "Start check" }));
		await waitFor(() => expect(sent).toHaveLength(1));
		expect(sent[0][1]).toMatchObject({
			patch_type: "patch_all",
			dry_run: true,
		});
	});

	it("says what a patch of all updates takes and leaves out on Windows", async () => {
		const { server } = createServer({
			host: {
				...HOST,
				os_type: "Windows 11",
				patch_all: {
					updates: 1,
					apps: 1,
					left_out: { driver: 1, not_patchable: 1 },
				},
			},
			permissions: { ...MAY_ACT, can_view_packages: true },
			answers: { "GET /packages": windowsPackages },
		});
		await openDialog(server, "Patch");
		await dialog().findByText("2 updates are waiting for it on this host now.");
		await dialog().findByText(
			"1 driver update isn't included. Choose it with “Only packages I choose”.",
		);
		expect(
			dialog().getByText(
				"1 update isn't included, because PatchMon cannot install it on this host.",
			),
		).toBeInTheDocument();
		fireEvent.click(
			dialog().getByRole("radio", { name: /Only packages I choose/ }),
		);
		expect(dialog().queryByText(/driver update/)).toBeNull();
	});

	it("says so when the list of Windows updates does not load", async () => {
		const { server } = createServer({
			host: { ...HOST, os_type: "Windows Server 2022" },
			answers: { "GET /packages": { status: 500, data: { error: "x" } } },
		});
		await openDialog(server, "Patch");
		expect(
			await dialog().findByText(/The list of updates did not load/),
		).toBeVisible();
		expect(dialog().getByRole("button", { name: "Start check" })).toBeEnabled();
	});

	it("offers no choice on Windows to a role without packages", async () => {
		const { server } = createServer({
			permissions: { ...MAY_ACT, can_view_packages: false },
			host: { ...HOST, os_type: "Windows Server 2022" },
			answers: { "GET /packages": windowsPackages },
		});
		await openDialog(server, "Patch");
		await settle();
		expect(dialog().getByText(/^Installs all pending Windows/)).toBeVisible();
		expect(
			dialog().queryByRole("radio", { name: "Only packages I choose" }),
		).toBeNull();
		expect(server.calls).not.toContain("GET /packages");
	});

	it("chooses no packages on Arch Linux", async () => {
		const { server } = createServer({
			host: { ...HOST, package_manager: "pacman" },
		});
		await openDialog(server, "Patch");
		expect(
			dialog().getByText("All pending updates on this host will be installed."),
		).toBeVisible();
		expect(
			dialog().queryByRole("radio", { name: "Only packages I choose" }),
		).toBeNull();
	});

	it("warns that a Proxmox host can lose packages", async () => {
		const { server } = createServer({
			host: { ...HOST, os_type: "Proxmox VE" },
		});
		await openDialog(server, "Patch");
		expect(dialog().getByText(/can also remove packages/)).toBeVisible();
	});

	it.each([
		["without the right to reboot", PATCH_ONLY, HOST, /may not reboot hosts/],
		[
			"on a host that forbids it",
			MAY_ACT,
			{
				...HOST,
				reboot_available: false,
				reboot_unavailable_reason: "policy_forbids",
			},
			/does not allow PatchMon to reboot it/,
		],
	])("never reboots afterwards %s", async (_, permissions, host, text) => {
		const { server, sent } = createServer({
			permissions,
			host,
			answers: started(),
		});
		await openDialog(server, "Patch");
		expect(dialog().getByText(text)).toBeVisible();
		expect(dialog().queryByRole("radio", { name: /reboot/i })).toBeNull();
		fireEvent.click(dialog().getByRole("button", { name: "Patch" }));
		await waitFor(() => expect(sent).toHaveLength(1));
		expect(sent[0][1]).not.toHaveProperty("reboot_policy");
	});
});

describe("rebooting a host", () => {
	it.each([
		["now", null, 0],
		["after a delay", "300", 300],
	])("reboots %s", async (_, delay, seconds) => {
		const { server, sent } = createServer({
			answers: {
				"POST /hosts/h1/reboot": {
					status: 202,
					data: { reboot: { id: "b1" } },
				},
			},
		});
		await openDialog(server, "Reboot host");
		expect(dialog().queryByText(/scheduled time/i)).toBeNull();
		expect(dialog().getByText(/Only your provider can cancel/)).toBeVisible();
		if (delay) {
			fireEvent.change(dialog().getByLabelText("When"), {
				target: { value: delay },
			});
			fireEvent.change(dialog().getByLabelText("Reason (optional)"), {
				target: { value: " New kernel " },
			});
		}
		fireEvent.click(dialog().getByRole("button", { name: "Reboot" }));
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
		expect(
			await screen.findByText("Reboot requested for coastline-web"),
		).toBeInTheDocument();
		expect(sent).toEqual([
			[
				"POST /hosts/h1/reboot",
				{ delay_seconds: seconds, ...(delay && { reason: "New kernel" }) },
			],
		]);
		expect(server.refused).toEqual([]);
	});

	it.each([
		["reboots_disabled", /Reboots are turned off/],
		["policy_forbids", /does not allow PatchMon to reboot it/],
		["agent_update_required", /too old to reboot it/],
		["offline", /not connected/],
	])("explains why a host cannot be rebooted: %s", async (reason, text) => {
		const { server, sent } = createServer({
			connected: false,
			host: {
				...HOST,
				reboot_available: false,
				reboot_unavailable_reason: reason,
				reboot_unavailable_message: "Set allow_reboot in policy.yaml",
			},
		});
		await openDialog(server, "Reboot host");
		expect(dialog().getByText(text)).toBeVisible();
		expect(dialog().queryByRole("button", { name: "Reboot" })).toBeNull();
		expect(pageText()).not.toMatch(/policy|administrator/i);
		expect(sent).toEqual([]);
	});
});

describe("a refused request", () => {
	const refusal = (status, data) => ({
		"POST /patching/trigger": { status, data },
		"POST /hosts/h1/reboot": { status, data },
	});
	const calm = () => {
		const notice = dialog().getByRole("status");
		expect(notice.className).not.toMatch(/danger/);
		expect(dialog().queryByRole("alert")).toBeNull();
		return notice;
	};

	it.each([
		[
			409,
			{ error: "A patch run is already queued on this host." },
			"A patch run is already queued on this host.",
		],
		[
			402,
			{ code: "host_read_only", error: "the plan's host limit is exceeded" },
			"PatchMon cannot do this on this host at the moment. Ask your provider about it.",
		],
		[
			409,
			{ code: "access_changed", error: "x" },
			"Your access has changed. Load the page again to see what you can do.",
		],
		[
			403,
			{ error: "Insufficient permissions" },
			"Your access has changed. Load the page again to see what you can do.",
		],
		[404, { error: "Host not found" }, /no longer there/],
		[
			500,
			{ error: "pq: x" },
			"Could not start the patch. Try again in a moment.",
		],
	])("patch %s %o", async (status, data, text) => {
		const { server } = createServer({ answers: refusal(status, data) });
		await openDialog(server, "Patch");
		fireEvent.click(dialog().getByRole("button", { name: "Patch" }));
		await dialog().findByRole("status");
		expect(calm()).toHaveTextContent(text);
		expect(address()).toBe("/hosts/h1");
	});

	it("reboot", async () => {
		const { server } = createServer({
			answers: refusal(422, {
				code: "reboot_not_permitted",
				error: "Set allow_reboot: true in /etc/patchmon/policy.yaml",
			}),
		});
		await openDialog(server, "Reboot host");
		fireEvent.click(dialog().getByRole("button", { name: "Reboot" }));
		await dialog().findByRole("status");
		expect(calm()).toHaveTextContent("does not allow PatchMon to reboot it");
	});
});

describe("pages that staff use too", () => {
	const BULK =
		/^(patch|reboot(?! pending)|approve|retry|delete|select)\b|patch selected|patch all/i;

	it.each([
		"/",
		"/hosts",
		"/packages",
		"/packages?host=h1",
		"/packages/p1",
		"/patching",
	])("%s offers nothing for several hosts at once", async (path) => {
		const { server } = createServer();
		openApp(server, path);
		await screen.findAllByTestId("client-name");
		await settle();
		await settle();
		const names = screen
			.queryAllByRole("button")
			.map(
				(button) =>
					button.getAttribute("aria-label") || button.textContent.trim(),
			);
		expect(names.length).toBeGreaterThan(0);
		expect(names.filter((name) => BULK.test(name))).toEqual([]);
		expect(screen.queryAllByRole("checkbox")).toEqual([]);
		expect(server.refused).toEqual([]);
		expect(global.WebSocket).not.toHaveBeenCalled();
	});
});

describe("a host with a maintenance window", () => {
	const closed = {
		open: false,
		opens_at: "2027-01-03T02:00:00Z",
		closes_at: "2027-01-03T03:00:00Z",
	};
	it("only checks while the window is closed, and says when it opens", async () => {
		const { server, sent } = createServer({
			host: {
				...HOST,
				os_type: "Windows Server 2022",
				maintenance_window: closed,
			},
			answers: started("r8", { status: "pending_validation", dry_run: true }),
		});
		await openDialog(server, "Patch");
		expect(dialog().getByText(/is closed\. It opens .*27/)).toBeVisible();
		expect(
			dialog().getByRole("switch", { name: /Check first/ }),
		).toBeDisabled();
		fireEvent.click(dialog().getByRole("button", { name: "Start check" }));
		await waitFor(() => expect(sent).toHaveLength(1));
		expect(sent[0][1]).toMatchObject({ dry_run: true });
	});

	it("does not offer a reboot while the window is closed", async () => {
		const { server } = createServer({
			host: { ...HOST, maintenance_window: closed },
		});
		await openDialog(server, "Reboot host");
		expect(dialog().getByText(/is closed\. It opens .*27/)).toBeVisible();
		expect(dialog().queryByRole("button", { name: "Reboot" })).toBeNull();
	});
});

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
	CLIENT_USER,
	createMspServer,
	HIDDEN_TEXT,
	MENU_OUTDATED_COUNT,
} from "./mspServer";

vi.mock("canvas-confetti", () => ({ default: vi.fn() }));
vi.mock("react-chartjs-2", () => ({
	Bar: () => null,
	Doughnut: () => null,
	Line: () => null,
	Pie: () => null,
}));

const CLOSED_CONTROLS =
	/^(add host|export|links|search$|fetch report|patch all|patch$|approve|skip & patch|retry|decline|stop run|delete|reboot (?!pending|required)|view host credentials|deploy agent|refresh agent|scan now|scan this host|load full advisory|open in proxmox|subscribe)/i;
const CLOSED_TEXT = [
	/licen[cs]e/i,
	/compliance/i,
	/docker/i,
	/\bpolic(y|ies)\b/i,
	/\bnotes\b/i,
	/terminal/i,
	/\balerts?\b/i,
	/(?<!source )repositories/i,
	/calendar/i,
	/\bMCP\b/,
	/newsletter/i,
	/discord/i,
	/API tokens?/i,
	/allowance/i,
];

const MENU_OUTDATED_TEXT = new RegExp(
	`${MENU_OUTDATED_COUNT}|${MENU_OUTDATED_COUNT.toLocaleString()}`,
);

const settle = async () => {
	await act(async () => {
		await new Promise((resolve) => setTimeout(resolve, 60));
	});
};

const expectOnlyOpenThings = (server) => {
	expect(server.refused).toEqual([]);
	expect(global.WebSocket).not.toHaveBeenCalled();
	const names = [
		...document.querySelectorAll('button, a, [role="menuitem"]'),
	].map(
		(element) =>
			element.getAttribute("aria-label") || element.textContent.trim(),
	);
	expect(names.filter((name) => CLOSED_CONTROLS.test(name))).toEqual([]);
	const text = pageText();
	expect(CLOSED_TEXT.filter((closed) => closed.test(text))).toEqual([]);
	expect(text).not.toContain(HIDDEN_TEXT);
	expect(text).not.toMatch(MENU_OUTDATED_TEXT);
	expect(screen.queryByText(/could not load|error loading/i)).toBeNull();
};

const openEveryTab = async (server, label) => {
	await screen.findAllByTestId("client-name");
	const nav = await screen.findByRole("navigation", { name: label });
	const names = within(nav)
		.getAllByRole("button")
		.map((tab) => tab.textContent);
	for (const name of names) {
		const strip = screen.getByRole("navigation", { name: label });
		fireEvent.click(within(strip).getByRole("button", { name }));
		await settle();
		expectOnlyOpenThings(server);
	}
	return names;
};

beforeAll(() =>
	Promise.all([
		pageLoaders.MspClientRoutes(),
		pageLoaders.PackageDetail(),
		pageLoaders.Profile(),
	]),
);
beforeEach(() => {
	global.WebSocket.mockClear();
});
afterEach(() => {
	vi.unstubAllGlobals();
	vi.useRealTimers();
});

describe("client pages", () => {
	it("dashboard shows the open cards only", async () => {
		const server = createMspServer();
		openApp(server, "/");
		expect(await screen.findByText("OS Distribution")).toBeInTheDocument();
		expect(await screen.findByText("Recent Collection")).toBeInTheDocument();
		await settle();
		expect(screen.queryByText(/package trends/i)).toBeNull();
		expect(screen.queryByText("Users")).toBeNull();
		expect(screen.queryByText("Host Groups")).toBeNull();
		expect(server.calls).not.toContain("GET /dashboard/package-trends");
		expectOnlyOpenThings(server);

		fireEvent.click(screen.getByRole("button", { name: "Edit dashboard" }));
		await settle();
		expectOnlyOpenThings(server);
	});

	it("dashboard without hosts points to the provider", async () => {
		const server = createMspServer({ hosts: [] });
		openApp(server, "/");
		expect(
			await screen.findByText(
				"Your provider has not shared any hosts with you yet.",
			),
		).toBeInTheDocument();
		await settle();
		expectOnlyOpenThings(server);
	});

	it("hosts list keeps its filters and loses the closed columns", async () => {
		const server = createMspServer();
		openApp(server, "/hosts?action=add");
		expect(
			(await screen.findAllByText("coastline-web")).length,
		).toBeGreaterThan(0);
		await settle();
		expect(screen.queryByRole("dialog")).toBeNull();
		expectOnlyOpenThings(server);

		fireEvent.click(screen.getByRole("button", { name: "Filters" }));
		expect(
			screen.getByRole("dialog", { name: "Host filters" }),
		).toBeInTheDocument();
		fireEvent.click(screen.getByRole("button", { name: "Columns" }));
		await settle();
		expect(screen.queryByText("Integrations")).toBeNull();
		expect(screen.queryByText("Select")).toBeNull();
		expectOnlyOpenThings(server);
	});

	it("hosts list without hosts points to the provider", async () => {
		const server = createMspServer({ hosts: [] });
		openApp(server, "/hosts");
		expect(
			await screen.findByText(
				"Your provider has not shared any hosts with you yet.",
			),
		).toBeInTheDocument();
		expectOnlyOpenThings(server);
	});

	it("host page has overview, packages, patch history and CVEs", async () => {
		const server = createMspServer();
		openApp(server, "/hosts/h1");
		expect(await screen.findByText("Host information")).toBeInTheDocument();
		expect(await openEveryTab(server, "Host sections")).toEqual([
			"Overview",
			"Packages",
			"Patch history",
			"Vulnerabilities",
		]);
		expect(screen.queryByText("What to do on this host")).toBeNull();
		expect(screen.getByRole("region", { name: "Firewall" })).toBeVisible();
		expect(screen.queryByRole("region", { name: "Users" })).toBeNull();
		expect(screen.queryByRole("region", { name: "Blind spots" })).toBeNull();
		fireEvent.click(
			screen.getAllByRole("button", { name: /CVE-2026-0001/ })[0],
		);
		expect(await screen.findByRole("dialog")).toBeInTheDocument();
		await settle();
		expect(screen.queryByText("Full advisory")).toBeNull();
		expectOnlyOpenThings(server);
	});

	it.each(["notes", "terminal", "activity", "policy", "compliance"])(
		"host page opens the overview for ?tab=%s",
		async (tab) => {
			const server = createMspServer();
			openApp(server, `/hosts/h1?tab=${tab}`);
			expect(await screen.findByText("Host information")).toBeInTheDocument();
			await settle();
			expectOnlyOpenThings(server);
		},
	);

	it("host page follows the modules and the role", async () => {
		const server = createMspServer({
			pmvas: false,
			permissions: { can_view_hosts: true },
		});
		openApp(server, "/hosts/h1");
		expect(await openEveryTab(server, "Host sections")).toEqual([
			"Overview",
			"Patch history",
		]);
	});

	it("says so when a host is not there", async () => {
		const server = createMspServer();
		openApp(server, "/hosts/other");
		expect(
			await screen.findByText("This host could not be found."),
		).toBeInTheDocument();
		expect(server.refused).toEqual([]);
	});

	it("packages list and package page", async () => {
		const server = createMspServer();
		const { unmount } = openApp(server, "/packages?host=h1");
		expect((await screen.findAllByText("openssl")).length).toBeGreaterThan(0);
		await settle();
		expectOnlyOpenThings(server);
		unmount();

		openApp(server, "/packages/p1");
		expect(await screen.findByText("noble-security")).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "noble-security" })).toBeNull();
		fireEvent.click(screen.getByRole("button", { name: "Activity" }));
		await settle();
		expectOnlyOpenThings(server);
	});

	it("packages page makes no closed call for a packages-only role", async () => {
		const server = createMspServer({
			permissions: { can_view_packages: true },
		});
		openApp(server, "/");
		expect((await screen.findAllByText("openssl")).length).toBeGreaterThan(0);
		expect(address()).toBe("/packages");
		await settle();
		expectOnlyOpenThings(server);
	});

	it("patching lists the runs without any action", async () => {
		const server = createMspServer();
		openApp(server, "/patching?tab=policies");
		expect(
			(await screen.findAllByText("coastline-web")).length,
		).toBeGreaterThan(0);
		await settle();
		expectOnlyOpenThings(server);
		expect(
			screen.queryByRole("navigation", { name: "Patching sections" }),
		).toBeNull();
		expect(screen.queryByText("Needs your approval.")).toBeNull();
		expect(screen.queryAllByRole("button", { name: /select/i })).toEqual([]);
	});

	it("run detail shows status, packages and times without output", async () => {
		const server = createMspServer();
		openApp(server, "/patching/runs/r1");
		expect(
			await screen.findByText("Output is not shown to client accounts."),
		).toBeInTheDocument();
		expect(screen.getByText("Packages (2)")).toBeInTheDocument();
		expect(screen.getAllByText("Update one").length).toBeGreaterThan(0);
		expect(screen.getByText("Started")).toBeInTheDocument();
		await settle();
		expectOnlyOpenThings(server);
	});

	it("a running run opens no live stream", async () => {
		const server = createMspServer();
		openApp(server, "/patching/runs/r9");
		expect(
			await screen.findByText("Output is not shown to client accounts."),
		).toBeInTheDocument();
		await settle();
		expectOnlyOpenThings(server);
	});

	it("vulnerabilities has the four open tabs", async () => {
		const server = createMspServer();
		openApp(server, "/vulnerabilities?tab=scans");
		expect(await openEveryTab(server, "Vulnerability sections")).toEqual([
			"CVEs",
			"Packages",
			"Hosts",
			"Exposure",
		]);
		expect(screen.getByRole("button", { name: /^Ports/ })).toBeVisible();
		expect(screen.queryByRole("button", { name: /^Users/ })).toBeNull();
	});

	it("own profile leaves out connections, tokens, feeds and AI", async () => {
		const server = createMspServer();
		openApp(server, "/settings/profile?tab=connections");
		expect(await openEveryTab(server, "Profile sections")).toEqual([
			"Profile",
			"Password",
			"Multi-factor",
			"Sessions",
			"Trusted devices",
		]);
	});

	it("own username and email are read-only, names stay editable", async () => {
		const server = createMspServer();
		openApp(server, "/settings/profile");
		const username = await screen.findByLabelText("Username");
		const email = screen.getByLabelText("Email Address");
		for (const field of [username, email]) {
			expect(field).toHaveAttribute("readonly");
			expect(field).toHaveAccessibleDescription(
				"Ask your provider to change this.",
			);
		}
		expect(username).toHaveValue(CLIENT_USER.username);
		expect(email).toHaveValue(CLIENT_USER.email);

		const sent = [];
		server.state.answer = (route, body) => {
			if (route !== "PUT /auth/profile") return undefined;
			sent.push(body);
			return { status: 200, data: { user: { ...CLIENT_USER, ...body } } };
		};
		fireEvent.change(screen.getByLabelText("First Name"), {
			target: { value: "Samira" },
		});
		fireEvent.click(screen.getByRole("button", { name: "Save Changes" }));
		expect(
			await screen.findByText("Profile updated successfully!"),
		).toBeInTheDocument();
		expect(sent).toEqual([
			{ first_name: "Samira", last_name: CLIENT_USER.last_name },
		]);
	});

	it("shows why the server refused a profile change", async () => {
		const server = createMspServer();
		openApp(server, "/settings/profile");
		await screen.findByLabelText("Username");
		const error =
			"Your username and email are managed by your provider. Ask them to change it.";
		server.state.answer = (route) =>
			route === "PUT /auth/profile" && {
				status: 403,
				data: { error, code: "managed_by_provider" },
			};
		fireEvent.click(screen.getByRole("button", { name: "Save Changes" }));
		expect(await screen.findByText(error)).toBeInTheDocument();
		expect(screen.queryByText(/access is currently unavailable/i)).toBeNull();
	});

	it("first password text leaves out feeds and AI", async () => {
		const server = createMspServer({
			user: { ...CLIENT_USER, can_set_first_password: true },
		});
		openApp(server, "/settings/profile?tab=password");
		expect(
			await screen.findByText(/removes your remembered devices\.$/),
		).toBeInTheDocument();
		await settle();
		expectOnlyOpenThings(server);
	});

	it.each([
		"/",
		"/hosts",
		"/hosts/h1",
		"/packages",
		"/patching",
		"/patching/runs/r9",
		"/vulnerabilities",
		"/settings/profile",
	])("%s stays quiet on closed routes while it polls", async (path) => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		const server = createMspServer();
		openApp(server, path);
		await waitFor(() =>
			expect(screen.getAllByTestId("client-name").length).toBeGreaterThan(0),
		);
		const before = server.calls.length;
		await act(async () => {
			await vi.advanceTimersByTimeAsync(70 * 1000);
		});
		fireEvent.keyDown(document.body, { key: "r" });
		fireEvent.keyDown(document.body, { key: "k", ctrlKey: true });
		await act(async () => {
			await vi.advanceTimersByTimeAsync(1000);
		});
		expect(server.calls.length).toBeGreaterThan(before);
		expect(screen.queryByRole("dialog")).toBeNull();
		expect(server.refused).toEqual([]);
	});
});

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
	hostDetail,
	hostRow,
	MENU_OUTDATED_COUNT,
	pkg,
	run,
	vulnHost,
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
	/(?<!source |fix not in your )repositories/i,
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

const selectionBoxes = () =>
	[
		...document.querySelectorAll(
			'input[type="checkbox"], button svg.lucide-square, button svg.lucide-square-check-big',
		),
	].filter((box) => !box.closest("[hidden]"));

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
	expect(selectionBoxes()).toEqual([]);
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

const answering = (path, data) => (route) =>
	route === `GET ${path}` && { status: 200, data };

const BLANK_HOST = {
	notes: null,
	docker_enabled: false,
	compliance_enabled: false,
	auto_update: false,
	policy: null,
};

describe("values the server leaves blank for clients", () => {
	const READ_ONLY = { read_only_at: "2026-12-20T09:00:00Z" };
	const PLAN_TEXT = /\b(plan|limit|licen[cs]e|raised)\b/i;

	it("a read-only host has a notice in the client's own words", async () => {
		const server = createMspServer();
		server.state.answer = answering("/dashboard/hosts/h1", {
			...hostDetail,
			...READ_ONLY,
		});
		openApp(server, "/hosts/h1");
		const title = await screen.findByText("This host is read-only");
		expect(title.closest('[role="status"]')).toHaveTextContent(
			"The data on this page is from its last accepted report. Ask your provider about it.",
		);
		fireEvent.focus(screen.getByRole("button", { name: "Read-only" }));
		expect(await screen.findByRole("tooltip")).toHaveTextContent(
			"Ask your provider about it.",
		);
		await settle();
		expect(screen.queryByText("Reporting")).toBeNull();
		expect(pageText()).not.toMatch(PLAN_TEXT);
		expectOnlyOpenThings(server);
	});

	it("the hosts list explains read-only and refused reports the same way", async () => {
		const server = createMspServer({
			hosts: [
				{ ...hostRow, ...READ_ONLY },
				{
					...hostRow,
					id: "h2",
					api_id: "api-2",
					friendly_name: "coastline-db",
					report_rejected_at: "2026-12-21T09:00:00Z",
					report_rejected_reason: null,
				},
			],
		});
		openApp(server, "/hosts");
		for (const [name, text] of [
			["Read-only", "Its data is from its last accepted report."],
			["Report rejected", "so its package data is out of date."],
		]) {
			const pills = await screen.findAllByRole("button", { name });
			for (const pill of pills) {
				fireEvent.focus(pill);
				const tooltip = await screen.findByRole("tooltip");
				expect(tooltip).toHaveTextContent(text);
				expect(tooltip).toHaveTextContent("Ask your provider about it.");
				expect(tooltip.textContent).not.toMatch(PLAN_TEXT);
				expect(tooltip.textContent).not.toMatch(/larger than/);
				fireEvent.blur(pill);
			}
		}
	});

	it.each([
		["yes", true],
		["an empty entry", [{}]],
		["details", [{ collector: "users", error: HIDDEN_TEXT }]],
	])(
		"warns about failed checks without details, sent as %s",
		async (_, sent) => {
			const server = createMspServer();
			server.state.answer = answering("/vulnerabilities/hosts/h1", {
				host: vulnHost,
				collector_errors: sent,
			});
			openApp(server, "/hosts/h1?tab=vulnerabilities");
			expect(
				await screen.findByText(
					"Some checks could not run on this host, so this section may be incomplete.",
				),
			).toBeInTheDocument();
			expect(screen.queryByText(/Blind spots/)).toBeNull();
			await settle();
			expectOnlyOpenThings(server);
		},
	);

	it.each([false, [], undefined])(
		"does not warn when no check failed (%s)",
		async (sent) => {
			const server = createMspServer();
			server.state.answer = answering("/vulnerabilities/hosts/h1", {
				host: vulnHost,
				collector_errors: sent,
			});
			openApp(server, "/hosts/h1?tab=vulnerabilities");
			await screen.findByText("Reachable from the network");
			expect(screen.queryByText(/could not run/)).toBeNull();
		},
	);

	it.each([
		"/vulnerabilities?tab=exposure&section=website",
		"/hosts/h1?tab=vulnerabilities",
	])("shows the first server names without a button on %s", async (page) => {
		const finding = {
			host_id: "h1",
			hostname: "web-01",
			kind: "website",
			ref: "/etc/site.pem",
			severity: "high",
			title: "Certificate expires",
			data: { server_names: ["a.example"], server_names_total: 700 },
		};
		const server = createMspServer();
		const findings = answering("/vulnerabilities/findings", {
			items: [finding],
			next: null,
		});
		const host = answering("/vulnerabilities/hosts/h1", {
			host: vulnHost,
			findings: [finding],
		});
		server.state.answer = (...call) => findings(...call) || host(...call);
		openApp(server, page);
		if (page.startsWith("/hosts"))
			fireEvent.click(await screen.findByRole("button", { name: "1 finding" }));
		expect(
			(await screen.findAllByText(/a\.example and 699 more/)).length,
		).toBeGreaterThan(0);
		expect(screen.queryByRole("button", { name: /names/ })).toBeNull();
	});

	it("does not promise a scan for a host that has none", async () => {
		const server = createMspServer();
		server.state.answer = answering("/vulnerabilities/hosts/h1", {
			host: { ...vulnHost, scanned: false },
		});
		openApp(server, "/hosts/h1?tab=vulnerabilities");
		expect(
			await screen.findByText(/Ask your provider if you expected one\./),
		).toBeInTheDocument();
		expect(pageText()).not.toMatch(/once a day/);
		expect(pageText()).not.toMatch(PLAN_TEXT);
	});

	it("claims nothing about a host that was never scanned", async () => {
		const server = createMspServer();
		server.state.answer = answering("/vulnerabilities/hosts", [
			{
				...vulnHost,
				scanned: false,
				exposed: false,
				firewall: { backend: "", active: false },
			},
			{
				...vulnHost,
				host_id: "h2",
				hostname: "db-01",
				exposed: false,
				firewall: { backend: "none", active: false },
			},
		]);
		openApp(server, "/vulnerabilities?tab=hosts");
		const line = (name) =>
			screen
				.getAllByRole("link", { name })
				.map((link) => link.closest("tr"))
				.find(Boolean);
		await screen.findAllByRole("link", { name: "web-01" });
		const unscanned = within(line("web-01"));
		expect(unscanned.getByText("Not scanned")).toBeInTheDocument();
		expect(unscanned.getByText("Unknown")).toBeInTheDocument();
		expect(unscanned.queryByText("None")).toBeNull();
		expect(unscanned.queryByText("No")).toBeNull();
		const scanned = within(line("db-01"));
		expect(scanned.getByText("None")).toBeInTheDocument();
		expect(scanned.getByText("No")).toBeInTheDocument();
	});

	it("a finished run without output says why it is not shown", async () => {
		const server = createMspServer();
		server.state.answer = answering(
			"/patching/runs/r1",
			run({ status: "failed", shell_output: null, failure: null }),
		);
		openApp(server, "/patching/runs/r1");
		expect(
			await screen.findByText("Output is not shown to client accounts."),
		).toBeInTheDocument();
		await settle();
		expect(pageText()).not.toMatch(/no output/i);
		expect(pageText()).not.toMatch(/approver|not needed/i);
		expectOnlyOpenThings(server);
	});

	it("the run list has no column for who started a run", async () => {
		openApp(createMspServer(), "/patching");
		expect(
			await screen.findByRole("columnheader", { name: "Status" }),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("columnheader", { name: "Initiated by" }),
		).toBeNull();
		for (const label of screen.queryAllByText("Initiated by")) {
			expect(label).not.toBeVisible();
		}
	});

	it("packages have no repositories and no description", async () => {
		const blank = {
			...pkg,
			description: null,
			sourceRepos: [{ repoId: "repo1", repoName: "", repoUrl: "" }],
		};
		const server = createMspServer();
		server.state.answer = (route) => {
			if (route === "GET /packages") {
				return {
					status: 200,
					data: { packages: [blank], pagination: { total: 1, pages: 1 } },
				};
			}
			return answering("/packages/p1", blank)(route);
		};
		const list = openApp(server, "/packages");
		await screen.findAllByText("openssl");
		fireEvent.click(screen.getByRole("button", { name: /columns/i }));
		expect(await screen.findByText("Customize Columns")).toBeInTheDocument();
		expect(pageText()).not.toMatch(/repo|description/i);
		list.unmount();

		openApp(server, "/packages/p1");
		await screen.findAllByText("coastline-web");
		expect(screen.queryByText(/repo/i)).toBeNull();
		expect(screen.queryByText(/description/i)).toBeNull();
		expect(screen.queryByRole("columnheader", { name: /source/i })).toBeNull();
	});

	it("the hosts list ignores a filter on a closed column", async () => {
		const asked = [];
		const server = createMspServer({
			answer: (route, _body, params) => {
				if (route === "GET /dashboard/hosts") asked.push(params);
				return undefined;
			},
		});
		openApp(server, "/hosts?fIntegrations=none&fNotes=x&fOs=ubuntu");
		await screen.findAllByText("coastline-web");
		await settle();
		const names = new Set(asked.flatMap((params) => Object.keys(params)));
		expect(names).toContain("fOs");
		expect(names).not.toContain("fIntegrations");
		expect(names).not.toContain("fNotes");
		expect(pageText()).not.toMatch(/integrations|notes/i);
	});

	it("leaves blank flags out instead of showing them as off", async () => {
		const server = createMspServer({ hosts: [{ ...hostRow, ...BLANK_HOST }] });
		server.state.answer = answering("/dashboard/hosts/h1", {
			...hostDetail,
			...BLANK_HOST,
		});
		const list = openApp(server, "/hosts");
		await screen.findAllByText("coastline-web");
		await settle();
		expect(pageText()).not.toMatch(/integrations|auto.?update|no notes/i);
		expectOnlyOpenThings(server);
		list.unmount();

		openApp(server, "/hosts/h1");
		await screen.findByText("Host information");
		await settle();
		expect(pageText()).not.toMatch(/integrations|auto.?update|no notes/i);
		expect(pageText()).not.toMatch(/reboot hosts permission|administrator/i);
		expectOnlyOpenThings(server);
	});
});

describe("a server that is busy with this client", () => {
	const BUSY = {
		status: 429,
		data: {
			code: "client_busy",
			error: "Too many requests at once. Try again in a moment.",
		},
	};
	const busyFor = (times) => {
		const seen = new Map();
		return (route) => {
			const count = (seen.get(route) ?? 0) + 1;
			seen.set(route, count);
			return /^POST \/auth/.test(route) || count > times ? undefined : BUSY;
		};
	};
	const pass = (ms) =>
		act(async () => {
			await vi.advanceTimersByTimeAsync(ms);
		});

	it.each([
		["/", "OS Distribution"],
		["/hosts", "coastline-web"],
		["/hosts/h1", "Host information"],
		["/hosts/h1?tab=vulnerabilities", "Reachable from the network"],
		["/packages", "openssl"],
		["/packages/p1", "coastline-web"],
		["/patching", "coastline-web"],
		["/patching/runs/r1", "Run summary"],
		["/vulnerabilities", "CVE-2026-0001"],
		["/settings/profile", "Profile Information"],
	])("%s waits and then loads", async (path, text) => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		const server = createMspServer({ answer: busyFor(3) });
		openApp(server, path);
		for (let second = 0; second < 120; second++) {
			await pass(1000);
			expect(pageText()).not.toMatch(
				/too many requests|try again|could not|error loading|failed to|unavailable/i,
			);
		}
		expect(screen.getAllByText(text).length).toBeGreaterThan(0);
		expect(address().startsWith(path)).toBe(true);
	});

	it("sends a write again, and only until it got through", async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		const server = createMspServer();
		openApp(server, "/settings/profile");
		await screen.findByLabelText("Username");
		const busy = busyFor(2);
		server.state.answer = (route) =>
			route === "PUT /auth/profile"
				? (busy(route) ?? { status: 200, data: { user: CLIENT_USER } })
				: undefined;
		fireEvent.click(screen.getByRole("button", { name: "Save Changes" }));
		await pass(20 * 1000);
		expect(
			screen.getByText("Profile updated successfully!"),
		).toBeInTheDocument();
		expect(
			server.calls.filter((call) => call === "PUT /auth/profile"),
		).toHaveLength(3);
	});

	it("does not ask for ever", async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		const server = createMspServer({
			answer: (route) => (route === "GET /patching/runs/r1" ? BUSY : undefined),
		});
		openApp(server, "/patching/runs/r1");
		const asked = () =>
			server.calls.filter((call) => call === "GET /patching/runs/r1").length;
		for (let minute = 0; minute < 5; minute++) await pass(60 * 1000);
		const total = asked();
		expect(total).toBeGreaterThan(8);
		expect(
			screen.getByText("Could not load this patch run"),
		).toBeInTheDocument();
		await pass(5 * 60 * 1000);
		expect(asked()).toBe(total);
	});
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
		fireEvent.click(
			screen.getByRole("button", { name: "All exposure details" }),
		);
		expect(
			await screen.findByRole("region", { name: "Firewall" }),
		).toBeVisible();
		expect(screen.queryByRole("region", { name: "Users" })).toBeNull();
		expect(screen.queryByRole("region", { name: "Blind spots" })).toBeNull();
		fireEvent.click(screen.getByRole("button", { name: "Close" }));
		fireEvent.click(
			screen.getAllByRole("button", { name: /CVE-2026-0001/ })[0],
		);
		expect(await screen.findByRole("dialog")).toBeInTheDocument();
		await settle();
		expect(screen.queryByText("Full advisory")).toBeNull();
		expectOnlyOpenThings(server);
		expect(
			screen.getByText(/^Next: patching, not before Sunday 4 January 2099/),
		).not.toHaveTextContent("policy");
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
		await screen.findAllByText("coastline-web");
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
		expect(address()).toMatch(/^\/patching/);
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

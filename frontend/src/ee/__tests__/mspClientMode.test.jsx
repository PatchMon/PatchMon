import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import {
	act,
	fireEvent,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { pageLoaders, prefetchRoute } from "../../utils/routePrefetch";
import { address, openApp, pageText } from "./mspApp";
import { CLIENT_USER, createMspServer, VIEW_ALL } from "./mspServer";

vi.mock("canvas-confetti", () => ({ default: vi.fn() }));
vi.mock("react-chartjs-2", () => ({
	Bar: () => null,
	Doughnut: () => null,
	Line: () => null,
	Pie: () => null,
}));

beforeAll(() =>
	Promise.all([
		pageLoaders.MspClientRoutes(),
		pageLoaders.PackageDetail(),
		pageLoaders.Profile(),
	]),
);
afterEach(() => {
	vi.unstubAllGlobals();
});

const STAFF = {
	id: "u-staff",
	username: "morgan",
	email: "morgan@msp.example",
	role: "admin",
	accepted_release_notes_versions: [],
};

const menuLinks = async () => {
	await waitFor(() =>
		expect(screen.getAllByTestId("client-name").length).toBeGreaterThan(0),
	);
	const menus = [...document.querySelectorAll(".app-sidebar nav")];
	return menus.map((menu) =>
		within(menu)
			.getAllByRole("link")
			.map((link) => link.getAttribute("href")),
	);
};

const staffPaths = () => {
	const source = readFileSync(resolve(__dirname, "../../App.jsx"), "utf8");
	const settings = source.indexOf('path="/settings"');
	return [...source.matchAll(/\bpath="([^"]+)"/g)]
		.map((match) =>
			match.index > settings && !match[1].startsWith("/")
				? `/settings/${match[1]}`
				: match[1],
		)
		.filter((path) => !path.startsWith("/login"))
		.map((path) => path.replace(/:\w+/g, "x1"));
};

const OPEN_PATHS = [
	"/",
	"/hosts",
	"/hosts/x1",
	"/packages",
	"/packages/x1",
	"/patching",
	"/patching/runs/x1",
	"/vulnerabilities",
	"/settings/profile",
];

describe("client menu", () => {
	it.each([
		[
			"everything on",
			{ permissions: VIEW_ALL, pmvas: true },
			["/", "/hosts", "/packages", "/patching", "/vulnerabilities"],
		],
		[
			"vulnerabilities off",
			{ permissions: VIEW_ALL, pmvas: false },
			["/", "/hosts", "/packages", "/patching"],
		],
		[
			"hosts only",
			{ permissions: { can_view_hosts: true }, pmvas: true },
			["/hosts", "/patching", "/vulnerabilities"],
		],
		[
			"packages only",
			{ permissions: { can_view_packages: true }, pmvas: true },
			["/packages"],
		],
	])("%s", async (_name, options, expected) => {
		const server = createMspServer(options);
		openApp(server, "/");
		const [mobile, desktop] = await menuLinks();
		expect(desktop).toEqual(expected);
		expect(mobile).toEqual([...expected, "/settings/profile"]);
		await waitFor(() => expect(address()).toBe(expected[0]));
		expect(screen.getAllByText("Coastline Cars").length).toBeGreaterThan(0);
		expect(server.refused).toEqual([]);
	});

	it("keeps the main menu on the profile page", async () => {
		openApp(createMspServer(), "/settings/profile");
		const [, desktop] = await menuLinks();
		expect(desktop).toContain("/hosts");
		expect(screen.queryByRole("button", { name: "Main Menu" })).toBeNull();
	});
});

describe("client redirects", () => {
	const closed = staffPaths().filter((path) => !OPEN_PATHS.includes(path));

	it("knows the staff routes", () => {
		expect(closed.length).toBeGreaterThan(35);
		expect(closed).toContain("/settings/clients");
		expect(closed).toContain("/policies/x1");
	});

	it.each([...closed, "/settings/x1", "/no-such-page"])(
		"%s opens the first page",
		async (path) => {
			const server = createMspServer({
				permissions: { can_view_hosts: true },
			});
			openApp(server, path);
			await waitFor(() => expect(address()).toBe("/hosts"));
			await screen.findAllByText("coastline-web");
			expect(server.refused).toEqual([]);
		},
	);

	it("sends a closed page to the profile when the role opens nothing", async () => {
		const server = createMspServer({ permissions: {}, pmvas: true });
		openApp(server, "/vulnerabilities");
		await waitFor(() => expect(address()).toBe("/settings/profile"));
		expect(server.refused).toEqual([]);
	});

	it("does not open Vulnerabilities while the module is off", async () => {
		const server = createMspServer({ pmvas: false });
		openApp(server, "/vulnerabilities");
		await waitFor(() => expect(address()).toBe("/"));
		expect(server.refused).toEqual([]);
	});
});

describe("client prefetch", () => {
	it("prefetches nothing a client may not call", async () => {
		const server = createMspServer();
		openApp(server, "/hosts");
		await menuLinks();
		await act(async () => {
			for (const path of [
				...staffPaths(),
				"/?tab=alerts",
				"/?tab=compliance",
				"/?tab=vulnerabilities",
				"/reporting?tab=alerts",
			]) {
				prefetchRoute(path);
			}
			await new Promise((done) => setTimeout(done, 50));
		});
		expect(server.refused).toEqual([]);
		expect(server.calls).toContain("GET /dashboard/stats");
	});
});

describe("client access refused", () => {
	const REFUSED = "Access is currently unavailable";

	const expectRefusedPage = async () => {
		expect(await screen.findByText(REFUSED)).toBeInTheDocument();
		expect(pageText()).toContain("contact your provider");
		expect(pageText()).not.toMatch(/licen[cs]e/i);
		expect(screen.queryAllByRole("link")).toEqual([]);
	};

	it("shows the page on start and signs out to the login page", async () => {
		const server = createMspServer({ licensed: false });
		openApp(server, "/hosts");
		await expectRefusedPage();
		server.state.answer = (route) =>
			route === "GET /auth/profile" && {
				status: 401,
				data: { error: "Signed out" },
			};
		fireEvent.click(screen.getByRole("button", { name: "Sign out" }));
		await waitFor(() => expect(address()).toBe("/login"));
		expect(server.calls).toContain("POST /auth/logout");
		expect(screen.queryByText(REFUSED)).toBeNull();
	});

	it("shows the page when access ends while signed in", async () => {
		const server = createMspServer();
		const { client } = openApp(server, "/hosts");
		await screen.findAllByText("coastline-web");
		server.state.licensed = false;
		await act(async () => {
			await client.invalidateQueries();
		});
		await expectRefusedPage();
	});

	describe("an account that nobody has assigned", () => {
		const WAITING = "Your account is waiting for access";

		const expectWaitingPage = async () => {
			expect(await screen.findByText(WAITING)).toBeInTheDocument();
			expect(pageText()).toContain(
				"Your provider has to give this account access first. Ask them, then sign in again.",
			);
			expect(pageText()).not.toMatch(/licen[cs]e|client/i);
			expect(screen.queryByText(REFUSED)).toBeNull();
			expect(screen.queryAllByRole("link")).toEqual([]);
			expect(
				screen.getAllByRole("button").map((button) => button.textContent),
			).toEqual(["Check again", "Sign out"]);
		};
		const type = (label, value) =>
			fireEvent.change(screen.getByLabelText(label), { target: { value } });

		const signIn = async () => {
			const server = createMspServer({
				assigned: false,
				answer: (route) =>
					route === "GET /auth/profile" && {
						status: 401,
						data: { error: "Signed out" },
					},
			});
			openApp(server, "/login");
			await screen.findByLabelText(/username or email/i);
			server.state.answer = undefined;
			type(/username or email/i, "sam");
			type(/^password/i, "Secret-1234");
			fireEvent.click(screen.getByRole("button", { name: /^sign in$/i }));
			return server;
		};

		it("sees that it waits, and can sign out", async () => {
			const server = createMspServer({ assigned: false });
			openApp(server, "/hosts");
			await expectWaitingPage();
			server.state.answer = (route) =>
				route === "GET /auth/profile" && {
					status: 401,
					data: { error: "Signed out" },
				};
			fireEvent.click(screen.getByRole("button", { name: "Sign out" }));
			await waitFor(() => expect(address()).toBe("/login"));
			expect(screen.queryByText(WAITING)).toBeNull();
		});

		it("asks the server for nothing while it waits", async () => {
			vi.useFakeTimers({ shouldAdvanceTime: true });
			try {
				const server = await signIn();
				await expectWaitingPage();
				await act(async () => {
					await vi.advanceTimersByTimeAsync(10 * 1000);
				});
				const before = [...server.calls];
				fireEvent.pointerDown(document.body);
				fireEvent.keyDown(document.body, { key: "a" });
				await act(async () => {
					await vi.advanceTimersByTimeAsync(6 * 60 * 1000);
				});
				fireEvent.focus(window);
				document.dispatchEvent(new Event("visibilitychange"));
				await act(async () => {
					await vi.advanceTimersByTimeAsync(1000);
				});
				expect(server.calls).toEqual(before);
				expect(global.WebSocket).not.toHaveBeenCalled();
			} finally {
				vi.useRealTimers();
			}
		});

		it("checks again by loading the page again", async () => {
			openApp(createMspServer({ assigned: false }), "/hosts");
			await expectWaitingPage();
			const reload = vi.fn();
			vi.stubGlobal("location", { ...window.location, reload });
			fireEvent.click(screen.getByRole("button", { name: "Check again" }));
			expect(reload).toHaveBeenCalledOnce();
		});

		it("gets in with a reload once somebody assigned it", async () => {
			const server = createMspServer({ assigned: false });
			const { unmount } = openApp(server, "/hosts");
			await expectWaitingPage();
			unmount();
			server.state.assigned = true;
			openApp(server, "/hosts");
			await screen.findAllByText("coastline-web");
			expect(screen.queryByText(WAITING)).toBeNull();
		});

		it("sees it after signing in with a password", async () => {
			await signIn();
			await expectWaitingPage();
		});

		it("sees it after signing up", async () => {
			const signedOut = (route) =>
				route === "GET /auth/profile" && {
					status: 401,
					data: { error: "Signed out" },
				};
			const server = createMspServer({
				assigned: false,
				answer: (route) =>
					route === "GET /settings/login-settings"
						? {
								status: 200,
								data: { hasAdminUsers: true, signup_enabled: true },
							}
						: signedOut(route),
			});
			openApp(server, "/login");
			fireEvent.click(await screen.findByRole("button", { name: /sign up/i }));
			await screen.findByLabelText(/first name/i);
			server.state.answer = (route) =>
				route === "POST /auth/signup" && {
					status: 201,
					data: { token: "t", user: CLIENT_USER },
				};
			type(/first name/i, "Sam");
			type(/last name/i, "Shore");
			type(/^username/i, "sam");
			type(/^email/i, "sam@coastline.example");
			type(/^password/i, "Secret-1234");
			fireEvent.submit(document.querySelector("form"));
			await expectWaitingPage();
		});
	});

	it("shows the page where client logins do not work at all", async () => {
		const server = createMspServer({
			answer: (route) =>
				route.startsWith("GET /") && {
					status: 403,
					data: { code: "client_scope", error: "no" },
				},
		});
		openApp(server, "/");
		await expectRefusedPage();
		expect(screen.getAllByRole("button")).toHaveLength(1);
	});

	it("leaves other refusals to the page", async () => {
		const server = createMspServer({
			answer: (route) =>
				route === "GET /dashboard/hosts" && {
					status: 403,
					data: { error: "no" },
				},
		});
		openApp(server, "/hosts");
		expect(
			await screen.findByText("Could not load the hosts"),
		).toBeInTheDocument();
		expect(screen.queryByText(REFUSED)).toBeNull();
	});
});

describe("changing user in one tab", () => {
	it.each([
		["somebody else", CLIENT_USER],
		["the same person, now a client user", { ...CLIENT_USER, id: STAFF.id }],
	])("%s never starts with what staff had loaded", async (_, next) => {
		const server = createMspServer({ user: STAFF });
		const { client } = openApp(server, "/");
		const signOut = await screen.findAllByTitle("Sign out");
		client.setQueryData(["hostGroups"], [{ id: "g2", name: "Other client" }]);
		fireEvent.click(signOut[0]);
		await waitFor(() => expect(address()).toBe("/login"));
		expect(client.getQueryData(["hostGroups"])).toBeDefined();

		server.state.user = next;
		fireEvent.change(await screen.findByLabelText(/username or email/i), {
			target: { value: "sam" },
		});
		fireEvent.change(screen.getByLabelText(/^password/i), {
			target: { value: "Secret-1234" },
		});
		fireEvent.click(screen.getByRole("button", { name: /^sign in$/i }));
		await waitFor(() => expect(address()).toBe("/"));
		await screen.findAllByTestId("client-name");
		expect(client.getQueryData(["hostGroups"])).toBeUndefined();
		expect(
			client
				.getQueryCache()
				.getAll()
				.filter((query) => query.queryKey[1] === "entitlements")
				.every((query) => query.state.data === undefined),
		).toBe(true);
	});
});

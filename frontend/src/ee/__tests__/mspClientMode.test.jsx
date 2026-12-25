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

	it("shows the page to a client user without a client", async () => {
		const server = createMspServer({
			answer: (route) =>
				route.startsWith("GET /") && {
					status: 403,
					data: { code: "client_scope", error: "no" },
				},
		});
		openApp(server, "/");
		await expectRefusedPage();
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
		expect(await screen.findByText("Error loading hosts")).toBeInTheDocument();
		expect(screen.queryByText(REFUSED)).toBeNull();
	});
});

describe("changing user in one tab", () => {
	it("a client never starts with what staff had loaded", async () => {
		const server = createMspServer({ user: STAFF });
		const { client } = openApp(server, "/");
		const signOut = await screen.findAllByTitle("Sign out");
		client.setQueryData(["hostGroups"], [{ id: "g2", name: "Other client" }]);
		fireEvent.click(signOut[0]);
		await waitFor(() => expect(address()).toBe("/login"));
		expect(client.getQueryData(["hostGroups"])).toBeDefined();

		server.state.user = CLIENT_USER;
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

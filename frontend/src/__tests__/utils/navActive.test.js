import { describe, expect, it } from "vitest";
import {
	findActiveExpandable,
	isNavChildActive,
	isNavItemActive,
	isPathActive,
} from "../../utils/navActive";

const hostsTab = { name: "Hosts", href: "/compliance?tab=hosts" };
const scanResultsTab = {
	name: "Scan Results",
	href: "/compliance?tab=scan-results",
};
const compliance = {
	href: "/compliance",
	children: [hostsTab, scanResultsTab],
};

describe("isNavChildActive", () => {
	it("marks the default child active when the tab param is absent", () => {
		const location = { pathname: "/compliance", search: "" };
		expect(isNavChildActive(location, compliance, hostsTab)).toBe(true);
		expect(isNavChildActive(location, compliance, scanResultsTab)).toBe(false);
	});

	it("keeps the default child active alongside non-tab params", () => {
		const location = { pathname: "/compliance", search: "?status=failed" };
		expect(isNavChildActive(location, compliance, hostsTab)).toBe(true);
	});

	it("follows an explicit tab param", () => {
		const location = { pathname: "/compliance", search: "?tab=scan-results" };
		expect(isNavChildActive(location, compliance, hostsTab)).toBe(false);
		expect(isNavChildActive(location, compliance, scanResultsTab)).toBe(true);
	});

	it("does not mark children of another page", () => {
		const location = { pathname: "/docker", search: "" };
		expect(isNavChildActive(location, compliance, hostsTab)).toBe(false);
	});

	it("matches a tab carried alongside filter params", () => {
		const location = {
			pathname: "/compliance",
			search: "?tab=scan-results&status=failed",
		};
		expect(isNavChildActive(location, compliance, scanResultsTab)).toBe(true);
		expect(isNavChildActive(location, compliance, hostsTab)).toBe(false);
	});
});

describe("isNavChildActive without a tab", () => {
	const hosts = { name: "Hosts", href: "/hosts" };
	const repos = { name: "Repos", href: "/repositories" };
	const packages = { name: "Packages", href: "/packages" };
	const inventory = {
		href: "/hosts",
		matchPaths: ["/hosts", "/repositories", "/packages"],
		children: [hosts, repos, packages],
	};

	it("matches the exact path", () => {
		const location = { pathname: "/hosts", search: "" };
		expect(isNavChildActive(location, inventory, hosts)).toBe(true);
	});

	it("matches a filtered list URL", () => {
		const location = {
			pathname: "/hosts",
			search: "?filter=offline&group=prod",
		};
		expect(isNavChildActive(location, inventory, hosts)).toBe(true);
	});

	it("matches detail URLs", () => {
		expect(
			isNavChildActive(
				{ pathname: "/hosts/abc", search: "" },
				inventory,
				hosts,
			),
		).toBe(true);
		expect(
			isNavChildActive(
				{ pathname: "/packages/xyz", search: "" },
				inventory,
				packages,
			),
		).toBe(true);
		expect(
			isNavChildActive(
				{ pathname: "/repositories/123", search: "" },
				inventory,
				repos,
			),
		).toBe(true);
	});

	it("does not match an unrelated path", () => {
		const location = { pathname: "/compliance", search: "" };
		expect(isNavChildActive(location, inventory, hosts)).toBe(false);
		expect(
			isNavChildActive({ pathname: "/packages", search: "" }, inventory, hosts),
		).toBe(false);
	});

	it("does not match a path that only shares a prefix", () => {
		const location = { pathname: "/hostsfoo", search: "" };
		expect(isNavChildActive(location, inventory, hosts)).toBe(false);
	});
});

describe("isNavItemActive", () => {
	const inventory = {
		href: "/hosts",
		matchPaths: ["/hosts", "/repositories", "/packages"],
	};

	it("is active on any child base path or sub-path", () => {
		expect(isNavItemActive("/hosts", inventory)).toBe(true);
		expect(isNavItemActive("/repositories/123", inventory)).toBe(true);
		expect(isNavItemActive("/packages", inventory)).toBe(true);
	});

	it("is inactive elsewhere", () => {
		expect(isNavItemActive("/docker", inventory)).toBe(false);
		expect(isNavItemActive("/hostsfoo", inventory)).toBe(false);
	});

	it("falls back to href without matchPaths", () => {
		expect(isNavItemActive("/docker/x", { href: "/docker" })).toBe(true);
		expect(isNavItemActive("/other", { href: "/docker" })).toBe(false);
	});
});

describe("isPathActive", () => {
	it("treats the root as exact only", () => {
		expect(isPathActive("/", "/")).toBe(true);
		expect(isPathActive("/hosts", "/")).toBe(false);
	});
});

describe("findActiveExpandable", () => {
	const navigation = [
		{ name: "Dashboard", href: "/" },
		{
			section: "ASSETS",
			items: [
				{
					name: "Inventory",
					href: "/hosts",
					matchPaths: ["/hosts", "/repositories", "/packages"],
					children: [{ name: "Hosts", href: "/hosts" }],
				},
				{
					name: "Docker",
					href: "/docker",
					children: [{ name: "Stacks", href: "/docker?tab=stacks" }],
				},
			],
		},
		{
			section: "OPERATIONS",
			items: [
				{
					name: "Patching",
					href: "/patching",
					children: [{ name: "Runs & History", href: "/patching?tab=runs" }],
				},
			],
		},
	];

	it("matches Inventory on its base paths and sub-paths", () => {
		for (const path of [
			"/hosts",
			"/hosts/abc",
			"/packages",
			"/repositories/1",
		]) {
			expect(findActiveExpandable(navigation, path)).toBe("Inventory");
		}
	});

	it("matches Docker and Patching", () => {
		expect(findActiveExpandable(navigation, "/docker/containers/x")).toBe(
			"Docker",
		);
		expect(findActiveExpandable(navigation, "/patching")).toBe("Patching");
	});

	it("returns null for unrelated paths", () => {
		expect(findActiveExpandable(navigation, "/")).toBeNull();
		expect(findActiveExpandable(navigation, "/settings/profile")).toBeNull();
		expect(findActiveExpandable(navigation, "/hostsfoo")).toBeNull();
	});
});

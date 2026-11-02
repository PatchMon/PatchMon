import { describe, expect, it } from "vitest";
import { buildAssetNavItems } from "../../utils/navAssets";

const build = (flags = {}, modules = ["docker"]) =>
	buildAssetNavItems({
		canViewHosts: () => !!flags.hosts,
		canViewPackages: () => !!flags.packages,
		canViewReports: () => !!flags.reports,
		canManageHosts: () => !!flags.manage,
		hasModule: (name) => modules.includes(name),
		getRequiredTier: (name) => `tier-${name}`,
	});

const names = (items) => items.map((item) => item.name);

describe("buildAssetNavItems", () => {
	it("returns a flat Packages item for packages only", () => {
		const items = build({ packages: true });
		expect(names(items)).toEqual(["Packages"]);
		expect(items[0].href).toBe("/packages");
		expect(items[0].children).toBeUndefined();
	});

	it("groups Hosts and Repos for hosts only", () => {
		const items = build({ hosts: true });
		expect(names(items)).toEqual(["Inventory"]);
		expect(names(items[0].children)).toEqual(["Hosts", "Repos"]);
	});

	it("groups all three for hosts and packages", () => {
		const items = build({ hosts: true, packages: true });
		expect(names(items[0].children)).toEqual(["Hosts", "Repos", "Packages"]);
		expect(items[0].href).toBe("/hosts");
		expect(items[0].matchPaths).toEqual([
			"/hosts",
			"/repositories",
			"/packages",
		]);
		expect(items[0].hostsBadge).toBe(true);
	});

	it("returns Docker only for reports only", () => {
		expect(names(build({ reports: true }))).toEqual(["Docker"]);
	});

	it("returns nothing without permissions", () => {
		expect(build()).toEqual([]);
	});

	it("places Docker after Inventory", () => {
		const items = build({ hosts: true, packages: true, reports: true });
		expect(names(items)).toEqual(["Inventory", "Docker"]);
	});

	it("carries plan-lock fields when the docker module is missing", () => {
		const [docker] = build({ reports: true }, []);
		expect(docker.lockedModule).toBe("docker");
		expect(docker.lockedTier).toBe("tier-docker");
		const [unlocked] = build({ reports: true });
		expect(unlocked.lockedModule).toBeNull();
		expect(unlocked.lockedTier).toBeNull();
	});

	it("never sets a new flag", () => {
		const items = build({ hosts: true, packages: true, reports: true });
		for (const item of items) {
			expect("new" in item).toBe(false);
			for (const child of item.children ?? []) {
				expect("new" in child).toBe(false);
			}
		}
	});

	it("puts addHost on the Inventory parent following canManageHosts", () => {
		const managed = build({ hosts: true, manage: true });
		expect(managed[0].addHost).toBe(true);
		expect(managed[0].children.some((child) => "addHost" in child)).toBe(false);
		const readOnly = build({ hosts: true });
		expect(readOnly[0].addHost).toBe(false);
	});

	it("never offers addHost for a packages-only user", () => {
		const [packages] = build({ packages: true, manage: true });
		expect(packages.addHost).toBeUndefined();
	});
});

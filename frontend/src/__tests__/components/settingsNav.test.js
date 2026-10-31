import { describe, expect, it } from "vitest";
import {
	buildSettingsNavigation,
	settingsActiveHref,
} from "../../components/settings/settingsNav";

const names = (nav) =>
	Object.fromEntries(nav.map((s) => [s.section, s.items.map((i) => i.name)]));

const flags = (overrides) => ({
	canManageSettings: false,
	canManageHosts: false,
	canViewUsers: false,
	canManageUsers: false,
	hasModule: () => true,
	isAdminMode: false,
	...overrides,
});

describe("buildSettingsNavigation", () => {
	it("gives a full admin all 15 items in 4 sections", () => {
		const nav = buildSettingsNavigation(
			flags({
				canManageSettings: true,
				canManageHosts: true,
				canViewUsers: true,
			}),
		);
		expect(nav.map((s) => s.section)).toEqual([
			"User Management",
			"Hosts Management",
			"Integrations",
			"Server",
		]);
		expect(nav.flatMap((s) => s.items)).toHaveLength(15);
	});

	it("shows Host Groups to a host manager without settings rights", () => {
		expect(
			names(buildSettingsNavigation(flags({ canManageHosts: true }))),
		).toEqual({
			"User Management": ["My Profile"],
			"Hosts Management": ["Host Groups"],
		});
	});

	it("keeps agent items on can_manage_settings", () => {
		const nav = names(
			buildSettingsNavigation(flags({ canManageSettings: true })),
		);
		expect(nav["Hosts Management"]).toEqual(["Agent Updates", "Agent Version"]);
	});

	it("hides process-level server items in admin mode", () => {
		const nav = names(
			buildSettingsNavigation(
				flags({ canManageSettings: true, isAdminMode: true }),
			),
		);
		expect(nav.Server).toEqual(["Branding"]);
	});

	it("marks tier-locked items", () => {
		const nav = buildSettingsNavigation(
			flags({ canViewUsers: true, hasModule: (m) => m !== "rbac_custom" }),
		);
		const roles = nav[0].items.find((i) => i.name === "Roles");
		expect(roles.lockedModule).toBe("rbac_custom");
	});
});

describe("settingsActiveHref", () => {
	it("folds legacy aliases onto their nav item", () => {
		expect(settingsActiveHref("/settings/server-config")).toBe(
			"/settings/server-url",
		);
		expect(settingsActiveHref("/settings/users")).toBe("/settings/users");
	});
});

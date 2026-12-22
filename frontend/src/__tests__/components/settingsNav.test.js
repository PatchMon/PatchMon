import { describe, expect, it } from "vitest";
import {
	buildSettingsNavigation,
	isSettingsMenuPath,
	settingsActiveHref,
	settingsHomeHref,
} from "../../components/settings/settingsNav";

const names = (nav) =>
	Object.fromEntries(nav.map((s) => [s.section, s.items.map((i) => i.name)]));

const flags = (overrides) => ({
	canManageSettings: false,
	canManageHosts: false,
	canViewUsers: false,
	canManageUsers: false,
	canManageLicense: false,
	isAdminMode: false,
	...overrides,
});

describe("buildSettingsNavigation", () => {
	it("gives a full admin all 16 items in 4 sections", () => {
		const nav = buildSettingsNavigation(
			flags({
				canManageSettings: true,
				canManageHosts: true,
				canViewUsers: true,
			}),
		);
		expect(nav.map((s) => s.section)).toEqual([
			"Users",
			"Hosts",
			"Integrations",
			"Server",
		]);
		expect(nav.flatMap((s) => s.items)).toHaveLength(16);
	});

	it("lists Licence for a billing-only role on Cloud, not self-hosted", () => {
		expect(
			names(
				buildSettingsNavigation(
					flags({ canManageBilling: true, isAdminMode: true }),
				),
			).Server,
		).toEqual(["Licence", "Billing"]);
		expect(
			names(buildSettingsNavigation(flags({ canManageBilling: true }))).Server,
		).toEqual(["Billing"]);
	});

	it("lists Licence, Billing and Support in that order", () => {
		expect(
			names(
				buildSettingsNavigation(
					flags({
						canManageLicense: true,
						canManageBilling: true,
						canUseSupport: true,
					}),
				),
			).Server,
		).toEqual(["Licence", "Billing", "Support"]);
	});

	it.each([true, false])(
		"gives a support-only user a Server section with just Support (Cloud: %s)",
		(isAdminMode) => {
			expect(
				names(
					buildSettingsNavigation(flags({ canUseSupport: true, isAdminMode })),
				).Server,
			).toEqual(["Support"]);
		},
	);

	it("shows Host Groups to a host manager without settings rights", () => {
		expect(
			names(buildSettingsNavigation(flags({ canManageHosts: true }))),
		).toEqual({
			Users: ["My Profile"],
			Hosts: ["Host Groups"],
		});
	});

	it("lists Calendar feeds under Integrations for can_manage_settings", () => {
		const nav = names(
			buildSettingsNavigation(flags({ canManageSettings: true })),
		);
		expect(nav.Integrations).toContain("Calendar feeds");
	});

	it("lists Calendar feeds under Users for can_manage_users alone", () => {
		const nav = names(buildSettingsNavigation(flags({ canManageUsers: true })));
		expect(nav.Users).toContain("Calendar feeds");
		expect(nav.Integrations).toBeUndefined();
	});

	it("keeps agent items on can_manage_settings", () => {
		const nav = names(
			buildSettingsNavigation(flags({ canManageSettings: true })),
		);
		expect(nav.Hosts).toEqual(["Agent Updates", "Agent Version"]);
	});

	it("hides process-level server items in admin mode", () => {
		const nav = names(
			buildSettingsNavigation(
				flags({ canManageSettings: true, isAdminMode: true }),
			),
		);
		expect(nav.Server).toEqual(["Branding"]);
	});

	it("never marks a core item as plan-locked", () => {
		const nav = buildSettingsNavigation(
			flags({ canManageSettings: true, canViewUsers: true }),
		);
		for (const item of nav.flatMap((s) => s.items)) {
			expect(item.lockedModule).toBeUndefined();
		}
	});

	it("adds Licence to Server for can_manage_license", () => {
		const nav = names(
			buildSettingsNavigation(
				flags({ canManageSettings: true, canManageLicense: true }),
			),
		);
		expect(nav.Server.at(-1)).toBe("Licence");
	});

	it("shows Licence in admin mode", () => {
		const nav = names(
			buildSettingsNavigation(
				flags({
					canManageSettings: true,
					canManageLicense: true,
					isAdminMode: true,
				}),
			),
		);
		expect(nav.Server).toEqual(["Branding", "Licence"]);
	});

	it("gives a licence-only user a Server section with just Licence", () => {
		const nav = names(
			buildSettingsNavigation(flags({ canManageLicense: true })),
		);
		expect(nav.Server).toEqual(["Licence"]);
	});

	it("hides Licence without the permission", () => {
		const nav = buildSettingsNavigation(flags({ canManageSettings: true }));
		expect(
			nav.flatMap((s) => s.items).some((i) => i.href === "/settings/licence"),
		).toBe(false);
	});

	it("shows AI assistants (MCP) only to settings managers when MCP is configured", () => {
		const hasMcp = (nav) =>
			nav.flatMap((s) => s.items).some((i) => i.href === "/settings/mcp");
		expect(
			hasMcp(buildSettingsNavigation(flags({ canManageSettings: true }))),
		).toBe(false);
		expect(
			hasMcp(
				buildSettingsNavigation(
					flags({ canManageSettings: true, mcpConfigured: true }),
				),
			),
		).toBe(true);
		expect(
			hasMcp(
				buildSettingsNavigation(
					flags({ canViewUsers: true, mcpConfigured: true }),
				),
			),
		).toBe(false);
		expect(
			names(
				buildSettingsNavigation(
					flags({ canManageSettings: true, mcpConfigured: true }),
				),
			).Integrations,
		).toEqual([
			"API integrations",
			"AI Terminal",
			"Calendar feeds",
			"AI assistants (MCP)",
		]);
	});
});

describe("settingsHomeHref", () => {
	const home = (overrides) =>
		settingsHomeHref(
			buildSettingsNavigation(flags(overrides)).flatMap((s) => s.items),
		);

	it("opens My Profile, not Support, for a role with nothing else", () => {
		expect(home({ canUseSupport: true })).toBe("/settings/profile");
		expect(home({ canManageHosts: true, canUseSupport: true })).toBe(
			"/settings/host-groups",
		);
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

describe("Automation under Settings > Server", () => {
	it("lists Automation after Metrics for roles that saw it in the main menu", () => {
		const server = names(
			buildSettingsNavigation(
				flags({
					canManageSettings: true,
					canManageLicense: true,
					canViewAutomation: true,
				}),
			),
		).Server;
		expect(server.slice(-3)).toEqual(["Metrics", "Automation", "Licence"]);
		expect(
			names(buildSettingsNavigation(flags({ canViewAutomation: true }))).Server,
		).toEqual(["Automation"]);
	});

	it("keeps Automation out of admin mode and away from other roles", () => {
		expect(
			names(
				buildSettingsNavigation(
					flags({ canViewAutomation: true, isAdminMode: true }),
				),
			).Server,
		).toBeUndefined();
		expect(names(buildSettingsNavigation(flags({}))).Server).toBeUndefined();
	});

	it("shows the settings menu on the Automation page", () => {
		expect(isSettingsMenuPath("/automation")).toBe(true);
		expect(isSettingsMenuPath("/settings/licence")).toBe(true);
		expect(isSettingsMenuPath("/automationx")).toBe(false);
		expect(isSettingsMenuPath("/hosts")).toBe(false);
	});
});

import { describe, expect, it } from "vitest";
import {
	countPermissions,
	NEW_ROLE_PERMISSIONS,
	PERMISSION_GROUPS,
	ROLE_PRESETS,
	withPermissionDefaults,
} from "../../constants/permissionGroups";

describe("can_use_support", () => {
	it("is the only permission a new role starts with", () => {
		expect(
			Object.keys(NEW_ROLE_PERMISSIONS).filter((k) => NEW_ROLE_PERMISSIONS[k]),
		).toEqual(["can_use_support"]);
		expect(countPermissions(NEW_ROLE_PERMISSIONS).enabled).toBe(1);
	});

	it("is on in every preset except Clear all", () => {
		expect(ROLE_PRESETS.readonly.can_use_support).toBe(true);
		expect(ROLE_PRESETS.operator.can_use_support).toBe(true);
		expect(ROLE_PRESETS.admin.can_use_support).toBe(true);
		expect(ROLE_PRESETS.clear.can_use_support).toBe(false);
	});

	it("reads an omitted value as on and keeps an explicit off", () => {
		expect(withPermissionDefaults({ role: "ops" })).toEqual({
			role: "ops",
			can_use_support: true,
		});
		expect(
			withPermissionDefaults({ can_use_support: false }).can_use_support,
		).toBe(false);
	});

	it("is listed once", () => {
		const keys = PERMISSION_GROUPS.flatMap((g) => g.permissions).map(
			(p) => p.key,
		);
		expect(keys.filter((k) => k === "can_use_support")).toHaveLength(1);
	});
});

describe("can_manage_billing", () => {
	it("is listed once, straight after Manage licence, with a description", () => {
		const administration = PERMISSION_GROUPS.find(
			(g) => g.id === "administration",
		).permissions;
		const at = administration.findIndex((p) => p.key === "can_manage_billing");
		expect(administration[at - 1].key).toBe("can_manage_license");
		expect(administration[at]).toMatchObject({
			label: "Manage billing",
			description: expect.stringContaining("Settings > Billing"),
		});
		const keys = PERMISSION_GROUPS.flatMap((g) => g.permissions).map(
			(p) => p.key,
		);
		expect(keys.filter((k) => k === "can_manage_billing")).toHaveLength(1);
	});

	it("is off for a new role and on only in the Admin preset", () => {
		expect(NEW_ROLE_PERMISSIONS.can_manage_billing).toBe(false);
		expect(ROLE_PRESETS.readonly.can_manage_billing).toBe(false);
		expect(ROLE_PRESETS.operator.can_manage_billing).toBe(false);
		expect(ROLE_PRESETS.admin.can_manage_billing).toBe(true);
	});
});

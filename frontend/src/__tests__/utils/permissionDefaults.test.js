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

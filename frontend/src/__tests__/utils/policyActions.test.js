import { describe, expect, it } from "vitest";
import { effectiveRows } from "../../utils/hostPolicy";
import { cardForErrorKey, inheritanceFor } from "../../utils/policyInheritance";
import {
	actionsSummary,
	setActions,
	settingsEqual,
	settingsForWrite,
	updateBody,
} from "../../utils/policySettings";

const ACTION = {
	phase: "pre",
	kind: "guest_snapshot",
	on_failure: "block",
	keep_days: 3,
};

describe("the snapshot action in policy settings", () => {
	it("tells 'none' from 'inherit' when comparing and when writing", () => {
		const inherit = { version: 1 };
		const none = setActions(inherit, []);
		expect(settingsEqual(inherit, none)).toBe(false);
		expect(settingsForWrite(none).actions).toEqual([]);
		expect(settingsForWrite(none, { override: true }).actions).toEqual([]);
		expect("actions" in settingsForWrite(inherit)).toBe(false);
		expect("actions" in setActions(none, undefined)).toBe(false);
	});

	it("writes the list as a list", () => {
		const settings = setActions({ version: 1 }, [ACTION]);
		expect(settingsForWrite(settings).actions).toEqual([ACTION]);
		expect(
			updateBody({ is_default: true, name: "Default" }, { settings }).settings
				.actions,
		).toEqual([ACTION]);
	});

	it("is said in words", () => {
		expect(actionsSummary([])).toBe("Off");
		expect(actionsSummary(undefined)).toBe("Off");
		expect(actionsSummary([ACTION])).toBe(
			"On, kept for 3 days. If it fails, do not patch",
		);
		expect(
			actionsSummary([{ ...ACTION, on_failure: "continue", keep_days: 1 }]),
		).toBe("On, kept for 1 day. If it fails, patch anyway");
	});

	it("explains what is inherited", () => {
		expect(inheritanceFor({ mode: "default" }).actionsHint()).toBe(
			"Built-in: Off.",
		);
		expect(
			inheritanceFor({
				mode: "policy",
				defaultSettings: { actions: [ACTION] },
			}).actionsHint(),
		).toMatch(/^Inherits from the Default policy: On/);
		expect(
			inheritanceFor({
				mode: "override",
				effective: {
					actions: [],
					sources: { actions: { kind: "host" } },
				},
			}).actionsHint(),
		).toBe("Inherits from the host's policy.");
	});

	it("points a refused field at the snapshot card", () => {
		expect(cardForErrorKey("actions[0].keep_days")).toBe("snapshot");
		expect(cardForErrorKey("actions.0.on_failure")).toBe("snapshot");
	});

	it("appears in the host's effective policy only when the server sends it", () => {
		const ids = (effective) => effectiveRows(effective).map((s) => s.id);
		expect(ids({})).not.toContain("actions");
		expect(ids({ actions: [] })).toContain("actions");
	});
});

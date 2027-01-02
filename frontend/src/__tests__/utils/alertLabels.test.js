import fs from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import {
	alertGuide,
	EVENT_TYPE_OPTIONS,
	formatAlertType,
} from "../../utils/alertLabels";
import { humaniseIdentifier } from "../../utils/humanise";

describe("formatAlertType", () => {
	it.each([
		["patch_run_failed", "Patch run failed"],
		["compliance_scan_completed", "Compliance scan completed"],
		["patch_reboot_required", "Reboot required"],
		["host_reboot_failed", "Reboot failed"],
		["host_reboot_completed", "Reboot completed"],
		["host_security_updates_exceeded", "Security updates threshold exceeded"],
		["host_down", "Host agent down"],
		["host_recovered", "Host agent recovered"],
		["host_reenrolled", "Host re-enrolled"],
		["guest_snapshot_stuck", "Guest stuck after a snapshot"],
		["api_credential_created", "API credential created"],
		["mcp_client_added", "MCP client added"],
	])("labels %s as the Event Rules list does", (type, label) => {
		expect(formatAlertType(type)).toBe(label);
	});

	it("has a guide only for alerts a person must follow steps for", () => {
		expect(alertGuide("guest_snapshot_stuck")?.href).toMatch(
			/patchmon-admin-guide#if-a-snapshot-task-was-interrupted$/,
		);
		expect(alertGuide("host_down")).toBeNull();
	});

	it("uses sentence case for every label", () => {
		const acronyms = new Set(["SSH", "SSO", "2FA", "API", "MCP"]);
		const offenders = EVENT_TYPE_OPTIONS.filter(({ label }) =>
			label
				.split(" ")
				.some((word, i) =>
					acronyms.has(word)
						? false
						: i === 0
							? word[0] !== word[0].toUpperCase()
							: word !== word.toLowerCase(),
				),
		).map(({ label }) => label);
		expect(offenders).toEqual([]);
	});

	it("replaces every underscore for an unknown type", () => {
		expect(formatAlertType("some_new_event_type")).toBe("Some new event type");
	});
});

describe("humaniseIdentifier", () => {
	it("replaces every underscore and capitalises the first word", () => {
		expect(humaniseIdentifier("in_progress_now")).toBe("In progress now");
		expect(humaniseIdentifier("")).toBe("");
	});
});

const SRC_ROOT = path.resolve(__dirname, "../..");

const sourceFiles = (dir) =>
	fs.readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
		const full = path.join(dir, entry.name);
		if (entry.isDirectory()) {
			return entry.name === "__tests__" ? [] : sourceFiles(full);
		}
		return /\.(jsx?|tsx?)$/.test(entry.name) ? [full] : [];
	});

describe("underscore labels", () => {
	it("never replaces only the first underscore", () => {
		const offenders = sourceFiles(SRC_ROOT).filter((file) =>
			/\.replace\(\s*["'`]_["'`]\s*,/.test(fs.readFileSync(file, "utf8")),
		);
		expect(offenders.map((file) => path.relative(SRC_ROOT, file))).toEqual([]);
	});
});

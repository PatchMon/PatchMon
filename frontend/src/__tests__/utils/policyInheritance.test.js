import { describe, expect, it } from "vitest";
import {
	navEntries,
	sectionFromLink,
} from "../../components/policies/policyNav";
import {
	cardForErrorKey,
	formatValue,
	inheritanceFor,
} from "../../utils/policyInheritance";

describe("inheritance hints name the inherited value", () => {
	it("shows built-in values on the Default policy", () => {
		const inh = inheritanceFor({ mode: "default" });
		expect(inh.label).toBe("Not set");
		expect(inh.hint("schedule.max_concurrent")).toBe("Built-in: 5 hosts.");
		expect(inh.hint("reboot.wait_minutes")).toBe("Built-in: 2 hours.");
		expect(inh.hint("run_options.purge")).toBe("Built-in: Off.");
		expect(inh.hint("integrations.docker_enabled")).toBe(
			"Not set leaves hosts as they are.",
		);
		expect(inh.hint("run_options.apt_lock_wait_seconds")).toBe(
			"Built-in: agent default.",
		);
	});

	it("reads the Default policy's value for a normal policy", () => {
		const inh = inheritanceFor({
			mode: "policy",
			defaultSettings: {
				schedule: { trigger: "on_available_delay", window_minutes: 90 },
				run_options: { purge: false },
			},
		});
		expect(inh.label).toBe("Inherit");
		expect(inh.hint("schedule.trigger")).toBe(
			"Inherits After a delay from the Default policy.",
		);
		expect(inh.hint("schedule.window_minutes")).toBe(
			"Inherits 1h 30m from the Default policy.",
		);
		expect(inh.hint("run_options.purge")).toBe(
			"Inherits Off from the Default policy.",
		);
		expect(inh.hint("reboot.reboot_policy")).toBe(
			"Inherits the built-in Never.",
		);
		expect(inh.hint("run_options.apt_lock_wait_seconds")).toBe(
			"Inherits the agent default.",
		);
		expect(inh.hint("integrations.vuln_scanning_enabled")).toBe(
			"Inherits nothing, so hosts are left as they are.",
		);
	});

	it("names the number that an inherited manual start brings", () => {
		const schedule = { patch_delay_type: "delayed", delay_minutes: 45 };
		expect(
			inheritanceFor({
				mode: "policy",
				defaultSettings: { schedule },
			}).hint("schedule.patch_delay_type"),
		).toBe("Inherits After a delay (45 min) from the Default policy.");
		expect(
			inheritanceFor({
				mode: "override",
				effective: {
					schedule: {
						patch_delay_type: "fixed_time",
						manual_fixed_time: "02:00",
					},
					sources: {
						"schedule.patch_delay_type": {
							kind: "group",
							policy_id: "p",
							policy_name: "Nightly",
						},
					},
				},
			}).hint("schedule.patch_delay_type"),
		).toBe("Inherits At a fixed time (02:00) from Nightly.");
	});

	it("says when a manual start has nothing to inherit", () => {
		const inh = inheritanceFor({ mode: "policy", defaultSettings: {} });
		expect(inh.hint("schedule.patch_delay_type")).toBe(
			"Inherits the built-in Immediately.",
		);
		expect(inh.hint("schedule.delay_minutes")).toBe(
			"Set a number: there is none to inherit.",
		);
		expect(inh.hint("schedule.fixed_time_utc")).toBe(
			"Set a time: there is none to inherit.",
		);
		expect(inh.hint("schedule.timezone")).toBe(
			"Inherits the organisation time zone.",
		);
	});

	it("uses the effective policy and its source for an override", () => {
		const effective = {
			schedule: { scope: "security", trigger: "manual" },
			integrations: { docker_enabled: true, vuln_scanning_enabled: null },
			reboot: { reboot_policy: "never" },
			sources: {
				"schedule.scope": {
					kind: "group",
					policy_id: "p1",
					policy_name: "Web weekly",
				},
				"schedule.trigger": {
					kind: "default",
					policy_id: "d",
					policy_name: "Default",
				},
				"integrations.docker_enabled": { kind: "host" },
				"reboot.reboot_policy": { kind: "host_lock" },
			},
		};
		const inh = inheritanceFor({ mode: "override", effective });
		expect(inh.hint("schedule.scope")).toBe(
			"Inherits Security only from Web weekly.",
		);
		expect(inh.hint("schedule.trigger")).toBe(
			"Inherits Manual from the Default policy.",
		);
		expect(inh.hint("integrations.docker_enabled")).toBe(
			"Inherits from the host's policy.",
		);
		expect(inh.hint("reboot.reboot_policy")).toBe(
			"Never: blocked by policy.yaml on the host.",
		);
		expect(inh.hint("integrations.vuln_scanning_enabled")).toBe(
			"Inherits nothing, so the host is left as it is.",
		);
		expect(inheritanceFor({ mode: "override" }).hint("schedule.scope")).toBe(
			"Inherits from the host's policy.",
		);
	});

	it("formats values", () => {
		expect(formatValue("schedule.weekdays", [1, 3])).toBe("Mon, Wed");
		expect(formatValue("schedule.stagger_seconds", 30)).toBe("30 seconds");
		expect(formatValue("integrations.compliance_mode", "on_demand")).toBe(
			"On demand",
		);
		expect(formatValue("schedule.trigger", null)).toBeNull();
		expect(formatValue("reboot.wait_minutes", 0)).toBe("2 hours");
	});
});

describe("errors map to the card that shows the field", () => {
	it("puts each schedule field in its card", () => {
		expect(cardForErrorKey("schedule.trigger")).toBe("schedule");
		expect(cardForErrorKey("schedule.nth")).toBe("recurring-window");
		expect(cardForErrorKey("schedule.max_concurrent")).toBe("batch");
		expect(cardForErrorKey("schedule.approval")).toBe("approval");
		expect(cardForErrorKey("reboot.wait_minutes")).toBe("reboots");
		expect(cardForErrorKey("name")).toBeNull();
	});
});

describe("navEntries", () => {
	it("lists every card heading and flags errors", () => {
		const entries = navEntries({
			prefix: "p-",
			showWindow: true,
			errors: { "schedule.window_start": "must be HH:MM" },
		});
		expect(entries.map((e) => e.label)).toEqual([
			"Schedule",
			"Recurring window",
			"Batch",
			"Snapshot",
			"Reboots",
			"Run options",
			"Integrations",
			"Approval",
			"Reporting",
			"Coordination",
			"Assignments",
			"Rollout rings",
			"Rollouts",
		]);
		expect(entries.find((e) => e.key === "recurring-window").error).toBe(true);
		expect(entries.find((e) => e.key === "schedule").error).toBe(false);
	});

	it("leaves out what an override or a non-recurring schedule lacks", () => {
		expect(
			navEntries({ prefix: "o-", showWindow: false, override: true }).map(
				(e) => e.key,
			),
		).toEqual([
			"schedule",
			"snapshot",
			"reboots",
			"run-options",
			"integrations",
			"approval",
			"reporting",
		]);
	});

	it("maps old ?tab= values and #hashes to sections", () => {
		const entries = navEntries({ prefix: "p-", showWindow: false });
		expect(sectionFromLink("rings", "", "p-", entries)).toBe("rollout-rings");
		expect(sectionFromLink("assignments", "", "p-", entries)).toBe(
			"assignments",
		);
		expect(sectionFromLink(null, "#p-reboots", "p-", entries)).toBe("reboots");
		expect(sectionFromLink("nope", "", "p-", entries)).toBeNull();
		expect(sectionFromLink("assignments", "#p-reboots", "p-", entries)).toBe(
			"reboots",
		);
	});
});

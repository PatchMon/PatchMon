import { describe, expect, it } from "vitest";
import {
	cleanSchedule,
	formatMinutes,
	inheritedLoaded,
	integrationsChanged,
	moveItem,
	recurrenceSummary,
	reorderIds,
	scheduleSummary,
	setSetting,
	settingsEqual,
	settingsForWrite,
	sortPolicies,
	toggleWeekday,
	updateBody,
	windowProblems,
	withNewPriorities,
} from "../../utils/policySettings";

describe("setSetting", () => {
	it("sets a key and creates its section", () => {
		expect(setSetting({ version: 1 }, "schedule", "trigger", "manual")).toEqual(
			{ version: 1, schedule: { trigger: "manual" } },
		);
	});

	it("removes a key set to undefined and drops the empty section", () => {
		const s = { version: 1, schedule: { trigger: "manual" } };
		expect(setSetting(s, "schedule", "trigger", undefined)).toEqual({
			version: 1,
		});
	});

	it("keeps false and 0, which are real values", () => {
		const s = setSetting({}, "integrations", "docker_enabled", false);
		expect(setSetting(s, "reboot", "wait_minutes", 0)).toEqual({
			integrations: { docker_enabled: false },
			reboot: { wait_minutes: 0 },
		});
	});

	it("does not mutate its input", () => {
		const s = { version: 1, schedule: { trigger: "manual" } };
		setSetting(s, "schedule", "scope", "all");
		expect(s).toEqual({ version: 1, schedule: { trigger: "manual" } });
	});
});

describe("cleanSchedule", () => {
	it("drops nth and weekday unless the recurrence uses them", () => {
		expect(
			cleanSchedule({
				recurrence: "weekly",
				nth: 3,
				weekday: 0,
				weekdays: [1],
			}),
		).toEqual({ recurrence: "weekly", weekdays: [1] });
		expect(
			cleanSchedule({
				recurrence: "monthly_nth_weekday",
				nth: "last",
				weekday: 0,
			}),
		).toEqual({ recurrence: "monthly_nth_weekday", nth: "last", weekday: 0 });
	});

	it("keeps offset_days only for patch_tuesday", () => {
		expect(cleanSchedule({ recurrence: "daily", offset_days: 7 })).toEqual({
			recurrence: "daily",
		});
		expect(
			cleanSchedule({ recurrence: "patch_tuesday", offset_days: 7 }),
		).toEqual({ recurrence: "patch_tuesday", offset_days: 7 });
	});

	it("keeps weekdays only for weekly and monthday only for monthly", () => {
		expect(
			cleanSchedule({ recurrence: "monthly", monthday: 31, weekdays: [1, 2] }),
		).toEqual({ recurrence: "monthly", monthday: 31 });
	});

	it("drops day fields a policy sets without its own recurrence", () => {
		expect(cleanSchedule({ nth: 2, weekday: 3, offset_days: 4 })).toEqual({});
		expect(
			cleanSchedule(
				{ nth: 2, weekday: 3 },
				{ inherited: { recurrence: "monthly_nth_weekday" } },
			),
		).toEqual({});
	});

	it("keeps an override's day fields when the inherited recurrence uses them", () => {
		expect(
			cleanSchedule(
				{ nth: 2, weekday: 3, offset_days: 4 },
				{ override: true, inherited: { recurrence: "monthly_nth_weekday" } },
			),
		).toEqual({ nth: 2, weekday: 3 });
		expect(
			cleanSchedule(
				{ offset_days: 4 },
				{ override: true, inherited: { recurrence: "patch_tuesday" } },
			),
		).toEqual({ offset_days: 4 });
		expect(
			cleanSchedule(
				{ recurrence: "daily", nth: 2 },
				{ override: true, inherited: { recurrence: "monthly_nth_weekday" } },
			),
		).toEqual({ recurrence: "daily" });
	});

	it("keeps weekdays and monthday that match an inherited recurrence", () => {
		expect(
			cleanSchedule({ weekdays: [1] }, { inherited: { recurrence: "weekly" } }),
		).toEqual({ weekdays: [1] });
		expect(cleanSchedule({ weekdays: [1], monthday: 3 })).toEqual({});
	});

	it("keeps the delay when the trigger is inherited as on_available_delay", () => {
		expect(
			cleanSchedule(
				{ delay_minutes: 30 },
				{ inherited: { trigger: "on_available_delay" } },
			),
		).toEqual({ delay_minutes: 30 });
		expect(cleanSchedule({ delay_minutes: 30 })).toEqual({});
	});

	it("keeps the delay of manual runs, whatever the trigger", () => {
		const own = { trigger: "manual", patch_delay_type: "delayed" };
		expect(cleanSchedule({ ...own, delay_minutes: 30 })).toEqual({
			...own,
			delay_minutes: 30,
		});
		expect(
			cleanSchedule(
				{ delay_minutes: 30 },
				{ override: true, inherited: { patch_delay_type: "delayed" } },
			),
		).toEqual({ delay_minutes: 30 });
		expect(
			cleanSchedule({ patch_delay_type: "immediate", delay_minutes: 30 }),
		).toEqual({ patch_delay_type: "immediate" });
	});

	it("keeps the fixed time only while manual runs use it", () => {
		const own = { patch_delay_type: "fixed_time", fixed_time_utc: "02:00" };
		expect(cleanSchedule(own)).toEqual(own);
		expect(
			cleanSchedule({ patch_delay_type: "delayed", fixed_time_utc: "02:00" }),
		).toEqual({ patch_delay_type: "delayed" });
	});

	it("drops the delay unless the trigger waits", () => {
		expect(
			cleanSchedule({ trigger: "on_available", delay_minutes: 30 }),
		).toEqual({ trigger: "on_available" });
		expect(
			cleanSchedule({ trigger: "on_available_delay", delay_minutes: 30 }),
		).toEqual({ trigger: "on_available_delay", delay_minutes: 30 });
	});

	it("drops an empty weekday list so it inherits", () => {
		expect(cleanSchedule({ recurrence: "weekly", weekdays: [] })).toEqual({
			recurrence: "weekly",
		});
	});
});

describe("settingsForWrite", () => {
	it("always writes version 1 and drops empty sections", () => {
		expect(
			settingsForWrite({ schedule: {}, reboot: { wait_minutes: 5 } }),
		).toEqual({ version: 1, reboot: { wait_minutes: 5 } });
	});

	it("builds a monthly nth weekday schedule", () => {
		const doc = settingsForWrite({
			version: 1,
			schedule: {
				trigger: "recurring",
				recurrence: "monthly_nth_weekday",
				nth: 3,
				weekday: 0,
				window_start: "02:00",
				window_minutes: 120,
				timezone: "Europe/London",
				offset_days: 4,
			},
		});
		expect(doc).toEqual({
			version: 1,
			schedule: {
				trigger: "recurring",
				recurrence: "monthly_nth_weekday",
				nth: 3,
				weekday: 0,
				window_start: "02:00",
				window_minutes: 120,
				timezone: "Europe/London",
			},
		});
	});

	it("strips the batch keys a host override may not set", () => {
		expect(
			settingsForWrite(
				{
					schedule: {
						trigger: "manual",
						max_concurrent: 3,
						stagger_seconds: 9,
					},
				},
				{ override: true },
			),
		).toEqual({ version: 1, schedule: { trigger: "manual" } });
	});

	it("keeps unknown sections and keys the editor does not show", () => {
		expect(
			settingsForWrite({
				schedule: { patch_delay_type: "fixed_time", fixed_time_utc: "03:00" },
			}),
		).toEqual({
			version: 1,
			schedule: { patch_delay_type: "fixed_time", fixed_time_utc: "03:00" },
		});
	});
});

describe("settingsEqual and integrationsChanged", () => {
	it("notices a change to a field the write would drop", () => {
		expect(settingsEqual({ schedule: { nth: 1 } }, {})).toBe(false);
	});

	it("ignores key order and empty sections", () => {
		expect(
			settingsEqual(
				{ version: 1, schedule: { scope: "all", trigger: "manual" } },
				{ schedule: { trigger: "manual", scope: "all" }, reboot: {} },
			),
		).toBe(true);
	});

	it("spots an integrations change only", () => {
		const a = { integrations: { docker_enabled: true } };
		expect(
			integrationsChanged(a, { integrations: { docker_enabled: true } }),
		).toBe(false);
		expect(integrationsChanged(a, {})).toBe(true);
		expect(integrationsChanged({}, { schedule: { trigger: "manual" } })).toBe(
			false,
		);
	});
});

describe("schedule summaries", () => {
	it("describes each trigger", () => {
		expect(scheduleSummary({})).toBe("Inherits the schedule");
		expect(scheduleSummary({ schedule: { trigger: "manual" } })).toBe(
			"Manual only",
		);
		expect(
			scheduleSummary({
				schedule: { trigger: "on_available_delay", delay_minutes: 90 },
			}),
		).toBe("When updates are available, after 1h 30m");
	});

	it("describes recurrences", () => {
		expect(
			recurrenceSummary({
				recurrence: "weekly",
				weekdays: [0, 3, 1],
				window_start: "02:00",
			}),
		).toBe("Weekly on Mon, Wed, Sun at 02:00");
		expect(
			recurrenceSummary({
				recurrence: "monthly_nth_weekday",
				nth: "last",
				weekday: 5,
			}),
		).toBe("Last Friday of the month");
		expect(
			recurrenceSummary({
				recurrence: "patch_tuesday",
				offset_days: 7,
				window_start: "22:00",
				timezone: "Europe/London",
			}),
		).toBe("Patch Tuesday + 7 days at 22:00 (Europe/London)");
		expect(recurrenceSummary({ recurrence: "monthly", monthday: 22 })).toBe(
			"Monthly on the 22nd",
		);
	});

	it("formats minutes", () => {
		expect(formatMinutes(45)).toBe("45 min");
		expect(formatMinutes(120)).toBe("2 hours");
		expect(formatMinutes(1440)).toBe("1 day");
		expect(formatMinutes(125)).toBe("2h 05m");
	});
});

describe("weekday toggle", () => {
	it("adds and removes a day and keeps the list sorted", () => {
		expect(toggleWeekday([3, 1], 0)).toEqual([0, 1, 3]);
		expect(toggleWeekday([0, 1, 3], 1)).toEqual([0, 3]);
		expect(toggleWeekday(undefined, 2)).toEqual([2]);
	});
});

describe("policy ordering", () => {
	const policies = [
		{ id: "d", is_default: true, priority: 100 },
		{ id: "b", priority: 20, created_at: "2026-01-02" },
		{ id: "a", priority: 10, created_at: "2026-01-03" },
		{ id: "c", priority: 20, created_at: "2026-01-01" },
	];

	it("sorts by priority, oldest first on a tie, Default last", () => {
		expect(sortPolicies(policies).map((p) => p.id)).toEqual([
			"a",
			"c",
			"b",
			"d",
		]);
	});

	it("moves an item and leaves the input alone", () => {
		const list = ["a", "b", "c"];
		expect(moveItem(list, 0, 2)).toEqual(["b", "c", "a"]);
		expect(moveItem(list, 2, 0)).toEqual(["c", "a", "b"]);
		expect(moveItem(list, 0, 5)).toEqual(list);
		expect(list).toEqual(["a", "b", "c"]);
	});

	it("never sends the Default policy in a reorder", () => {
		expect(reorderIds(sortPolicies(policies))).toEqual(["a", "c", "b"]);
	});

	it("renumbers priorities 10, 20, 30 as the server does", () => {
		expect(
			withNewPriorities(sortPolicies(policies)).map((p) => p.priority),
		).toEqual([10, 20, 30, 100]);
	});
});

describe("saving waits for inherited settings", () => {
	const doc = { version: 1, schedule: { delay_minutes: 60 } };

	it("blocks a save until the inherited source has loaded", () => {
		expect(inheritedLoaded(false, false)).toBe(false);
		expect(inheritedLoaded(false, true)).toBe(true);
		expect(inheritedLoaded(true, false)).toBe(true);
	});

	it("keeps the delay once the inherited trigger is known", () => {
		expect(
			settingsForWrite(doc, { inherited: { trigger: "on_available_delay" } }),
		).toEqual(doc);
	});

	it("would drop the delay with no inherited source, which is why saving waits", () => {
		expect(settingsForWrite(doc, { inherited: undefined })).toEqual({
			version: 1,
		});
	});
});

describe("updateBody", () => {
	const form = {
		name: "Renamed",
		description: "Changed",
		priority: 5,
		settings: { schedule: { trigger: "manual" } },
	};

	it("keeps the Default policy's stored name and description", () => {
		expect(
			updateBody(
				{ is_default: true, name: "Default", description: "Fallback" },
				form,
			),
		).toEqual({
			name: "Default",
			description: "Fallback",
			settings: { version: 1, schedule: { trigger: "manual" } },
		});
	});

	it("sends the Default policy's stored description as it is, empty or null", () => {
		for (const description of ["", null]) {
			expect(
				updateBody({ is_default: true, name: "Default", description }, form)
					.description,
			).toBe(description);
		}
		expect(
			updateBody({ is_default: true, name: "Default" }, form).description,
		).toBeNull();
	});

	it("sends the form for any other policy", () => {
		expect(updateBody({ is_default: false, name: "Old" }, form)).toEqual({
			name: "Renamed",
			description: "Changed",
			settings: { version: 1, schedule: { trigger: "manual" } },
		});
	});

	it("never sends a priority, so a save cannot undo a reorder made elsewhere", () => {
		for (const policy of [
			{ is_default: false, name: "Old", priority: 30 },
			{ is_default: true, name: "Default", priority: 1000000 },
		]) {
			expect(Object.hasOwn(updateBody(policy, form), "priority")).toBe(false);
		}
	});
});

describe("windowProblems", () => {
	it("names every missing part of a recurring window", () => {
		expect(
			Object.keys(windowProblems({ trigger: "recurring", scope: "security" })),
		).toEqual(["schedule.recurrence", "schedule.window_start"]);
		expect(
			Object.keys(
				windowProblems({
					trigger: "recurring",
					recurrence: "weekly",
					weekdays: [],
					window_start: "02:00",
				}),
			),
		).toEqual(["schedule.weekdays"]);
		expect(
			Object.keys(
				windowProblems({
					trigger: "recurring",
					recurrence: "monthly",
					window_start: "02:00",
				}),
			),
		).toEqual(["schedule.monthday"]);
	});

	it("accepts a complete window and other triggers", () => {
		expect(
			windowProblems({
				trigger: "recurring",
				recurrence: "patch_tuesday",
				window_start: "22:00",
			}),
		).toEqual({});
		expect(windowProblems({ trigger: "manual" })).toEqual({});
		expect(windowProblems(undefined)).toEqual({});
	});

	it("counts what the policy inherits from the Default policy", () => {
		const inherited = {
			trigger: "recurring",
			recurrence: "weekly",
			weekdays: [6],
			window_start: "03:00",
		};
		expect(windowProblems({}, inherited)).toEqual({});
		expect(
			Object.keys(
				windowProblems({ trigger: "recurring" }, { recurrence: "daily" }),
			),
		).toEqual(["schedule.window_start"]);
		expect(windowProblems({ trigger: "manual" }, inherited)).toEqual({});
	});
});

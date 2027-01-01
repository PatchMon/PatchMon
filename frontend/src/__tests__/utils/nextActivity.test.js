import { afterEach, describe, expect, it } from "vitest";
import { setGlobalTimezone } from "../../utils/api";
import { nextActivityText } from "../../utils/nextActivity";
import { formatPlannedTime } from "../../utils/plannedTime";

const now = Date.parse("2026-12-31T23:00:00Z");
const text = (next, timezone = "UTC", at = now) =>
	nextActivityText(next, { now: at, timezone });
const windowOf = (starts_at, ends_at, more) => ({
	kind: "window",
	starts_at,
	ends_at,
	timezone: "Europe/London",
	policy_name: "Production",
	...more,
});

afterEach(() => setGlobalTimezone(null));

describe("nextActivityText", () => {
	it("names the window in the policy's zone", () => {
		expect(
			text(
				windowOf("2027-01-03T02:00:00Z", "2027-01-03T04:00:00Z"),
				"Asia/Tokyo",
				Date.parse("2027-01-01T12:00:00Z"),
			),
		).toBe(
			"Next: patch window Sunday 3 January, 02:00 to 04:00 (Europe/London, policy Production)",
		);
	});

	it("shows the wall time on both sides of a clock change", () => {
		const at = Date.parse("2027-03-27T00:00:00Z");
		const one = (day) =>
			text(windowOf(`2027-03-${day}:00:00Z`, null), "UTC", at);
		expect(one("27T02")).toContain("Saturday 27 March, 02:00");
		expect(one("29T01")).toContain("Monday 29 March, 02:00");
		expect(
			text(windowOf("2027-03-28T00:30:00Z", "2027-03-28T01:30:00Z"), "UTC", at),
		).toContain("Sunday 28 March, 00:30 to 02:30");
	});

	it("names the day of the end after midnight", () => {
		expect(text(windowOf("2027-01-02T22:00:00Z", "2027-01-03T02:00:00Z"))).toBe(
			"Next: patch window Saturday 2 January, 22:00 to Sunday 3 January, 02:00 (Europe/London, policy Production)",
		);
	});

	it("adds the year only to a date far ahead", () => {
		expect(
			text(windowOf("2027-09-14T01:00:00Z", "2027-09-14T03:00:00Z")),
		).toContain("Tuesday 14 September 2027, 02:00 to 04:00");
	});

	it("keeps the zone as the policy names it", () => {
		expect(
			text({
				...windowOf("2027-01-03T02:00:00Z", "2027-01-03T04:00:00Z"),
				timezone: "America/Argentina/Buenos_Aires",
			}),
		).toContain("(America/Argentina/Buenos_Aires, policy Production)");
	});

	it("never gives an uncertain start as certain", () => {
		expect(
			text(
				windowOf("2027-01-03T02:00:00Z", "2027-01-03T04:00:00Z", {
					not_before: true,
				}),
			),
		).toMatch(/^Next: patching, not before Sunday 3 January, 02:00 \(/);
		expect(
			text({
				kind: "run",
				run_id: "r",
				starts_at: "2027-01-03T02:00:00Z",
				not_before: true,
			}),
		).toBe(
			`Next: patch run not before ${formatPlannedTime("2027-01-03T02:00:00Z")}`,
		);
	});

	it("gives runs, approvals and reboots a time as every other planned time", () => {
		const away = ["Asia/Tokyo", "America/New_York"].find(
			(zone) => zone !== new Intl.DateTimeFormat().resolvedOptions().timeZone,
		);
		setGlobalTimezone(away);
		const at = "2027-01-03T02:00:00Z";
		const time = formatPlannedTime(at);
		expect(time).toMatch(/ time \(.+ your time\)$/);
		expect(text({ kind: "run", run_id: "r", starts_at: at })).toBe(
			`Next: patch run ${time}`,
		);
		expect(text({ kind: "reboot", starts_at: at })).toBe(
			`Next: reboot ${time}`,
		);
		expect(text({ kind: "reboot", starts_at: at, not_before: true })).toBe(
			`Next: reboot not before ${time}`,
		);
		expect(text({ kind: "approval", run_id: "r", ends_at: at })).toBe(
			`Next: patch run waiting for approval until ${time}`,
		);
	});

	it.each([
		[{ kind: "approval", run_id: "r" }, "Next: patch run waiting for approval"],
		[{ kind: "run", run_id: "r" }, "Next: patch run waiting to start"],
		[
			windowOf("2026-12-31T22:00:00Z", "2026-12-31T23:30:00Z", {
				needs_approval: true,
			}),
			"Patch window open until 23:30 (Europe/London, policy Production), runs need approval",
		],
		[
			{ kind: "available", policy_name: "Fast" },
			"Next: patching when updates are available (policy Fast)",
		],
		[
			{ kind: "halted", policy_name: "Fast" },
			"Next: no patching until the halted rollout is resumed or cancelled (policy Fast)",
		],
		[{ kind: "reboot" }, "Next: reboot waiting to start"],
		[{ kind: "validation", run_id: "r" }, "Next: patch run being validated"],
		[
			windowOf("2026-12-31T20:00:00Z", "2026-12-31T22:59:00Z"),
			"Patch window closed",
		],
		[
			{ kind: "available", policy_name: "Fast", security_only: true },
			"Next: patching when updates are available (policy Fast), security updates only",
		],
		[{ kind: "none" }, "Next: nothing planned"],
		[{ kind: "unknown" }, null],
		[undefined, null],
	])("%o", (next, want) => {
		expect(text(next)).toBe(want);
	});

	it("survives a zone the browser does not know", () => {
		expect(
			text({ ...windowOf("2027-01-03T02:00:00Z", null), timezone: "Mars/One" }),
		).toMatch(/^Next: patch window/);
	});
});

import { describe, expect, it } from "vitest";
import {
	connectionState,
	formatOfflineDuration,
	hostStatusSentence,
} from "../../utils/hostStatusSentence";

const NOW = Date.parse("2026-12-03T12:00:00Z");
const minutesAgo = (m) => new Date(NOW - m * 60000).toISOString();

const host = (overrides = {}) => ({
	friendly_name: "web-01",
	status: "active",
	last_update: minutesAgo(5),
	updatesCount: 0,
	securityUpdatesCount: 0,
	needs_reboot: false,
	...overrides,
});

const online = { connected: true, secure: true };
const offlineFor = (s) => ({ connected: false, disconnected_seconds_ago: s });

const say = (overrides = {}, opts = {}) =>
	hostStatusSentence({
		host: host(overrides),
		wsStatus: online,
		now: NOW,
		...opts,
	});

describe("hostStatusSentence", () => {
	it.each([
		["online, nothing waiting", {}, {}, "web-01 is online and up to date."],
		[
			"security updates first, with the total",
			{ updatesCount: 12, securityUpdatesCount: 3 },
			{},
			"web-01 is online; 3 security updates are waiting (12 in total).",
		],
		[
			"only security updates",
			{ updatesCount: 1, securityUpdatesCount: 1 },
			{},
			"web-01 is online; 1 security update is waiting.",
		],
		[
			"non-security updates",
			{ updatesCount: 4 },
			{},
			"web-01 is online; 4 non-security updates are waiting.",
		],
		[
			"updates and a reboot",
			{ updatesCount: 4, securityUpdatesCount: 2, needs_reboot: true },
			{},
			"web-01 is online; 2 security updates are waiting (4 in total) and it needs a reboot.",
		],
		[
			"up to date but needs a reboot",
			{ needs_reboot: true },
			{},
			"web-01 is online and up to date, but it needs a reboot.",
		],
		[
			"offline: counts are from the last report",
			{
				last_update: minutesAgo(200),
				updatesCount: 12,
				securityUpdatesCount: 3,
			},
			{ wsStatus: offlineFor(3 * 3600 + 120) },
			"web-01 has been offline for 3 hours; at its last report 3 security updates were waiting (12 in total).",
		],
		[
			"offline and up to date at its last report",
			{},
			{ wsStatus: offlineFor(600) },
			"web-01 has been offline for 10 minutes; it was up to date at its last report.",
		],
		[
			"offline for an unknown time",
			{},
			{ wsStatus: { connected: false, disconnected_seconds_ago: null } },
			"web-01 is offline; it was up to date at its last report.",
		],
		[
			"reconnecting inside the grace window",
			{ updatesCount: 2 },
			{ wsStatus: offlineFor(10) },
			"web-01 lost its connection a moment ago and may be reconnecting; 2 non-security updates are waiting.",
		],
		[
			"report overdue while connected",
			{ last_update: minutesAgo(90) },
			{},
			"web-01 is online but its latest report is overdue.",
		],
		[
			"report rejected",
			{
				report_rejected_at: minutesAgo(30),
				updatesCount: 5,
				securityUpdatesCount: 1,
			},
			{},
			"web-01 is online but the server is refusing its package reports; at its last accepted report 1 security update was waiting (5 in total).",
		],
		[
			"patch run in progress",
			{ updatesCount: 5 },
			{ patchRunActive: true },
			"web-01 is being patched.",
		],
		[
			"patched, waiting for the next report",
			{ updatesCount: 5, awaiting_post_patch_report_run_id: "run-1" },
			{},
			"web-01 has been patched and PatchMon is waiting for its next report.",
		],
		[
			"connection not loaded yet",
			{},
			{ wsStatus: null },
			"web-01 is reporting and up to date.",
		],
	])("%s", (_label, overrides, opts, expected) => {
		expect(say(overrides, opts)).toBe(expected);
	});

	it("says a host that never reported is waiting, whatever else is set", () => {
		expect(
			say(
				{ status: "pending", needs_reboot: true, updatesCount: 3 },
				{ wsStatus: offlineFor(9999) },
			),
		).toBe(
			"web-01 is waiting for its first report; the agent has not sent any data yet.",
		);
	});

	it("puts a reboot in progress ahead of the dropped connection it causes", () => {
		expect(
			say(
				{ needs_reboot: true },
				{
					wsStatus: offlineFor(600),
					latestReboot: { status: "rebooting", created_at: minutesAgo(2) },
				},
			),
		).toBe("web-01 is rebooting.");
	});

	it("does not call a reboot that is only sent rebooting yet", () => {
		expect(
			say({}, { latestReboot: { status: "sent", created_at: minutesAgo(1) } }),
		).toBe("A reboot has been sent to web-01.");
	});

	it("does not claim online for a refused report when the connection is unknown", () => {
		expect(say({ report_rejected_at: minutesAgo(5) }, { wsStatus: null })).toBe(
			"The server is refusing web-01's package reports; it was up to date at its last accepted report.",
		);
	});

	it("reports the outcome of a recent failed reboot", () => {
		expect(
			say(
				{ needs_reboot: true },
				{
					latestReboot: {
						status: "failed",
						completed_at: minutesAgo(60),
					},
				},
			),
		).toBe(
			"web-01 is online and up to date, but it needs a reboot and the last reboot failed.",
		);
		expect(
			say(
				{},
				{
					latestReboot: { status: "refused", completed_at: minutesAgo(60) },
				},
			),
		).toBe(
			"web-01 is online and up to date, but the agent refused the last reboot.",
		);
	});

	it("drops a failed reboot older than the notice window", () => {
		expect(
			say(
				{},
				{
					latestReboot: {
						status: "timed_out",
						completed_at: minutesAgo(8 * 24 * 60),
					},
				},
			),
		).toBe("web-01 is online and up to date.");
	});

	it("mentions a queued or scheduled reboot", () => {
		expect(
			say(
				{ needs_reboot: true, updatesCount: 1 },
				{
					latestReboot: {
						status: "queued",
						scheduled_at: new Date(NOW + 3600000).toISOString(),
					},
				},
			),
		).toBe(
			"web-01 is online; 1 non-security update is waiting, it needs a reboot and a reboot is scheduled.",
		);
	});

	it("is always one sentence", () => {
		const s = say(
			{
				needs_reboot: true,
				updatesCount: 9,
				securityUpdatesCount: 2,
				last_update: minutesAgo(300),
			},
			{
				wsStatus: offlineFor(7200),
				latestReboot: { status: "failed", completed_at: minutesAgo(10) },
			},
		);
		expect(s.match(/\.(\s|$)/g)).toHaveLength(1);
	});

	it("falls back to the hostname and handles a missing host", () => {
		expect(say({ friendly_name: "", hostname: "db-2" })).toBe(
			"db-2 is online and up to date.",
		);
		expect(hostStatusSentence({ host: null })).toBe("");
	});
});

describe("connectionState", () => {
	it("follows the WS pill's grace window", () => {
		expect(connectionState(undefined)).toBe("unknown");
		expect(connectionState(online)).toBe("online");
		expect(connectionState(offlineFor(30), 30)).toBe("reconnecting");
		expect(connectionState(offlineFor(31), 30)).toBe("offline");
		expect(connectionState({ connected: false }, 30)).toBe("offline");
	});
});

describe("formatOfflineDuration", () => {
	it.each([
		[20, "less than a minute"],
		[60, "1 minute"],
		[3599, "59 minutes"],
		[3600, "1 hour"],
		[86399, "23 hours"],
		[2 * 86400, "2 days"],
	])("%i seconds is %s", (seconds, expected) => {
		expect(formatOfflineDuration(seconds)).toBe(expected);
	});
});

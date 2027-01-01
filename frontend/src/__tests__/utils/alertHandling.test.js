import { afterEach, describe, expect, it } from "vitest";
import {
	alertAge,
	applyAction,
	applyAssignment,
	formatSpan,
	historySentence,
	metadataRows,
	withServerReason,
} from "../../utils/alertHandling";
import { formatDate, setGlobalTimezone } from "../../utils/api";

const ctx = {
	meId: "me",
	people: { sam: "Sam Jones" },
	actions: [{ name: "acknowledged", display_name: "Acknowledge" }],
};

describe("historySentence", () => {
	it("names the system for entries without a user", () => {
		expect(
			historySentence(
				{
					action: "assigned",
					user_id: null,
					user: {},
					metadata: { assigned_to: "sam", system_action: true },
				},
				ctx,
			),
		).toBe("Assigned to Sam Jones by the system");
		expect(historySentence({ action: "created", user: {} }, ctx)).toBe(
			"Raised by the system",
		);
	});

	it("says you for the signed-in user and their name for others", () => {
		expect(
			historySentence(
				{ action: "acknowledged", user_id: "me", user: { id: "me" } },
				ctx,
			),
		).toBe("Acknowledged by you");
		expect(
			historySentence(
				{
					action: "silenced",
					user_id: "bob",
					user: { id: "bob", username: "bob" },
				},
				ctx,
			),
		).toBe("Silenced by bob");
		expect(
			historySentence(
				{
					action: "assigned",
					user_id: "bob",
					user: { id: "bob", username: "bob" },
					metadata: { assigned_to: "bob" },
				},
				ctx,
			),
		).toBe("Taken by bob");
		expect(
			historySentence(
				{
					action: "assigned",
					user: { id: "bob", username: "bob" },
					metadata: { assigned_to: "zed" },
				},
				ctx,
			),
		).toBe("Assigned to another user by bob");
	});
});

describe("alertAge", () => {
	const now = Date.parse("2026-12-03T12:00:00Z");
	it("says how long an open alert has been open", () => {
		expect(alertAge({ created_at: "2026-12-03T09:00:00Z" }, now)).toBe(
			"Open for 3 h",
		);
		expect(alertAge({ created_at: "2026-12-03T11:20:00Z" }, now)).toBe(
			"Open for 40 min",
		);
		expect(alertAge({ created_at: "2026-11-30T09:00:00Z" }, now)).toBe(
			"Open for 3 days 3 h",
		);
	});

	it("says how long a resolved alert took", () => {
		expect(
			alertAge(
				{
					created_at: "2026-12-03T09:00:00Z",
					resolved_at: "2026-12-03T09:40:00Z",
					handling_state: "resolved",
				},
				now,
			),
		).toBe("Resolved after 40 min");
	});

	it("formats short spans", () => {
		expect(formatSpan(10_000)).toBe("under a minute");
		expect(formatSpan(2 * 3600_000 + 5 * 60_000)).toBe("2 h 5 min");
	});
});

describe("metadataRows", () => {
	afterEach(() => setGlobalTimezone(null));

	it("shows labelled rows with Yes and No instead of raw JSON", () => {
		const rows = metadataRows({
			threshold: 5,
			host_name: "web-01",
			system_action: true,
			reboot_required: false,
			host_id: "h-1",
			empty: null,
		});
		expect(rows.map((r) => [r.label, r.value])).toEqual([
			["Host name", "web-01"],
			["Host ID", "h-1"],
			["Reboot required", "No"],
			["Threshold", "5"],
		]);
		expect(rows.find((r) => r.key === "host_id").machine).toBe(true);
	});

	it("labels what the credential and MCP client alerts hold", () => {
		const labels = (metadata) =>
			Object.fromEntries(metadataRows(metadata).map((r) => [r.key, r.label]));
		expect(
			labels({
				access: "host: get",
				allowed_ip_count: 1,
				allowed_ip_ranges: ["10.0.0.1"],
				can_reboot_hosts: false,
				can_start_patching: true,
				created_by: "sam",
				created_by_id: "u-1",
				credential_id: "c-1",
				credential_kind: "scoped API credential",
				credential_name: "Ansible",
				expires_at: "2099-12-31T23:59:00Z",
				reach: "Reaches all hosts.",
			}),
		).toEqual({
			access: "Access",
			allowed_ip_count: "IP addresses",
			allowed_ip_ranges: "Allowed IP addresses",
			can_reboot_hosts: "Can reboot hosts",
			can_start_patching: "Can start patching",
			created_by: "Created by",
			created_by_id: "Created by ID",
			credential_id: "Credential ID",
			credential_kind: "Credential kind",
			credential_name: "Credential name",
			expires_at: "Expires at",
			reach: "Reach",
		});
		expect(
			labels({
				client_id: "codex",
				client_name: "Codex",
				source: "database",
				user_id: "u-1",
				username: "sam",
			}),
		).toEqual({
			client_id: "Client ID",
			client_name: "Client name",
			source: "Source",
			user_id: "User ID",
			username: "Username",
		});
	});

	// The same moments and texts as in credential_event_test.go.
	it.each([
		[
			"Europe/London",
			"2027-03-28T00:30:00Z",
			"28 March 2027, 00:30 London time",
		],
		[
			"America/New_York",
			"2027-03-27T20:30:00-04:00",
			"27 March 2027, 20:30 New York time",
		],
		[
			"Europe/London",
			"2027-03-28T02:30:00+01:00",
			"28 March 2027, 02:30 London time",
		],
		[
			"America/New_York",
			"2027-12-31T18:59:00-05:00",
			"31 December 2027, 18:59 New York time",
		],
		["UTC", "2027-07-01T12:00:00Z", "1 July 2027, 12:00 UTC"],
		[
			"Europe/London",
			"2027-01-01T00:05:00Z",
			"1 January 2027, 00:05 London time",
		],
	])(
		"shows a credential's expiry in %s as its message does",
		(zone, at, text) => {
			setGlobalTimezone("Asia/Tokyo");
			const rows = metadataRows({
				credential_id: "c-1",
				expires_at: at,
				expires_at_timezone: zone,
			});
			expect(rows.map((r) => [r.label, r.value])).toEqual([
				["Credential ID", "c-1"],
				["Expires at", text],
			]);
		},
	);

	it.each([
		[
			"an offset that the browser's own data does not have",
			"Africa/Casablanca",
			"2027-12-31T20:59:59-03:00",
			"31 December 2027, 20:59 Casablanca time",
		],
		[
			"a zone the browser does not know",
			"Factory",
			"2027-07-01T14:30:00+02:00",
			"1 July 2027, 14:30 Factory",
		],
		[
			"an alert without a zone, whose message is in UTC",
			undefined,
			"2027-07-01T23:30:00Z",
			"1 July 2027, 23:30 UTC",
		],
		[
			"an offset without a zone",
			undefined,
			"2027-07-02T01:30:00+02:00",
			"1 July 2027, 23:30 UTC",
		],
		["a value that is not a date", "Europe/London", "soon", "soon"],
		[
			"a date that does not exist",
			"Europe/London",
			"2027-13-45T99:99:00Z",
			"2027-13-45T99:99:00Z",
		],
	])("shows the expiry for %s", (_, zone, at, text) => {
		setGlobalTimezone("Asia/Tokyo");
		const rows = metadataRows({
			credential_id: "c-1",
			expires_at: at,
			expires_at_timezone: zone,
		});
		expect(rows.find((r) => r.key === "expires_at").value).toBe(text);
	});

	it("leaves the times of other alerts alone", () => {
		setGlobalTimezone("Asia/Tokyo");
		const at = "2027-07-01T12:00:00Z";
		expect(metadataRows({ expires_at: at })[0].value).toBe(formatDate(at));
		expect(metadataRows({ credential_id: "c-1" })).toHaveLength(1);
	});

	it.each([
		["database", "Registered"],
		["metadata_document", "Metadata document"],
		["something_else", "something_else"],
	])("shows the source %s as the Clients table does", (source, value) => {
		expect(metadataRows({ source })[0].value).toBe(value);
	});
});

describe("optimistic patches", () => {
	const me = { id: "me", username: "me" };
	const open = {
		id: "a1",
		handling_state: "urgent",
		is_active: true,
		current_state: null,
	};

	it("moves an acknowledged alert into hand", () => {
		const next = applyAction(open, "acknowledged", {
			me,
			isStateAction: false,
			now: "2026-12-03T12:00:00Z",
		});
		expect(next.handling_state).toBe("in_hand");
		expect(next.current_state.action).toBe("acknowledged");
		expect(next.current_state.user.id).toBe("me");
	});

	it("closes an alert on a state action", () => {
		const next = applyAction(open, "resolved", { me, isStateAction: true });
		expect(next.handling_state).toBe("resolved");
		expect(next.is_active).toBe(false);
		expect(next.resolved_at).toBeTruthy();
	});

	it("assigns and unassigns", () => {
		expect(applyAssignment(open, me).assigned_to_user_id).toBe("me");
		expect(applyAssignment(open, null).users_assigned).toBeNull();
	});

	it("turns a refusal into a sentence", () => {
		expect(
			withServerReason("Could not acknowledge the alert.", {
				response: { status: 403, data: { error: "Forbidden" } },
			}),
		).toBe("Could not acknowledge the alert. Your role does not allow this.");
	});
});

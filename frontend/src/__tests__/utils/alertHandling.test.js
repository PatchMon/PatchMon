import { describe, expect, it } from "vitest";
import {
	alertAge,
	applyAction,
	applyAssignment,
	formatSpan,
	historySentence,
	metadataRows,
	withServerReason,
} from "../../utils/alertHandling";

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

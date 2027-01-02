import { afterEach, describe, expect, it, vi } from "vitest";
import api from "../../utils/api";
import {
	apiErrorCode,
	applyResultMessage,
	coordinationAPI,
	cyclePath,
	fieldErrors,
	pendingSummary,
	policiesAPI,
	policyOverridesAPI,
	refusalMessage,
	refusedHostIds,
	rolloutsAPI,
} from "../../utils/policiesApi";

afterEach(() => vi.restoreAllMocks());

const err = (status, data) => ({ response: { status, data } });

describe("policy API paths", () => {
	it("encodes IDs and sends the documented bodies", async () => {
		const post = vi.spyOn(api, "post").mockResolvedValue({ data: {} });
		const put = vi.spyOn(api, "put").mockResolvedValue({ data: {} });
		await policiesAPI.reorder(["a", "b"]);
		await policiesAPI.addAssignment("p/1", "group", "g1");
		await rolloutsAPI.skipHost("r#1", 2, "h1");
		await rolloutsAPI.cancel("r1", 1);
		await policyOverridesAPI.put("h 1", { version: 1 });
		await coordinationAPI.update("c?1", { name: "x" });
		expect(post.mock.calls).toEqual([
			["/policies/reorder", { policy_ids: ["a", "b"] }],
			[
				"/policies/p%2F1/assignments",
				{ target_type: "group", target_id: "g1" },
			],
			["/rollouts/r%231/skip-host", { from_ring: 2, host_id: "h1" }],
			["/rollouts/r1/cancel", { from_ring: 1 }],
		]);
		expect(put.mock.calls).toEqual([
			["/hosts/h%201/policy-override", { settings: { version: 1 } }],
			["/coordination-rules/c%3F1", { name: "x" }],
		]);
	});

	it("keeps the status of a bulk apply so 207 can be shown", async () => {
		vi.spyOn(api, "post").mockResolvedValue({
			status: 207,
			data: { hosts: 10, hosts_enqueued: 4 },
		});
		await expect(policiesAPI.applyPending("p1")).resolves.toEqual({
			status: 207,
			hosts: 10,
			hosts_enqueued: 4,
		});
	});
});

describe("error helpers", () => {
	it("maps field paths without the settings prefix", () => {
		expect(
			fieldErrors(
				err(400, {
					fields: [
						{ field: "settings.schedule.nth", message: "is required" },
						{ field: "name", message: "is required" },
						{ field: "settings", message: "must be a JSON object" },
					],
				}),
			),
		).toEqual({
			"schedule.nth": "is required",
			name: "is required",
			settings: "must be a JSON object",
		});
		expect(fieldErrors(new Error("x"))).toEqual({});
	});

	it("names schedules instead of their identifiers", () => {
		expect(
			fieldErrors(
				err(400, {
					fields: [
						{
							field: "settings.schedule.nth",
							message: "is required with recurrence monthly_nth_weekday",
						},
						{
							field: "settings.schedule.offset_days",
							message: "is only used with recurrence patch_tuesday",
						},
					],
				}),
			),
		).toEqual({
			"schedule.nth": 'is required with the "Monthly, by weekday" schedule',
			"schedule.offset_days": "is only used with the Patch Tuesday schedule",
		});
	});

	it("explains each refusal code", () => {
		for (const code of [
			"approval_rules_permission_required",
			"override_cannot_loosen_approval",
			"coordination_cycle",
			"coordination_graph_too_large",
			"coordination_rule_limit",
			"coordination_check_busy",
			"integrations_permission_required",
			"legacy_patch_policies_read_only",
		]) {
			const e = err(400, { code, error: "raw" });
			expect(apiErrorCode(e)).toBe(code);
			expect(refusalMessage(e)).not.toBe("raw");
		}
		expect(
			refusalMessage(err(403, { code: "approval_rules_permission_required" })),
		).toContain("Manage Approval Rules");
		expect(
			refusalMessage(
				err(403, {
					code: "patching_permission_required",
					group_name: "Web",
				}),
			),
		).toBe(
			'Starting patch runs automatically, or changing how a host with automatic runs is patched, needs the "Manage Patching" permission. Hosts that join the group "Web" later would be affected.',
		);
		expect(
			refusalMessage(
				err(403, {
					code: "reporting_permission_required",
					group_name: "Web",
					group_deleted: true,
				}),
			),
		).toBe(
			'Changing host agent down alerts needs the "Manage Hosts" permission. New hosts from the enrolment tokens of the group "Web" would be affected.',
		);
		expect(
			refusalMessage(err(503, { code: "coordination_check_busy" })),
		).toMatch(/Try again/);
	});

	it("falls back to the server message, then the fallback", () => {
		expect(refusalMessage(err(409, { error: "Policy not found" }))).toBe(
			"Policy not found",
		);
		expect(refusalMessage(err(500, {}), "Nope")).toBe("Nope");
		expect(refusalMessage(new Error("net"))).toMatch(/reach the server/);
	});

	it("reads host IDs and cycles only when present", () => {
		expect(refusedHostIds(err(403, { host_ids: ["h1", "h2"] }))).toEqual([
			"h1",
			"h2",
		]);
		expect(refusedHostIds(err(403, {}))).toEqual([]);
		expect(cyclePath(err(400, { cycle: ["r1", "h1", "r2"] }))).toEqual([
			"r1",
			"h1",
			"r2",
		]);
	});
});

describe("applyResultMessage", () => {
	it("says what happens to connected and offline agents", () => {
		const m = applyResultMessage({ status: 202, hosts: 3 });
		expect(m.kind).toBe("success");
		expect(m.text).toMatch(/Connected agents get the change now/);
		expect(m.text).toMatch(/next check-in/);
	});

	it("warns on a partial apply", () => {
		expect(
			applyResultMessage({ status: 207, hosts: 10, hosts_enqueued: 4 }),
		).toEqual({
			kind: "warning",
			text: "Only part of the apply could be queued: 4 of 10 hosts. Apply again to retry the rest.",
		});
	});

	it("says how many hosts were already being applied", () => {
		expect(
			applyResultMessage({ status: 202, hosts: 10, hosts_already_queued: 3 })
				.text,
		).toBe(
			"Applying to 7 hosts. Connected agents get the change now, offline agents at their next check-in, and hosts that are being patched or rebooted once that has finished. 3 were already being applied.",
		);
		expect(
			applyResultMessage({ status: 202, hosts: 1, hosts_already_queued: 0 })
				.text,
		).not.toMatch(/already/);
		expect(
			applyResultMessage({ status: 202, hosts: 4, hosts_already_queued: 4 }),
		).toEqual({
			kind: "info",
			text: "All 4 hosts were already being applied.",
		});
		expect(
			applyResultMessage({
				status: 207,
				hosts: 10,
				hosts_enqueued: 4,
				hosts_already_queued: 1,
			}).text,
		).toBe(
			"Only part of the apply could be queued: 4 of 10 hosts. 1 was already being applied. Apply again to retry the rest.",
		);
	});

	it("handles a policy with nothing waiting", () => {
		expect(applyResultMessage({ status: 202, hosts: 0 }).kind).toBe("info");
	});
});

describe("pendingSummary", () => {
	it("counts hosts waiting and those already applied", () => {
		expect(pendingSummary({ pending_hosts: 3, pending_requested: 0 })).toBe(
			"3 hosts have integration changes waiting.",
		);
		expect(pendingSummary({ pending_hosts: 1, pending_requested: 1 })).toMatch(
			/1 host has .*All are already applied/,
		);
		expect(pendingSummary({ pending_hosts: 4, pending_requested: 1 })).toMatch(
			/1 of them is already applied and goes to the agent/,
		);
	});
});

describe("paged policy reads", () => {
	it("sends limit and offset", async () => {
		const get = vi.spyOn(api, "get").mockResolvedValue({ data: {} });
		await policiesAPI.governedHosts("p 1", { offset: 50 });
		await policyOverridesAPI.list({ limit: 10 });
		expect(get.mock.calls).toEqual([
			["/policies/p%201/hosts", { params: { limit: 50, offset: 50 } }],
			["/policy-overrides", { params: { limit: 10, offset: 0 } }],
		]);
	});
});

import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("../../utils/api", () => ({
	default: { get: vi.fn(), post: vi.fn() },
}));

import api from "../../utils/api";
import {
	REBOOT_REASONS,
	rebootAPI,
	rebootAvailability,
	rebootErrorMessage,
	rebootHostRecord,
	rebootReasonText,
	rebootRefusal,
} from "../../utils/rebootApi";

const err = (status, data) => ({ response: { status, data } });

describe("rebootAvailability from the server's fields", () => {
	it("is available when the server says so", () => {
		expect(rebootAvailability({ reboot_available: true })).toMatchObject({
			available: true,
			schedulable: true,
			reason: null,
		});
	});

	it("keeps the server's reason, message and fix", () => {
		const state = rebootAvailability({
			reboot_available: false,
			reboot_schedulable: false,
			reboot_unavailable_reason: "policy_forbids",
			reboot_unavailable_message: "Server message.",
			reboot_unavailable_fix: "Server fix.",
		});
		expect(state).toEqual({
			available: false,
			schedulable: false,
			reason: "policy_forbids",
			message: "Server message.",
			fix: "Server fix.",
		});
	});

	it("falls back to built-in text when the server sends none", () => {
		const state = rebootAvailability({
			reboot_available: false,
			reboot_unavailable_reason: "reboots_disabled",
		});
		expect(state.message).toMatch(/turned off/);
		expect(state.fix).toMatch(/REBOOTS_ENABLED/);
		expect(state.schedulable).toBe(false);
	});

	it("lets an offline host be scheduled", () => {
		const state = rebootAvailability({
			reboot_available: false,
			reboot_schedulable: true,
			reboot_unavailable_reason: "offline",
		});
		expect(state).toMatchObject({
			available: false,
			schedulable: true,
			reason: REBOOT_REASONS.OFFLINE,
		});
	});

	it("trusts the live connection over a stale offline reason", () => {
		const host = {
			reboot_available: false,
			reboot_schedulable: true,
			reboot_unavailable_reason: "offline",
		};
		expect(rebootAvailability(host, { connected: true }).available).toBe(true);
		expect(
			rebootAvailability({ reboot_available: true }, { connected: false }),
		).toMatchObject({ available: false, reason: "offline", schedulable: true });
	});

	it("never lets a live connection override a policy refusal", () => {
		expect(
			rebootAvailability(
				{
					reboot_available: false,
					reboot_unavailable_reason: "policy_forbids",
				},
				{ connected: true },
			).available,
		).toBe(false);
	});
});

describe("rebootAvailability without the server's fields", () => {
	it("works the reason out from the host record", () => {
		expect(rebootAvailability({}, { canReboot: false }).reason).toBe(
			"no_permission",
		);
		expect(rebootAvailability({ agent_permissions: null }).reason).toBe(
			"agent_update_required",
		);
		expect(
			rebootAvailability({ agent_permissions: { allow_reboot: false } }).reason,
		).toBe("policy_forbids");
		expect(
			rebootAvailability({ agent_permissions: { allow_reboot: true } })
				.available,
		).toBe(true);
	});

	it("gives the Windows policy.yaml path on Windows", () => {
		expect(rebootReasonText("policy_forbids", "windows").fix).toMatch(
			/ProgramData/,
		);
		expect(rebootReasonText("policy_forbids", "ubuntu").fix).toMatch(
			/PATCHMON_ALLOW_REBOOT=1/,
		);
	});
});

describe("rebootRefusal", () => {
	it("maps reboot_not_permitted to the policy state", () => {
		const state = rebootRefusal(
			err(422, {
				code: "reboot_not_permitted",
				reboot_unavailable_reason: "policy_forbids",
			}),
		);
		expect(state).toMatchObject({
			available: false,
			schedulable: false,
			reason: "policy_forbids",
		});
		expect(state.fix).toMatch(/allow_reboot: true/);
	});

	it("prefers the server's message and fix", () => {
		const state = rebootRefusal(
			err(422, {
				code: "reboots_disabled",
				error: "Reboots are turned off.",
				reboot_unavailable_reason: "reboots_disabled",
				reboot_unavailable_fix:
					"Contact the administrator who runs your PatchMon server.",
			}),
		);
		expect(state).toMatchObject({
			reason: "reboots_disabled",
			message: "Reboots are turned off.",
			fix: "Contact the administrator who runs your PatchMon server.",
		});
	});

	it("maps the other refusals and ignores conflicts", () => {
		expect(rebootRefusal(err(422, { code: "reboots_disabled" })).reason).toBe(
			"reboots_disabled",
		);
		expect(
			rebootRefusal(err(422, { code: "agent_update_required" })).reason,
		).toBe("agent_update_required");
		expect(rebootRefusal(err(403, {})).reason).toBe("no_permission");
		expect(rebootRefusal(err(409, { error: "busy" }))).toBeNull();
	});
});

describe("rebootErrorMessage", () => {
	it("keeps the server's conflict message", () => {
		expect(
			rebootErrorMessage(err(409, { error: "Reboot already active" })),
		).toBe("Reboot already active");
		expect(rebootErrorMessage(err(409, {}))).toMatch(/in progress/);
	});

	it("explains a staggered schedule that runs past 30 days", () => {
		expect(
			rebootErrorMessage(
				err(400, { code: "scheduled_at_too_far", error: "x" }),
			),
		).toMatch(
			/more than 30 days from now; pick an earlier time or a shorter gap/,
		);
	});

	it("explains a scheduled time that has passed", () => {
		expect(
			rebootErrorMessage(
				err(400, { code: "scheduled_at_in_past", error: "x" }),
			),
		).toMatch(/already passed/);
	});

	it("names a missing permission", () => {
		expect(rebootErrorMessage(err(403, {}))).toMatch(/cannot reboot/);
	});
});

describe("rebootHostRecord", () => {
	it("keeps the fields the reboot dialog needs", () => {
		const rec = rebootHostRecord({
			id: "h1",
			api_id: "a1",
			friendly_name: "alpha",
			reboot_available: false,
			reboot_unavailable_reason: "offline",
			extra: "dropped",
		});
		expect(rec).toMatchObject({
			id: "h1",
			api_id: "a1",
			friendly_name: "alpha",
			reboot_available: false,
			reboot_unavailable_reason: "offline",
		});
		expect(rec.extra).toBeUndefined();
	});
});

describe("rebootAPI", () => {
	beforeEach(() => {
		api.post.mockReset();
		api.get.mockReset();
	});

	it("clamps delays and sends the bulk contract with a reason", async () => {
		api.post.mockResolvedValue({ data: { created: [{ host_id: "h1" }] } });
		const res = await rebootAPI.bulkReboot(["h1", "h2"], {
			delay_seconds: 99999,
			stagger_seconds: -4,
			reason: "  kernel  ",
		});
		expect(api.post).toHaveBeenCalledWith("/hosts/bulk/reboot", {
			host_ids: ["h1", "h2"],
			delay_seconds: 3600,
			stagger_seconds: 0,
			reason: "kernel",
		});
		expect(res).toEqual({ created: [{ host_id: "h1" }], skipped: [] });
	});

	it("sends a scheduled time for a bulk reboot instead of a delay", async () => {
		api.post.mockResolvedValue({ data: {} });
		await rebootAPI.bulkReboot(["h1"], {
			delay_seconds: 60,
			stagger_seconds: 30,
			scheduled_at: "2030-01-01T00:00:00.000Z",
		});
		expect(api.post).toHaveBeenCalledWith("/hosts/bulk/reboot", {
			host_ids: ["h1"],
			scheduled_at: "2030-01-01T00:00:00.000Z",
			stagger_seconds: 30,
		});
	});

	it("posts a delay, or a scheduled time instead of a delay", async () => {
		api.post.mockResolvedValue({ data: { reboot: { id: "r1" } } });
		await rebootAPI.rebootHost("h/1", { delay_seconds: 60 });
		expect(api.post).toHaveBeenCalledWith("/hosts/h%2F1/reboot", {
			delay_seconds: 60,
		});
		await rebootAPI.rebootHost("h1", {
			scheduled_at: "2030-01-01T00:00:00.000Z",
			reason: "",
		});
		expect(api.post).toHaveBeenLastCalledWith("/hosts/h1/reboot", {
			scheduled_at: "2030-01-01T00:00:00.000Z",
		});
	});

	it("caps the reason at 500 characters", async () => {
		api.post.mockResolvedValue({ data: {} });
		await rebootAPI.rebootHost("h1", { reason: "x".repeat(600) });
		expect(api.post.mock.calls[0][1].reason).toHaveLength(500);
	});
});

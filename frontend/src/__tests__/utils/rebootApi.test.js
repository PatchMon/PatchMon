import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("../../utils/api", () => ({
	default: { get: vi.fn(), post: vi.fn() },
}));

import api from "../../utils/api";
import {
	AGENT_UPDATE_REQUIRED_MESSAGE,
	normaliseReboots,
	REBOOT_POLICY_DISABLED_MESSAGE,
	rebootAPI,
	rebootBlocked,
	rebootBlockReason,
	rebootErrorMessage,
} from "../../utils/rebootApi";

describe("rebootBlockReason", () => {
	it("explains policy blocks and old agents, and allows unknown", () => {
		expect(
			rebootBlockReason({ agent_permissions: { allow_reboot: false } }),
		).toBe(REBOOT_POLICY_DISABLED_MESSAGE);
		expect(rebootBlockReason({ agent_permissions: null })).toBe(
			AGENT_UPDATE_REQUIRED_MESSAGE,
		);
		expect(
			rebootBlockReason({ agent_permissions: { allow_reboot: true } }),
		).toBeNull();
		expect(rebootBlockReason({})).toBeNull();
		expect(rebootBlocked({ agent_permissions: null })).toBe(true);
	});
});

describe("rebootErrorMessage", () => {
	const err = (status, data) => ({ response: { status, data } });

	it("explains a policy refusal", () => {
		expect(
			rebootErrorMessage(
				err(422, { code: "reboot_not_permitted", error: "x" }),
			),
		).toBe(REBOOT_POLICY_DISABLED_MESSAGE);
	});

	it("explains an agent that needs updating", () => {
		expect(
			rebootErrorMessage(err(422, { code: "agent_update_required" })),
		).toBe(AGENT_UPDATE_REQUIRED_MESSAGE);
	});

	it("names a missing permission", () => {
		expect(rebootErrorMessage(err(403, {}))).toMatch(/permission/);
	});

	it("keeps the server's conflict message", () => {
		expect(
			rebootErrorMessage(err(409, { error: "Reboot already active" })),
		).toBe("Reboot already active");
		expect(rebootErrorMessage(err(409, {}))).toMatch(/in progress/);
	});
});

describe("normaliseReboots", () => {
	it("accepts a bare array or a wrapped list", () => {
		expect(normaliseReboots([{ id: "a" }])).toEqual([{ id: "a" }]);
		expect(normaliseReboots({ reboots: [{ id: "b" }] })).toEqual([{ id: "b" }]);
		expect(normaliseReboots(null)).toEqual([]);
	});
});

describe("rebootAPI", () => {
	beforeEach(() => {
		api.post.mockReset();
		api.get.mockReset();
	});

	it("clamps delays and sends the bulk contract", async () => {
		api.post.mockResolvedValue({ data: { created: [{ host_id: "h1" }] } });
		const res = await rebootAPI.bulkReboot(["h1", "h2"], {
			delay_seconds: 99999,
			stagger_seconds: -4,
		});
		expect(api.post).toHaveBeenCalledWith("/hosts/bulk/reboot", {
			host_ids: ["h1", "h2"],
			delay_seconds: 3600,
			stagger_seconds: 0,
		});
		expect(res).toEqual({ created: [{ host_id: "h1" }], skipped: [] });
	});

	it("posts a single reboot with its delay", async () => {
		api.post.mockResolvedValue({ data: { reboot: { id: "r1" } } });
		await rebootAPI.rebootHost("h/1", { delay_seconds: 60 });
		expect(api.post).toHaveBeenCalledWith("/hosts/h%2F1/reboot", {
			delay_seconds: 60,
		});
	});
});

import { describe, expect, it, vi } from "vitest";
import {
	NO_START_TIME_OFFER,
	refusalText,
} from "../../ee/msp/client/clientActions";
import { offerImmediate } from "../../utils/offerImmediate";

const unset = {
	response: { data: { code: "manual_start_unset", error: "No number" } },
};

describe("offerImmediate", () => {
	it("starts again immediately once that is confirmed", async () => {
		const start = vi.fn().mockRejectedValueOnce(unset).mockResolvedValue("run");
		expect(await offerImmediate(async () => true, start)).toBe("run");
		expect(start.mock.calls).toEqual([
			[],
			[{ schedule_override: "immediate" }],
		]);
	});

	it("starts nothing when it is declined", async () => {
		const start = vi.fn().mockRejectedValue(unset);
		expect(await offerImmediate(async () => false, start)).toBeNull();
		expect(start).toHaveBeenCalledTimes(1);
	});

	it("can use its own words, for an MSP's client", async () => {
		const confirm = vi.fn().mockResolvedValue(false);
		await offerImmediate(
			confirm,
			vi.fn().mockRejectedValue(unset),
			NO_START_TIME_OFFER,
		);
		const { message } = confirm.mock.calls[0][0];
		expect(message).toContain("Ask your provider".toLowerCase());
		expect(message).not.toMatch(/policy|No number/i);
		expect(
			refusalText(
				{ response: { status: 409, data: unset.response.data } },
				"x",
			),
		).toBe(
			"No start time is set for patch runs on this host. Ask your provider to set one.",
		);
	});

	it("passes every other refusal on", async () => {
		const other = new Error("busy");
		const confirm = vi.fn();
		await expect(
			offerImmediate(confirm, vi.fn().mockRejectedValue(other)),
		).rejects.toBe(other);
		expect(confirm).not.toHaveBeenCalled();
	});
});

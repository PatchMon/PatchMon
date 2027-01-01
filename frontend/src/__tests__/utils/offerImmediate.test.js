import { describe, expect, it, vi } from "vitest";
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

	it("passes every other refusal on", async () => {
		const other = new Error("busy");
		const confirm = vi.fn();
		await expect(
			offerImmediate(confirm, vi.fn().mockRejectedValue(other)),
		).rejects.toBe(other);
		expect(confirm).not.toHaveBeenCalled();
	});
});

import { describe, expect, it } from "vitest";
import { ssgContentBehind } from "../../utils/ssgVersion";

describe("ssgContentBehind", () => {
	it.each([
		["0.1.79", "0.1.82", true],
		["0.1.82", "0.1.82", false],
		["0.1.83", "0.1.82", false],
		["0.1.9", "0.1.10", true],
		["0.1.82-1", "0.1.82", false],
		["0.1.79-2.el9", "0.1.82", true],
		["", "0.1.82", true],
		[undefined, "0.1.82", true],
		["0.1.79", "", false],
		["0.1", "0.1.0", true],
	])("host %s vs server %s is behind: %s", (host, server, want) => {
		expect(ssgContentBehind(host, server)).toBe(want);
	});
});

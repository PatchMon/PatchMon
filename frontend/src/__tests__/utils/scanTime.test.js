import { describe, expect, it } from "vitest";
import {
	compactScanTime,
	relativeScanTime,
} from "../../components/compliance/scanTime";

describe("compactScanTime", () => {
	it("returns progressively shorter candidates", () => {
		const d = new Date(2026, 9, 31, 12, 9, 58);
		expect(compactScanTime(d)).toEqual([
			"31 Oct 2026, 12:09",
			"31 Oct, 12:09",
			"31 Oct",
		]);
	});

	it("returns no candidates for an invalid date", () => {
		expect(compactScanTime("not a date")).toEqual([]);
		expect(relativeScanTime(undefined)).toEqual([]);
	});
});

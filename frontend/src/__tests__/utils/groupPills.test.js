import { describe, expect, it } from "vitest";
import { naturalRowWidth, resolveVisibleDots } from "../../utils/groupPills";

describe("resolveVisibleDots", () => {
	it("keeps text when natural width fits", () => {
		expect(resolveVisibleDots({ count: 3, natural: 200, width: 200 })).toBe(
			null,
		);
	});

	it("tolerates one pixel of rounding", () => {
		expect(resolveVisibleDots({ count: 3, natural: 201, width: 200 })).toBe(
			null,
		);
		expect(resolveVisibleDots({ count: 3, natural: 202, width: 200 })).toBe(3);
	});

	it("shows every dot when they fit but the text does not", () => {
		expect(resolveVisibleDots({ count: 3, natural: 300, width: 100 })).toBe(3);
	});

	it("shows as many dots as fit plus the overflow chip", () => {
		expect(resolveVisibleDots({ count: 10, natural: 900, width: 100 })).toBe(3);
	});

	it("shows only the chip when not even one dot fits", () => {
		expect(resolveVisibleDots({ count: 10, natural: 900, width: 30 })).toBe(0);
	});

	it("falls back to text for fewer than two groups or an unmeasured width", () => {
		expect(resolveVisibleDots({ count: 1, natural: 900, width: 10 })).toBe(
			null,
		);
		expect(resolveVisibleDots({ count: 3, natural: 900, width: 0 })).toBe(null);
	});
});

describe("naturalRowWidth", () => {
	it("sums child widths and gaps", () => {
		const row = document.createElement("div");
		for (const width of [10, 20, 30]) {
			const child = document.createElement("span");
			child.getBoundingClientRect = () => ({ width });
			row.appendChild(child);
		}
		expect(naturalRowWidth(row)).toBe(68);
	});
});

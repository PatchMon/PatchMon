import { describe, expect, it } from "vitest";
import {
	buildGroupLabels,
	contrastTextColor,
	labelPillWidth,
	naturalRowWidth,
	resolveVisiblePills,
} from "../../utils/groupPills";

describe("buildGroupLabels", () => {
	it("uses initials for multi-word names", () => {
		expect(buildGroupLabels(["Prod Web"])).toEqual(["PW"]);
		expect(buildGroupLabels(["eu west data"])).toEqual(["EWD"]);
	});

	it("uses the first three characters of single words", () => {
		expect(buildGroupLabels(["DMZ", "Staging"])).toEqual(["DMZ", "STA"]);
		expect(buildGroupLabels(["QA"])).toEqual(["QA"]);
	});

	it("lengthens a colliding label before using a suffix", () => {
		expect(buildGroupLabels(["Prod Web", "Pre Web"])).toEqual(["PW", "PRE"]);
		expect(buildGroupLabels(["Staging", "Stable"])).toEqual(["STA", "STAB"]);
	});

	it("falls back to a numeric suffix when lengthening cannot help", () => {
		expect(buildGroupLabels(["AB", "ab", "Ab"])).toEqual(["AB", "AB2", "AB3"]);
	});

	it("copes with names that have no letters or digits", () => {
		expect(buildGroupLabels(["---"])).toEqual(["#"]);
	});

	it("always returns unique labels", () => {
		const labels = buildGroupLabels(["Web 1", "Web 2", "Web 3", "Web 4"]);
		expect(new Set(labels).size).toBe(4);
	});
});

describe("labelPillWidth", () => {
	it("grows with the label and has a floor", () => {
		expect(labelPillWidth("A")).toBe(22);
		expect(labelPillWidth("PW")).toBe(24);
		expect(labelPillWidth("DMZ")).toBe(31);
	});
});

describe("contrastTextColor", () => {
	it("picks white on dark backgrounds and dark on light ones", () => {
		expect(contrastTextColor("#1e3a8a")).toBe("#ffffff");
		expect(contrastTextColor("#facc15")).toBe("#0f172a");
		expect(contrastTextColor("#fff")).toBe("#0f172a");
		expect(contrastTextColor("#000")).toBe("#ffffff");
	});

	it("falls back to white for unparseable colours", () => {
		expect(contrastTextColor("rebeccapurple")).toBe("#ffffff");
		expect(contrastTextColor(undefined)).toBe("#ffffff");
	});
});

describe("resolveVisiblePills", () => {
	it("keeps text when natural width fits", () => {
		expect(
			resolveVisiblePills({ widths: [24, 24, 24], natural: 200, width: 200 }),
		).toBe(null);
	});

	it("tolerates one pixel of rounding", () => {
		const widths = [24, 24, 24];
		expect(resolveVisiblePills({ widths, natural: 201, width: 200 })).toBe(
			null,
		);
		expect(resolveVisiblePills({ widths, natural: 202, width: 200 })).toBe(3);
	});

	it("shows every label when they fit but the text does not", () => {
		expect(
			resolveVisiblePills({ widths: [24, 31, 24], natural: 300, width: 100 }),
		).toBe(3);
	});

	it("shows as many labels as fit plus the overflow chip", () => {
		const widths = Array(10).fill(24);
		expect(resolveVisiblePills({ widths, natural: 900, width: 100 })).toBe(2);
		expect(resolveVisiblePills({ widths, natural: 900, width: 140 })).toBe(4);
	});

	it("accounts for differing label widths", () => {
		expect(
			resolveVisiblePills({
				widths: [38, 38, 38, 38],
				natural: 900,
				width: 100,
			}),
		).toBe(1);
	});

	it("shows only the chip when not even one label fits", () => {
		expect(
			resolveVisiblePills({
				widths: Array(10).fill(24),
				natural: 900,
				width: 30,
			}),
		).toBe(0);
	});

	it("falls back to text for fewer than two groups or an unmeasured width", () => {
		expect(resolveVisiblePills({ widths: [24], natural: 900, width: 10 })).toBe(
			null,
		);
		expect(
			resolveVisiblePills({ widths: [24, 24, 24], natural: 900, width: 0 }),
		).toBe(null);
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

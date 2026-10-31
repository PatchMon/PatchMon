import { describe, expect, it } from "vitest";
import {
	axisLabelsFit,
	fitChartOptions,
	legendFits,
	pickLegendPosition,
} from "../../components/charts/chartFit";
import { pickFittingText } from "../../components/ui/FitText";

const labelOpts = { usePointStyle: true, padding: 15 };

describe("legendFits", () => {
	it("fits a right legend only within half the available width", () => {
		const args = {
			textWidths: [60],
			fontSize: 12,
			labelOpts,
			availHeight: 200,
		};
		// 15 padding + (12 + 6 + 60) item + 10 slack = 103
		expect(legendFits({ ...args, position: "right", availWidth: 206 })).toBe(
			true,
		);
		expect(legendFits({ ...args, position: "right", availWidth: 204 })).toBe(
			false,
		);
	});

	it("rejects a bottom legend whose single item is wider than the chart", () => {
		expect(
			legendFits({
				position: "bottom",
				textWidths: [300],
				fontSize: 12,
				labelOpts,
				availWidth: 200,
				availHeight: 400,
			}),
		).toBe(false);
	});

	it("rejects a bottom legend taller than half the chart", () => {
		expect(
			legendFits({
				position: "bottom",
				textWidths: [150, 150, 150, 150, 150],
				fontSize: 12,
				labelOpts,
				availWidth: 200,
				availHeight: 200,
			}),
		).toBe(false);
	});
});

describe("pickLegendPosition", () => {
	const base = { fontSize: 12, labelOpts, availHeight: 220 };

	it("keeps the preferred side when it fits", () => {
		expect(
			pickLegendPosition("right", {
				...base,
				textWidths: [40],
				availWidth: 300,
			}),
		).toBe("right");
	});

	it("falls back to the bottom, then hides", () => {
		expect(
			pickLegendPosition("right", {
				...base,
				textWidths: [120],
				availWidth: 220,
			}),
		).toBe("bottom");
		expect(
			pickLegendPosition("right", {
				...base,
				textWidths: [400],
				availWidth: 220,
			}),
		).toBeNull();
	});
});

describe("axisLabelsFit", () => {
	it("allows labels up to half the width minus tick padding and length", () => {
		expect(axisLabelsFit({ textWidths: [81], availWidth: 200 })).toBe(true);
		expect(axisLabelsFit({ textWidths: [82], availWidth: 200 })).toBe(false);
	});
});

describe("fitChartOptions", () => {
	it("returns the options untouched until the size is known", () => {
		const options = { plugins: { legend: { position: "right" } } };
		expect(fitChartOptions(options, { labels: ["a"] }, null)).toBe(options);
	});
});

describe("pickFittingText", () => {
	const measure = (t) => t.length * 10;

	it("prefers the full text, then a shorter one, then nothing", () => {
		expect(pickFittingText(["Need Updates", "Updates"], 130, measure)).toBe(
			"Need Updates",
		);
		expect(pickFittingText(["Need Updates", "Updates"], 80, measure)).toBe(
			"Updates",
		);
		expect(
			pickFittingText(["Need Updates", "Updates"], 40, measure),
		).toBeNull();
	});
});

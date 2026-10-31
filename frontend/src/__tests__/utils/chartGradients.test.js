import { describe, expect, it } from "vitest";
import { arcColours } from "../../components/charts/chartFit";
import {
	barGradient,
	cacheSize,
	decorateArcDatasets,
	lighten,
	parseColor,
} from "../../components/charts/chartGradients";

describe("chartGradients", () => {
	it("parses hex and rgb colours", () => {
		expect(parseColor("#3B82F6")).toEqual([59, 130, 246, 1]);
		expect(parseColor("#fff")).toEqual([255, 255, 255, 1]);
		expect(parseColor("rgba(16, 185, 129, 0.08)")).toEqual([
			16, 185, 129, 0.08,
		]);
		expect(parseColor("not-a-colour")).toBeNull();
	});

	it("lightens towards white and leaves unknown colours alone", () => {
		expect(lighten("#000000", 0.5)).toBe("rgba(128, 128, 128, 1)");
		expect(lighten("transparent", 0.5)).toBe("transparent");
	});

	it("drops the arc border only when a single segment has a value", () => {
		const [single] = decorateArcDatasets([
			{ data: [5, 0, 0], backgroundColor: ["#10B981", "#EF4444", "#F59E0B"] },
		]);
		expect(single.borderWidth).toBe(0);
		expect(single.borderRadius).toBe(0);
		expect(typeof single.backgroundColor).toBe("function");
		expect(single.backgroundColor({ dataIndex: 1 })).toBe("#EF4444");

		const [multi] = decorateArcDatasets([
			{ data: [5, 2], backgroundColor: ["#10B981", "#EF4444"] },
		]);
		expect(multi.borderWidth).toBeUndefined();
	});

	it("keeps one cached gradient per colour as the chart resizes", () => {
		const chart = {
			ctx: {
				createLinearGradient: () => ({ addColorStop: () => {} }),
			},
			chartArea: { left: 0, top: 0, right: 100, bottom: 100 },
		};
		const fill = barGradient("#3B82F6", false);
		for (let w = 100; w < 160; w += 5) {
			chart.chartArea = { left: 0, top: 0, right: w, bottom: 100 };
			fill({ chart, dataIndex: 0 });
		}
		expect(cacheSize(chart)).toBe(1);
	});

	it("falls back to a solid colour when a legend colour is scriptable", () => {
		const colours = arcColours({
			labels: ["a", "b"],
			datasets: [{ backgroundColor: [() => "#123456", "#10B981"] }],
		});
		expect(colours[0]).toMatch(/^#/);
		expect(typeof colours[0]).toBe("string");
		expect(colours[1]).toBe("#10B981");
	});
});

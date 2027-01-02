import { describe, expect, it } from "vitest";
import { fitChart } from "../../components/charts/chartFit";

describe("fitChart pie legends", () => {
	const measure = (text) => String(text).length * 7;
	const pie = (labels) => ({
		labels,
		datasets: [{ data: labels.map(() => 1), backgroundColor: "#3B82F6" }],
	});
	const long = [
		"Alpine Linux 3.21.9",
		"Debian GNU/Linux 12 (bookworm)",
		"Ubuntu 24.04.5 LTS (Noble Numbat)",
	];

	it("puts the legend beside with room for every label in two lines", () => {
		const { arcLayout } = fitChart(
			{ plugins: { legend: {} } },
			pie(long),
			{ width: 342, height: 192 },
			measure,
		);
		expect(arcLayout.position).toBe("right");
		const textRoom = arcLayout.legendWidth - 16;
		for (const label of long) {
			expect(measure(label)).toBeLessThanOrEqual(textRoom * 1.6 + 2);
		}
		expect(arcLayout.diameter).toBeGreaterThanOrEqual(192 * 0.7);
	});

	it("never drops labels below: they are either shown or listed as more", () => {
		const labels = [...long, "Rocky Linux 9.8 (Blue Onyx)", "Alpine 3.24.3"];
		const { arcLayout } = fitChart(
			{ plugins: { legend: {} } },
			pie(labels),
			{ width: 184, height: 192 },
			measure,
		);
		expect(arcLayout.position).toBe("bottom");
		expect(arcLayout.items.length + arcLayout.more.length).toBe(labels.length);
		expect(arcLayout.more.length).toBeGreaterThan(0);
	});
});

import { act, fireEvent, render, screen } from "@testing-library/react";
import { forwardRef, useImperativeHandle } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const instances = {};
vi.mock("chart.js", () => ({
	Chart: { instances, defaults: { font: { family: "sans-serif" } } },
}));

const { default: FitChart } = await import("../../components/charts/FitChart");

describe("FitChart", () => {
	let observers;
	let width;
	const resize = vi.fn();
	const FakeChart = forwardRef((_props, ref) => {
		useImperativeHandle(ref, () => ({ resize }), []);
		return <canvas />;
	});
	FakeChart.displayName = "FakeChart";

	beforeEach(() => {
		observers = [];
		width = 400;
		resize.mockClear();
		vi.stubGlobal(
			"ResizeObserver",
			class {
				constructor(cb) {
					observers.push(cb);
				}
				observe() {}
				disconnect() {}
			},
		);
		vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockImplementation(
			() => width,
		);
		vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockImplementation(
			() => 200,
		);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
		vi.restoreAllMocks();
	});

	it("resizes the chart when the fitted options change with the container", () => {
		const outer = { current: null };
		render(
			<FitChart
				ref={outer}
				chart={FakeChart}
				data={{ labels: [], datasets: [] }}
				options={{}}
			/>,
		);
		expect(outer.current?.resize).toBe(resize);
		const before = resize.mock.calls.length;

		width = 240;
		act(() => {
			for (const cb of observers) cb([]);
		});

		expect(resize.mock.calls.length).toBeGreaterThan(before);
	});

	it("takes legend state from the chart and clears it when the labels change", () => {
		const hiddenIdx = new Set();
		const VisChart = forwardRef((_props, ref) => {
			useImperativeHandle(
				ref,
				() => ({
					resize,
					update: () => {},
					getDataVisibility: (i) => !hiddenIdx.has(i),
					toggleDataVisibility: (i) => {
						if (hiddenIdx.has(i)) hiddenIdx.delete(i);
						else hiddenIdx.add(i);
					},
				}),
				[],
			);
			return <canvas />;
		});
		VisChart.displayName = "VisChart";
		const pie = (labels) => ({
			labels,
			datasets: [{ data: labels.map(() => 1), backgroundColor: "#3B82F6" }],
		});
		const { rerender } = render(
			<FitChart chart={VisChart} data={pie(["Alpha", "Beta"])} options={{}} />,
		);

		fireEvent.click(screen.getByRole("button", { name: "Hide Beta" }));
		expect(hiddenIdx.has(1)).toBe(true);
		expect(screen.getByRole("button", { name: "Show Beta" })).toBeTruthy();

		rerender(
			<FitChart chart={VisChart} data={pie(["Gamma", "Beta"])} options={{}} />,
		);
		expect(hiddenIdx.size).toBe(0);
		expect(screen.getByRole("button", { name: "Hide Beta" })).toBeTruthy();
	});
});

describe("watchDevicePixelRatio", () => {
	afterEach(() => {
		vi.unstubAllGlobals();
		vi.resetModules();
		for (const k of Object.keys(instances)) delete instances[k];
	});

	it("resizes every chart and re-arms for the new ratio when the ratio changes", async () => {
		const queries = [];
		vi.stubGlobal("matchMedia", (media) => {
			const q = {
				media,
				listeners: [],
				addEventListener: (_t, fn) => q.listeners.push(fn),
				removeEventListener: (_t, fn) => {
					q.listeners = q.listeners.filter((l) => l !== fn);
				},
			};
			queries.push(q);
			return q;
		});
		vi.stubGlobal("devicePixelRatio", 1);
		instances.a = { resize: vi.fn() };
		instances.b = { resize: vi.fn() };

		vi.resetModules();
		await import("../../components/charts/chartDpr");
		expect(queries.at(-1).media).toBe("(resolution: 1dppx)");

		vi.stubGlobal("devicePixelRatio", 2);
		const first = queries.at(-1);
		for (const fn of first.listeners) fn();

		expect(instances.a.resize).toHaveBeenCalledTimes(1);
		expect(instances.b.resize).toHaveBeenCalledTimes(1);
		expect(first.listeners).toHaveLength(0);
		expect(queries.at(-1).media).toBe("(resolution: 2dppx)");
		expect(queries.at(-1).listeners).toHaveLength(1);
	});
});

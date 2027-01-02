import { describe, expect, it } from "vitest";
import {
	computeWindow,
	findScrollParent,
	measureRowPitch,
	spacerHeight,
} from "../../utils/windowing";

describe("computeWindow", () => {
	const base = { rowHeight: 50, count: 1000, overscan: 5 };

	it("starts at the top with overscan below the viewport", () => {
		expect(computeWindow({ ...base, offset: 0, viewportHeight: 500 })).toEqual({
			start: 0,
			end: 15,
		});
	});

	it("moves the window with the scroll offset", () => {
		expect(
			computeWindow({ ...base, offset: 5000, viewportHeight: 500 }),
		).toEqual({ start: 95, end: 115 });
	});

	it("treats a body that starts below the fold as not yet reached", () => {
		expect(
			computeWindow({ ...base, offset: -2000, viewportHeight: 500 }),
		).toEqual({ start: 0, end: 5 });
	});

	it("clamps to the row count at the bottom", () => {
		const result = computeWindow({
			...base,
			offset: 49800,
			viewportHeight: 500,
		});
		expect(result.end).toBe(1000);
		expect(result.start).toBeLessThan(1000);
	});

	it("returns an empty window when scrolled past the end", () => {
		expect(
			computeWindow({ ...base, offset: 900000, viewportHeight: 500 }),
		).toEqual({ start: 1000, end: 1000 });
	});

	it("returns an empty window for no rows or a zero row height", () => {
		expect(
			computeWindow({ ...base, count: 0, offset: 0, viewportHeight: 500 }),
		).toEqual({ start: 0, end: 0 });
		expect(
			computeWindow({ ...base, rowHeight: 0, offset: 0, viewportHeight: 500 }),
		).toEqual({ start: 0, end: 0 });
	});

	it("accounts for the gap between rows", () => {
		const result = computeWindow({
			rowHeight: 88,
			gap: 12,
			count: 100,
			offset: 1000,
			viewportHeight: 1000,
			overscan: 0,
		});
		expect(result).toEqual({ start: 10, end: 20 });
	});

	it("snaps to the step so small scrolls do not change the window", () => {
		const a = computeWindow({
			...base,
			offset: 5000,
			viewportHeight: 500,
			step: 10,
		});
		const b = computeWindow({
			...base,
			offset: 5100,
			viewportHeight: 500,
			step: 10,
		});
		expect(a).toEqual(b);
		expect(a.start % 10).toBe(0);
		expect(a.end % 10 === 0 || a.end === 1000).toBe(true);
	});
});

describe("spacerHeight", () => {
	it("is zero for no rows", () => {
		expect(spacerHeight(0, 50, 12)).toBe(0);
	});

	it("covers n rows without a trailing gap", () => {
		expect(spacerHeight(10, 50)).toBe(500);
		expect(spacerHeight(10, 88, 12)).toBe(988);
	});

	it("keeps total height equal to rows plus gaps", () => {
		const rowHeight = 88;
		const gap = 12;
		const total = 40;
		const start = 10;
		const end = 30;
		const children = [
			spacerHeight(start, rowHeight, gap),
			...new Array(end - start).fill(rowHeight),
			spacerHeight(total - end, rowHeight, gap),
		];
		const rendered =
			children.reduce((a, b) => a + b, 0) + gap * (children.length - 1);
		expect(rendered).toBe(total * rowHeight + (total - 1) * gap);
	});
});

describe("measureRowPitch", () => {
	const rect = (top, bottom) => ({
		getBoundingClientRect: () => ({ top, bottom }),
	});

	it("returns null without rows", () => {
		expect(measureRowPitch([])).toBeNull();
	});

	it("derives the row height from the rendered span", () => {
		expect(measureRowPitch([rect(0, 50), rect(50, 100), rect(100, 150)])).toBe(
			50,
		);
	});

	it("removes the gap from the measured pitch", () => {
		expect(
			measureRowPitch([rect(0, 88), rect(100, 188), rect(200, 288)], 12),
		).toBe(88);
	});

	it("rejects an unlaid-out measurement", () => {
		expect(measureRowPitch([rect(0, 0), rect(0, 0)])).toBeNull();
	});
});

describe("findScrollParent", () => {
	const build = () => {
		const outer = document.createElement("div");
		const inner = document.createElement("div");
		const child = document.createElement("div");
		outer.appendChild(inner);
		inner.appendChild(child);
		document.body.appendChild(outer);
		return { outer, inner, child };
	};

	it("returns the nearest overflowing scroll container", () => {
		const { outer, inner, child } = build();
		outer.style.overflowY = "auto";
		inner.style.overflowY = "auto";
		for (const el of [outer, inner]) {
			Object.defineProperty(el, "scrollHeight", { value: 900 });
			Object.defineProperty(el, "clientHeight", { value: 300 });
		}
		expect(findScrollParent(child)).toBe(inner);
		outer.remove();
	});

	it("skips containers that do not actually scroll", () => {
		const { outer, inner, child } = build();
		outer.style.overflowY = "auto";
		inner.style.overflowY = "auto";
		Object.defineProperty(outer, "scrollHeight", { value: 900 });
		Object.defineProperty(outer, "clientHeight", { value: 300 });
		Object.defineProperty(inner, "scrollHeight", { value: 300 });
		Object.defineProperty(inner, "clientHeight", { value: 300 });
		expect(findScrollParent(child)).toBe(outer);
		outer.remove();
	});

	it("falls back to null so the caller can use the window", () => {
		const { outer, child } = build();
		expect(findScrollParent(child)).toBeNull();
		outer.remove();
	});
});

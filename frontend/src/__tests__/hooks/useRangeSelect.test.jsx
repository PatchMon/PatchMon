import { act, renderHook } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { computeRange, useRangeSelect } from "../../hooks/useRangeSelect";

describe("computeRange", () => {
	const ids = ["a", "b", "c", "d", "e"];

	it("returns the inclusive range forwards", () => {
		expect(computeRange(ids, "b", "d")).toEqual(["b", "c", "d"]);
	});

	it("returns the inclusive range in reverse", () => {
		expect(computeRange(ids, "d", "b")).toEqual(["b", "c", "d"]);
	});

	it("returns the single id when anchor and target match", () => {
		expect(computeRange(ids, "c", "c")).toEqual(["c"]);
	});

	it("returns an empty list when either id is missing", () => {
		expect(computeRange(ids, "x", "c")).toEqual([]);
		expect(computeRange(ids, "c", "x")).toEqual([]);
	});

	it("returns an empty list for an empty or invalid list", () => {
		expect(computeRange([], "a", "b")).toEqual([]);
		expect(computeRange(undefined, "a", "b")).toEqual([]);
	});
});

const setup = (initialIds) => {
	const selected = new Set();
	const toggle = vi.fn((id) => {
		if (selected.has(id)) selected.delete(id);
		else selected.add(id);
	});
	const applyRange = vi.fn((range, select) => {
		for (const id of range) {
			if (select) selected.add(id);
			else selected.delete(id);
		}
	});
	const hook = renderHook(
		({ orderedIds }) =>
			useRangeSelect({
				orderedIds,
				isSelected: (id) => selected.has(id),
				toggle,
				applyRange,
			}),
		{ initialProps: { orderedIds: initialIds } },
	);
	return { selected, toggle, applyRange, ...hook };
};

describe("useRangeSelect", () => {
	const ids = ["a", "b", "c", "d"];

	it("treats shift-click without an anchor as a normal toggle", () => {
		const { result, toggle, applyRange } = setup(ids);
		act(() => result.current.handleToggle("c", { shiftKey: true }));
		expect(toggle).toHaveBeenCalledWith("c");
		expect(applyRange).not.toHaveBeenCalled();
	});

	it("selects the range following the anchor action", () => {
		const { result, applyRange } = setup(ids);
		act(() => result.current.handleToggle("a", {}));
		act(() => result.current.handleToggle("c", { shiftKey: true }));
		expect(applyRange).toHaveBeenCalledWith(["a", "b", "c"], true);
	});

	it("deselects the range when the anchor action was a deselect", () => {
		const { result, applyRange } = setup(ids);
		act(() => result.current.handleToggle("a", {}));
		act(() => result.current.handleToggle("a", {}));
		act(() => result.current.handleToggle("d", { shiftKey: true }));
		expect(applyRange).toHaveBeenCalledWith(["a", "b", "c", "d"], false);
	});

	it("resets the anchor when the ordered ids change", () => {
		const { result, rerender, toggle, applyRange } = setup(ids);
		act(() => result.current.handleToggle("a", {}));
		rerender({ orderedIds: ["d", "c", "b", "a"] });
		act(() => result.current.handleToggle("c", { shiftKey: true }));
		expect(applyRange).not.toHaveBeenCalled();
		expect(toggle).toHaveBeenLastCalledWith("c");
	});

	it("prevents default on shift mousedown only", () => {
		const { result } = setup(ids);
		const shifted = { shiftKey: true, preventDefault: vi.fn() };
		const plain = { shiftKey: false, preventDefault: vi.fn() };
		result.current.handleMouseDown(shifted);
		result.current.handleMouseDown(plain);
		expect(shifted.preventDefault).toHaveBeenCalled();
		expect(plain.preventDefault).not.toHaveBeenCalled();
	});
});

import { act, render, screen, waitFor } from "@testing-library/react";
import { useRef } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useWindowedRows } from "../../hooks/useWindowedRows";

const state = { bodyTop: 0, rowHeight: 50 };

const makeScroller = () => {
	const listeners = new Set();
	return {
		scrollTop: 0,
		clientHeight: 500,
		getBoundingClientRect: () => ({ top: 0, bottom: 500 }),
		addEventListener: (_t, cb) => listeners.add(cb),
		removeEventListener: (_t, cb) => listeners.delete(cb),
		fire: () => {
			for (const cb of listeners) cb();
		},
	};
};

const Harness = ({ count, resetKey, scroller }) => {
	const bodyRef = useRef(null);
	const scrollerRef = useRef(scroller);
	const { start, end } = useWindowedRows({
		enabled: true,
		count,
		bodyRef,
		scrollerRef,
		estimatedRowHeight: 53,
		resetKey,
	});
	return (
		<div>
			<div ref={bodyRef} data-body>
				{Array.from({ length: end - start }, (_, i) => i + start).map((row) => (
					<div key={row} data-i={row - start} />
				))}
			</div>
			<span data-testid="range">
				{start}-{end}
			</span>
		</div>
	);
};

const range = () =>
	screen
		.getByTestId("range")
		.textContent.split("-")
		.map((n) => Number(n));

beforeEach(() => {
	state.bodyTop = 0;
	state.rowHeight = 50;
	vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(
		function rect() {
			if (this.hasAttribute("data-body")) {
				return { top: state.bodyTop, bottom: state.bodyTop + 1 };
			}
			const index = Number(this.getAttribute("data-i"));
			return {
				top: state.bodyTop + index * state.rowHeight,
				bottom: state.bodyTop + (index + 1) * state.rowHeight,
			};
		},
	);
});

afterEach(() => {
	vi.restoreAllMocks();
});

describe("useWindowedRows", () => {
	it("follows a scrolled-deep body", () => {
		state.bodyTop = -200000;
		render(<Harness count={5000} scroller={makeScroller()} />);
		const [start, end] = range();
		expect(start).toBeGreaterThan(3900);
		expect(end).toBeLessThan(4100);
	});

	it("never leaves the window empty when the count shrinks while scrolled deep", () => {
		const scroller = makeScroller();
		state.bodyTop = -200000;
		const { rerender } = render(<Harness count={5000} scroller={scroller} />);
		expect(range()[0]).toBeGreaterThan(3900);
		state.bodyTop = 0;
		rerender(<Harness count={30} scroller={scroller} />);
		const [start, end] = range();
		expect(start).toBe(0);
		expect(end).toBe(30);
		expect(document.querySelectorAll("[data-i]")).toHaveLength(30);
	});

	it("returns to the top when the reset key changes, and only then", () => {
		const scroller = makeScroller();
		const { rerender } = render(
			<Harness count={500} scroller={scroller} resetKey="a" />,
		);
		scroller.scrollTop = 700;
		rerender(<Harness count={500} scroller={scroller} resetKey="a" />);
		expect(scroller.scrollTop).toBe(700);
		rerender(<Harness count={500} scroller={scroller} resetKey="b" />);
		expect(scroller.scrollTop).toBe(0);
	});

	it("compensates the scroll offset when the row height shifts by more than 8%", async () => {
		const scroller = makeScroller();
		state.bodyTop = -100000;
		render(<Harness count={5000} scroller={scroller} />);
		const [startBefore] = range();
		expect(startBefore).toBeGreaterThan(0);

		state.rowHeight = 82;
		act(() => scroller.fire());
		await waitFor(() => expect(scroller.scrollTop).not.toBe(0));
		expect(scroller.scrollTop).toBe(startBefore * (82 - 50));
	});

	it("ignores row height changes under 8%", async () => {
		const scroller = makeScroller();
		state.bodyTop = -100000;
		render(<Harness count={5000} scroller={scroller} />);
		state.rowHeight = 52;
		act(() => scroller.fire());
		await new Promise((r) => setTimeout(r, 50));
		expect(scroller.scrollTop).toBe(0);
	});
});

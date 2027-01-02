import { act, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const theme = { isGlass: true, reduceMotion: false };
vi.mock("../../contexts/ThemeContext", () => ({
	useThemeOptional: () => theme,
}));

const { default: CountUp } = await import("../../components/glass/CountUp");
const { resetCountUpHistory } = await import(
	"../../components/glass/useCountUp"
);

describe("CountUp in glass", () => {
	let frames;
	let now;

	beforeEach(() => {
		resetCountUpHistory();
		frames = [];
		now = 0;
		vi.stubGlobal("requestAnimationFrame", (cb) => frames.push(cb));
		vi.stubGlobal("cancelAnimationFrame", () => {});
		vi.spyOn(performance, "now").mockImplementation(() => now);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
		vi.restoreAllMocks();
		theme.reduceMotion = false;
	});

	const step = (ms) =>
		act(() => {
			now += ms;
			const pending = frames;
			frames = [];
			for (const cb of pending) cb(now);
		});

	it("counts up to the exact value", () => {
		render(
			<span data-testid="n">
				<CountUp value="80.0%" duration={100} />
			</span>,
		);
		expect(screen.getByTestId("n").textContent).toBe("0.0%");
		step(50);
		const mid = Number.parseFloat(screen.getByTestId("n").textContent);
		expect(mid).toBeGreaterThan(0);
		expect(mid).toBeLessThan(80);
		step(60);
		expect(screen.getByTestId("n").textContent).toBe("80.0%");
	});

	it("does not crash when the value turns numeric after an unparseable one", () => {
		const { rerender } = render(
			<span data-testid="n">
				<CountUp value={undefined} duration={100} />
			</span>,
		);
		rerender(
			<span data-testid="n">
				<CountUp value={42} duration={100} />
			</span>,
		);
		expect(screen.getByTestId("n").textContent).toBe("0");
		step(120);
		expect(screen.getByTestId("n").textContent).toBe("42");
	});

	it("does not animate under reduce motion", () => {
		theme.reduceMotion = true;
		render(
			<span data-testid="n">
				<CountUp value={141} />
			</span>,
		);
		expect(screen.getByTestId("n").textContent).toBe("141");
		expect(frames).toHaveLength(0);
	});

	it("shows the value immediately when the page has already played its entrance", () => {
		const first = render(
			<span data-testid="n">
				<CountUp value={42} duration={100} />
			</span>,
		);
		step(120);
		first.unmount();
		frames = [];
		render(
			<span data-testid="n">
				<CountUp value={42} duration={100} />
			</span>,
		);
		expect(screen.getByTestId("n").textContent).toBe("42");
		expect(frames).toHaveLength(0);
	});

	it("still animates a changed value after the entrance has played", () => {
		const first = render(
			<span data-testid="n">
				<CountUp value={10} duration={100} />
			</span>,
		);
		step(120);
		first.unmount();
		frames = [];
		const { rerender } = render(
			<span data-testid="n">
				<CountUp value={10} duration={100} />
			</span>,
		);
		rerender(
			<span data-testid="n">
				<CountUp value={20} duration={100} />
			</span>,
		);
		expect(screen.getByTestId("n").textContent).toBe("10");
		step(120);
		expect(screen.getByTestId("n").textContent).toBe("20");
	});
});

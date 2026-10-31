import { act, fireEvent, render } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import MenuSwap, { MENU_SWAP_MS } from "../../components/layout/MenuSwap";

const depth = (mode) => (mode === "settings" ? 1 : 0);
const renderPanel = (mode) => <span>{mode} menu</span>;

const setup = () => {
	const view = render(
		<MenuSwap mode="main" depth={depth} renderPanel={renderPanel} />,
	);
	const swap = (mode) =>
		view.rerender(
			<MenuSwap mode={mode} depth={depth} renderPanel={renderPanel} />,
		);
	const panels = () => view.container.firstChild.children;
	return { swap, panels };
};

afterEach(() => {
	delete document.documentElement.dataset.reduceMotion;
	vi.useRealTimers();
});

describe("MenuSwap", () => {
	it("slides forward into settings with the old panel inert", () => {
		const { swap, panels } = setup();
		swap("settings");
		expect(panels()).toHaveLength(2);
		expect(panels()[0]).toHaveTextContent("settings menu");
		expect(panels()[0].className).toContain("menu-swap-in-forward");
		expect(panels()[1]).toHaveTextContent("main menu");
		expect(panels()[1].className).toContain("menu-swap-out-forward");
		expect(panels()[1]).toHaveAttribute("inert");
		expect(panels()[1]).toHaveAttribute("aria-hidden", "true");
	});

	it("goes back with the reverse direction", () => {
		const { swap, panels } = setup();
		swap("settings");
		fireEvent.animationEnd(panels()[0]);
		swap("main");
		expect(panels()[0].className).toContain("menu-swap-in-back");
		expect(panels()[1].className).toContain("menu-swap-out-back");
	});

	it("removes the old panel when the incoming animation ends", () => {
		const { swap, panels } = setup();
		swap("settings");
		fireEvent.animationEnd(panels()[0]);
		expect(panels()).toHaveLength(1);
		expect(panels()[0].className).not.toContain("menu-swap-in");
	});

	it("ignores animationend bubbling from a child", () => {
		const { swap, panels } = setup();
		swap("settings");
		fireEvent.animationEnd(panels()[0].firstChild);
		expect(panels()).toHaveLength(2);
	});

	it("falls back to a timer when animationend never fires", () => {
		vi.useFakeTimers();
		const { swap, panels } = setup();
		swap("settings");
		expect(panels()).toHaveLength(2);
		act(() => {
			vi.advanceTimersByTime(MENU_SWAP_MS * 4);
		});
		expect(panels()).toHaveLength(1);
	});

	it("switches instantly under reduce motion", () => {
		document.documentElement.dataset.reduceMotion = "true";
		const { swap, panels } = setup();
		swap("settings");
		expect(panels()).toHaveLength(1);
		expect(panels()[0]).toHaveTextContent("settings menu");
		expect(panels()[0].className).not.toContain("menu-swap");
	});
});

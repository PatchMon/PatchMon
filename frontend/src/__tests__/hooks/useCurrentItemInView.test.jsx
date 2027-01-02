import { render } from "@testing-library/react";
import { useRef } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
	FADE_PX,
	SETTLE_MS,
	useCurrentItemInView,
} from "../../hooks/useCurrentItemInView";

const PANE = { top: 100, bottom: 600 };
let itemTop;

const Menu = ({ path, closed, enabled = true }) => {
	const ref = useRef(null);
	useCurrentItemInView(ref, enabled, path);
	return (
		<nav ref={ref}>
			<div inert={closed ? "" : undefined}>
				<a href={path} aria-current="page">
					Current
				</a>
			</div>
		</nav>
	);
};

const pane = () => document.querySelector("nav");

beforeEach(() => {
	vi.useFakeTimers();
	vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(
		function () {
			if (this.tagName === "NAV") return { ...PANE, height: 500 };
			const top = itemTop - pane().scrollTop;
			return { top, bottom: top + 30, height: 30 };
		},
	);
});
afterEach(() => {
	vi.restoreAllMocks();
	vi.useRealTimers();
});

it("scrolls only its own pane, clear of the fade, and leaves focus alone", () => {
	itemTop = 680;
	const pageScroll = vi.spyOn(window, "scrollTo").mockImplementation(() => {});
	render(<Menu path="/settings/support" />);
	expect(pane().scrollTop).toBe(710 - (PANE.bottom - FADE_PX));
	expect(document.documentElement.scrollTop).toBe(0);
	expect(pageScroll).not.toHaveBeenCalled();
	expect(document.activeElement).toBe(document.body);
});

it("does not move when the item is already visible", () => {
	itemTop = 300;
	const { rerender } = render(<Menu path="/a" />);
	vi.advanceTimersByTime(SETTLE_MS);
	rerender(<Menu path="/b" />);
	vi.advanceTimersByTime(SETTLE_MS);
	expect(pane().scrollTop).toBe(0);
});

it("follows a route change in both directions", () => {
	itemTop = 680;
	const { rerender } = render(<Menu path="/a" />);
	expect(pane().scrollTop).toBeGreaterThan(0);
	itemTop = 110;
	rerender(<Menu path="/b" />);
	expect(pane().scrollTop).toBe(10);
});

it("checks again once an opening group has settled, then leaves scrolling to the user", () => {
	itemTop = 300;
	render(<Menu path="/a" />);
	itemTop = 680;
	vi.advanceTimersByTime(SETTLE_MS);
	expect(pane().scrollTop).toBeGreaterThan(0);
	pane().scrollTop = 0;
	vi.advanceTimersByTime(SETTLE_MS * 10);
	expect(pane().scrollTop).toBe(0);
});

it.each([{ closed: true }, { enabled: false }])(
	"stays put with %o",
	(props) => {
		itemTop = 680;
		render(<Menu path="/a" {...props} />);
		vi.advanceTimersByTime(SETTLE_MS);
		expect(pane().scrollTop).toBe(0);
	},
);

import { act, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { useIsDesktop, useMediaQuery } from "../../hooks/useMediaQuery";
import { DESKTOP_WIDTH, MOBILE_WIDTH, setViewport } from "../viewport";

const originalMatchMedia = window.matchMedia;

afterEach(() => {
	window.matchMedia = originalMatchMedia;
});

describe("useIsDesktop", () => {
	it("is true at desktop width", () => {
		setViewport(DESKTOP_WIDTH);
		const { result } = renderHook(() => useIsDesktop());
		expect(result.current).toBe(true);
	});

	it("is false at mobile width", () => {
		setViewport(MOBILE_WIDTH);
		const { result } = renderHook(() => useIsDesktop());
		expect(result.current).toBe(false);
	});

	it("follows the viewport when it crosses the breakpoint", () => {
		const viewport = setViewport(MOBILE_WIDTH);
		const { result } = renderHook(() => useIsDesktop());
		expect(result.current).toBe(false);
		act(() => viewport.resize(DESKTOP_WIDTH));
		expect(result.current).toBe(true);
		act(() => viewport.resize(MOBILE_WIDTH));
		expect(result.current).toBe(false);
	});

	it("falls back to desktop when matchMedia is unavailable", () => {
		window.matchMedia = undefined;
		const { result } = renderHook(() => useIsDesktop());
		expect(result.current).toBe(true);
	});
});

describe("useMediaQuery", () => {
	it("uses the supplied default when matchMedia is unavailable", () => {
		window.matchMedia = undefined;
		expect(
			renderHook(() => useMediaQuery("(min-width: 1px)", false)).result.current,
		).toBe(false);
		expect(
			renderHook(() => useMediaQuery("(min-width: 1px)", true)).result.current,
		).toBe(true);
	});

	it("unsubscribes on unmount", () => {
		let removed = 0;
		window.matchMedia = (query) => ({
			matches: false,
			media: query,
			addEventListener: () => {},
			removeEventListener: () => {
				removed += 1;
			},
		});
		const { unmount } = renderHook(() => useMediaQuery("(min-width: 768px)"));
		unmount();
		expect(removed).toBe(1);
	});
});

import { useCallback, useLayoutEffect, useState } from "react";

const ACTIVE_SELECTOR = '[data-nav-active="true"]';

export const measureIndicator = (container, selector = ACTIVE_SELECTOR) => {
	const active = container?.querySelector(selector);
	if (!active) return null;
	const c = container.getBoundingClientRect();
	const a = active.getBoundingClientRect();
	if (a.width === 0 && a.height === 0) return null;
	const sx = container.offsetWidth ? c.width / container.offsetWidth : 1;
	const sy = container.offsetHeight ? c.height / container.offsetHeight : 1;
	return {
		top: (a.top - c.top) / sy - container.clientTop + container.scrollTop,
		left: (a.left - c.left) / sx - container.clientLeft + container.scrollLeft,
		width: a.width / sx,
		height: a.height / sy,
	};
};

export const useSlidingIndicator = (
	containerRef,
	enabled,
	deps = [],
	{ selector = ACTIVE_SELECTOR } = {},
) => {
	const [rect, setRect] = useState(null);

	const measure = useCallback(() => {
		const next = measureIndicator(containerRef.current, selector);
		setRect((prev) =>
			prev &&
			next &&
			prev.left === next.left &&
			prev.top === next.top &&
			prev.width === next.width &&
			prev.height === next.height
				? prev
				: next,
		);
	}, [containerRef, selector]);

	useLayoutEffect(() => {
		const container = containerRef.current;
		if (!enabled || !container) {
			setRect(null);
			return undefined;
		}
		measure();
		if (typeof ResizeObserver === "undefined") return undefined;
		const observer = new ResizeObserver(measure);
		observer.observe(container);
		for (const child of container.children) observer.observe(child);
		document.addEventListener("animationend", measure);
		return () => {
			observer.disconnect();
			document.removeEventListener("animationend", measure);
		};
	}, [enabled, measure, containerRef, ...deps]);

	return rect;
};

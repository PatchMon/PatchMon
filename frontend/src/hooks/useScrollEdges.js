import { useEffect, useState } from "react";

const EDGE_TOLERANCE = 2;

const NONE = { start: false, end: false, right: 0, bottom: 0 };

const measure = (el) => {
	const max = el.scrollWidth - el.clientWidth;
	const left = Math.abs(el.scrollLeft);
	return {
		start: max > EDGE_TOLERANCE && left > EDGE_TOLERANCE,
		end: max > EDGE_TOLERANCE && left < max - EDGE_TOLERANCE,
		right: Math.max(0, el.offsetWidth - el.clientWidth - el.clientLeft * 2),
		bottom: Math.max(0, el.offsetHeight - el.clientHeight - el.clientTop * 2),
	};
};

const same = (a, b) =>
	a.start === b.start &&
	a.end === b.end &&
	a.right === b.right &&
	a.bottom === b.bottom;

export const useScrollEdges = (ref) => {
	const [edges, setEdges] = useState(NONE);

	useEffect(() => {
		const el = ref.current;
		if (!el) return undefined;
		let frame = 0;
		const update = () => {
			frame = 0;
			const next = measure(el);
			setEdges((prev) => (same(prev, next) ? prev : next));
		};
		const schedule = () => {
			if (!frame) frame = requestAnimationFrame(update);
		};
		update();
		el.addEventListener("scroll", schedule, { passive: true });
		window.addEventListener("resize", schedule);
		const resize =
			typeof ResizeObserver === "undefined"
				? null
				: new ResizeObserver(schedule);
		resize?.observe(el);
		for (const child of el.children) resize?.observe(child);
		const mutations =
			typeof MutationObserver === "undefined"
				? null
				: new MutationObserver(() => {
						for (const child of el.children) resize?.observe(child);
						schedule();
					});
		mutations?.observe(el, { childList: true });
		return () => {
			if (frame) cancelAnimationFrame(frame);
			el.removeEventListener("scroll", schedule);
			window.removeEventListener("resize", schedule);
			resize?.disconnect();
			mutations?.disconnect();
		};
	}, [ref]);

	return edges;
};

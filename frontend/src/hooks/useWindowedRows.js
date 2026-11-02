import { useCallback, useLayoutEffect, useRef, useState } from "react";
import {
	computeWindow,
	findScrollParent,
	measureRowPitch,
	WINDOW_STEP,
} from "../utils/windowing";

export const INITIAL_WINDOW_ROWS = 60;
export const WINDOW_OVERSCAN = 12;
export const SPACER_ATTR = "data-window-spacer";
export const ROW_HEIGHT_TOLERANCE = 0.08;

export const useWindowedRows = ({
	enabled,
	count,
	bodyRef,
	scrollerRef,
	gap = 0,
	estimatedRowHeight,
	resetKey,
}) => {
	const [state, setState] = useState(() => ({
		start: 0,
		end: Math.min(count, INITIAL_WINDOW_ROWS),
		rowHeight: estimatedRowHeight,
	}));
	const stateRef = useRef(state);
	stateRef.current = state;
	const measuredRef = useRef(false);
	const pendingScrollRef = useRef(0);
	const previousResetKey = useRef(resetKey);

	const resolveScroller = useCallback(
		() => scrollerRef?.current || findScrollParent(bodyRef.current),
		[scrollerRef, bodyRef],
	);

	const recompute = useCallback(() => {
		const body = bodyRef.current;
		if (!body) return;
		const scroller = resolveScroller();
		const bodyRect = body.getBoundingClientRect();
		const viewTop = scroller ? scroller.getBoundingClientRect().top : 0;
		const viewportHeight = scroller
			? scroller.clientHeight
			: window.innerHeight;
		const prev = stateRef.current;
		const rendered = Array.from(body.children).filter(
			(child) => !child.hasAttribute(SPACER_ATTR),
		);
		const measured = measureRowPitch(rendered, gap);
		let rowHeight = prev.rowHeight;
		if (measured) {
			const rounded = Math.round(measured);
			const drift = Math.abs(rounded - prev.rowHeight) / prev.rowHeight;
			if (!measuredRef.current || drift > ROW_HEIGHT_TOLERANCE) {
				measuredRef.current = true;
				rowHeight = rounded;
			}
		}
		const { start, end } = computeWindow({
			offset: viewTop - bodyRect.top,
			viewportHeight,
			rowHeight,
			gap,
			count,
			overscan: WINDOW_OVERSCAN,
			step: WINDOW_STEP,
		});
		if (rowHeight !== prev.rowHeight && prev.start > 0) {
			pendingScrollRef.current = prev.start * (rowHeight - prev.rowHeight);
		}
		if (
			prev.start !== start ||
			prev.end !== end ||
			prev.rowHeight !== rowHeight
		) {
			setState({ start, end, rowHeight });
		}
	}, [bodyRef, resolveScroller, gap, count]);

	useLayoutEffect(() => {
		if (!enabled) return undefined;
		if (!bodyRef.current) return undefined;
		const scroller = resolveScroller();
		const target = scroller || window;
		let frame = 0;
		const schedule = () => {
			if (frame) return;
			frame = window.requestAnimationFrame(() => {
				frame = 0;
				recompute();
			});
		};
		target.addEventListener("scroll", schedule, { passive: true });
		window.addEventListener("resize", schedule);
		return () => {
			target.removeEventListener("scroll", schedule);
			window.removeEventListener("resize", schedule);
			if (frame) window.cancelAnimationFrame(frame);
		};
	}, [enabled, bodyRef, resolveScroller, recompute]);

	useLayoutEffect(() => {
		if (!enabled || previousResetKey.current === resetKey) return;
		previousResetKey.current = resetKey;
		const scroller = resolveScroller();
		if (scroller) scroller.scrollTop = 0;
		else window.scrollTo?.(0, 0);
	}, [enabled, resetKey, resolveScroller]);

	useLayoutEffect(() => {
		if (enabled) recompute();
	});

	useLayoutEffect(() => {
		const delta = pendingScrollRef.current;
		if (!delta || !state.rowHeight) return;
		pendingScrollRef.current = 0;
		const scroller = resolveScroller();
		if (scroller) scroller.scrollTop += delta;
		else window.scrollBy?.(0, delta);
	}, [state.rowHeight, resolveScroller]);

	if (!enabled) return { start: 0, end: count, rowHeight: state.rowHeight };
	return {
		start: Math.min(state.start, count),
		end: Math.min(Math.max(state.end, 0), count),
		rowHeight: state.rowHeight,
	};
};

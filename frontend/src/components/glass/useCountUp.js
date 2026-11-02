import { useEffect, useRef, useState } from "react";
import { useMotionAllowed } from "./useMotionAllowed";

export const easeOutCubic = (t) => 1 - (1 - t) ** 3;

const played = new Set();

export const resetCountUpHistory = () => played.clear();

const pageKey = () =>
	typeof window === "undefined" ? "" : window.location.pathname;

export const parseCountTarget = (value) => {
	if (typeof value === "number") {
		if (!Number.isFinite(value)) return null;
		const [, frac = ""] = String(value).split(".");
		return { number: value, prefix: "", suffix: "", decimals: frac.length };
	}
	if (typeof value !== "string") return null;
	const m = value.match(/^(\D*?)(-?\d+(?:\.(\d+))?)(.*)$/);
	if (!m || /^[\d,.]/.test(m[4])) return null;
	return {
		number: Number(m[2]),
		prefix: m[1],
		suffix: m[4],
		decimals: m[3]?.length ?? 0,
	};
};

export const useCountUp = (value, { duration = 900 } = {}) => {
	const allowed = useMotionAllowed();
	const target = parseCountTarget(value);
	const targetNumber = target?.number;
	const animate = allowed && target !== null;
	const [entrance] = useState(() => !played.has(pageKey()));
	const startFromZero = animate && entrance;
	const [current, setCurrent] = useState(() =>
		startFromZero ? 0 : targetNumber,
	);
	const currentRef = useRef(startFromZero ? 0 : targetNumber);

	useEffect(() => {
		played.add(pageKey());
	}, []);

	useEffect(() => {
		if (!animate) {
			currentRef.current = targetNumber;
			setCurrent(targetNumber);
			return undefined;
		}
		const from =
			typeof currentRef.current === "number" ? currentRef.current : 0;
		if (from === targetNumber) return undefined;
		let frame;
		const start = performance.now();
		const tick = (now) => {
			const t = Math.min(1, (now - start) / duration);
			const next =
				t === 1 ? targetNumber : from + (targetNumber - from) * easeOutCubic(t);
			currentRef.current = next;
			setCurrent(next);
			if (t < 1) frame = requestAnimationFrame(tick);
		};
		frame = requestAnimationFrame(tick);
		return () => cancelAnimationFrame(frame);
	}, [animate, targetNumber, duration]);

	if (!animate || current === targetNumber) return value;
	const shown = typeof current === "number" ? current : 0;
	return `${target.prefix}${shown.toFixed(target.decimals)}${target.suffix}`;
};

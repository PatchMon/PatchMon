import { useLayoutEffect, useRef, useState } from "react";
import { DESKTOP_QUERY, useMediaQuery } from "../../hooks/useMediaQuery";

const paddingBelow = (el) => {
	let space = 0;
	for (let node = el.parentElement; node; node = node.parentElement) {
		space += Number.parseFloat(getComputedStyle(node).paddingBottom) || 0;
		if (node.tagName === "MAIN") return space;
	}
	return 0;
};

export const fillHeight = ({ viewport, top, bottom = 0, min }) =>
	Math.max(min, Math.floor(viewport - top - bottom));

const FillView = ({
	query = DESKTOP_QUERY,
	min = 360,
	className = "",
	children,
}) => {
	const ref = useRef(null);
	const fills = useMediaQuery(query, true);
	const [height, setHeight] = useState(null);

	useLayoutEffect(() => {
		const el = ref.current;
		if (!fills || !el) return undefined;
		const measure = () => {
			setHeight(
				fillHeight({
					viewport: window.innerHeight,
					top: el.getBoundingClientRect().top + window.scrollY,
					bottom: paddingBelow(el),
					min,
				}),
			);
		};
		measure();
		window.addEventListener("resize", measure);
		if (typeof ResizeObserver === "undefined") {
			return () => window.removeEventListener("resize", measure);
		}
		const observer = new ResizeObserver(measure);
		const root = el.closest("main") ?? document.body;
		for (let node = el; node && node !== root; node = node.parentElement) {
			for (const sibling of node.parentElement?.children ?? []) {
				if (sibling !== node) observer.observe(sibling);
			}
			observer.observe(node.parentElement);
		}
		return () => {
			window.removeEventListener("resize", measure);
			observer.disconnect();
		};
	}, [fills, min]);

	return (
		<div
			ref={ref}
			className={className}
			style={fills && height ? { height } : undefined}
		>
			{children}
		</div>
	);
};

export default FillView;

import { useLayoutEffect, useRef, useState } from "react";
import { measureText } from "../charts/chartFit";

export const pickFittingText = (candidates, width, measure) =>
	candidates.find((text) => measure(text) <= width) ?? null;

const FitText = ({ text, className = "", children, as: Tag = "div" }) => {
	const candidates = Array.isArray(text) ? text : [text];
	const full = candidates[0];
	const key = candidates.join("\u0000");
	const ref = useRef(null);
	const [shown, setShown] = useState(full);

	useLayoutEffect(() => {
		const el = ref.current;
		if (!el) return undefined;
		const list = key.split("\u0000");
		const measure = () => {
			const cs = getComputedStyle(el);
			const font = `${cs.fontStyle} ${cs.fontWeight} ${cs.fontSize} ${cs.fontFamily}`;
			const width = el.clientWidth;
			setShown(
				width > 0
					? pickFittingText(list, width + 0.5, (t) => measureText(t, font))
					: list[0],
			);
		};
		measure();
		if (typeof ResizeObserver === "undefined") return undefined;
		const observer = new ResizeObserver(measure);
		observer.observe(el);
		return () => observer.disconnect();
	}, [key]);

	return (
		<Tag
			ref={ref}
			className={`${className} overflow-hidden whitespace-nowrap`}
			title={full}
		>
			{shown === full ? (
				(children ?? full)
			) : (
				<>
					<span aria-hidden="true">{shown ?? " "}</span>
					<span className="sr-only">{full}</span>
				</>
			)}
		</Tag>
	);
};

export default FitText;

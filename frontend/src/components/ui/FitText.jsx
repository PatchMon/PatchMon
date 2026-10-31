import { useLayoutEffect, useRef, useState } from "react";
import { measureInElement } from "./measureDom";

export const pickFittingText = (candidates, width, measure) =>
	candidates.find((text) => measure(text) <= width) ?? null;

const FitText = ({
	text,
	title,
	className = "",
	children,
	as: Tag = "div",
}) => {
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
			const width = el.clientWidth;
			setShown(
				width > 0
					? pickFittingText(list, width, (t) => measureInElement(el, t))
					: list[0],
			);
		};
		measure();
		document.fonts?.ready?.then(measure);
		if (typeof ResizeObserver === "undefined") return undefined;
		const observer = new ResizeObserver(measure);
		observer.observe(el);
		return () => observer.disconnect();
	}, [key]);

	return (
		<Tag
			ref={ref}
			className={`${className} overflow-hidden whitespace-nowrap`}
			title={title ?? full}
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

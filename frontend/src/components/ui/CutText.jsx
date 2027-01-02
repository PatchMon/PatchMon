import { useLayoutEffect, useRef, useState } from "react";
import Tooltip from "./Tooltip";

// className cuts the text. A cut text becomes a button, so that focus or a tap shows all of it.
export const ONE_LINE = "[overflow-wrap:anywhere] lg:block lg:truncate";

const LONG_TEXT = 200;

const CutText = ({ text, className = "" }) => {
	const ref = useRef(null);
	const [cut, setCut] = useState(false);

	// biome-ignore lint/correctness/useExhaustiveDependencies: another text or wrapper is another element to measure
	useLayoutEffect(() => {
		const el = ref.current;
		if (!el) return undefined;
		const measure = () =>
			setCut(
				el.scrollHeight > el.clientHeight + 1 ||
					el.scrollWidth > el.clientWidth + 1,
			);
		measure();
		document.fonts?.ready?.then(measure);
		if (typeof ResizeObserver === "undefined") return undefined;
		const observer = new ResizeObserver(measure);
		observer.observe(el);
		return () => observer.disconnect();
	}, [text, cut]);

	const shown = (
		<span ref={ref} className={className}>
			{text}
		</span>
	);
	return cut ? (
		<Tooltip
			content={
				text.length > LONG_TEXT ? (
					<span className="block max-w-[40rem]">{text}</span>
				) : (
					text
				)
			}
			variant={text.length > LONG_TEXT ? "large" : "explainer"}
			className="[overflow-wrap:anywhere]"
		>
			<button
				type="button"
				className="min-w-0 max-w-full cursor-default rounded text-left focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-500"
			>
				{shown}
			</button>
		</Tooltip>
	) : (
		shown
	);
};

export default CutText;

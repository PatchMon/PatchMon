import { useLayoutEffect, useRef, useState } from "react";
import { measureInElement } from "./measureDom";

const ICON_SPACE = 28;

const longestWord = (el, text) =>
	Math.max(
		0,
		...text
			.split(/\s+/)
			.map((w) =>
				measureInElement(el, w, { fontSize: "14px", fontWeight: "400" }),
			),
	);

export const pickStatLayout = ({ width, labels, measure }) => {
	const [full] = labels;
	if (measure(full) <= width - ICON_SPACE)
		return { stacked: false, label: full };
	const label = labels.find((l) => measure(l) <= width) ?? null;
	return { stacked: true, label };
};

const StatCardBody = ({ icon: Icon, iconClass, label, short, value }) => {
	const ref = useRef(null);
	const labels = short ? [label, short] : [label];
	const key = labels.join("|");
	const [layout, setLayout] = useState({ stacked: false, label });

	useLayoutEffect(() => {
		const el = ref.current;
		if (!el) return undefined;
		const list = key.split("|");
		const measure = () => {
			const width = el.clientWidth;
			if (width === 0) return;
			const next = pickStatLayout({
				width: width - 2,
				labels: list,
				measure: (t) => longestWord(el, t),
			});
			setLayout((prev) =>
				prev.stacked === next.stacked && prev.label === next.label
					? prev
					: next,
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
		<div
			ref={ref}
			className={
				layout.stacked ? "flex flex-col items-start gap-1" : "flex items-center"
			}
		>
			<div className="flex-shrink-0">
				<Icon
					className={`h-5 w-5 ${iconClass} ${layout.stacked ? "" : "mr-2"}`}
				/>
			</div>
			<div className={layout.stacked ? "w-full min-w-0" : "w-0 flex-1"}>
				<p className="text-sm text-secondary-500 dark:text-white">
					{layout.label === label ? (
						label
					) : (
						<>
							<span aria-hidden="true">{layout.label ?? " "}</span>
							<span className="sr-only">{label}</span>
						</>
					)}
				</p>
				<p className="text-xl font-semibold text-secondary-900 dark:text-white">
					{value}
				</p>
			</div>
		</div>
	);
};

export default StatCardBody;

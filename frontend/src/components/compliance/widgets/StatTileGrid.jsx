import { useLayoutEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";
import CountUp from "../../glass/CountUp";
import FitText from "../../ui/FitText";
import { measureInElement } from "../../ui/measureDom";

const ICON_SPACE = 28;
const ROW_PADDING = 24;
const VALUE_GAP = 8;

export const pickTileMode = ({ width, valueWidths, shortLabelWidths }) => {
	const labelSpace =
		width - ROW_PADDING - Math.max(0, ...valueWidths) - VALUE_GAP;
	return Math.max(0, ...shortLabelWidths) <= labelSpace - ICON_SPACE
		? "inline"
		: "stacked";
};

const StatTileGrid = ({ boxes, tileClassName = "" }) => {
	const gridRef = useRef(null);
	const [mode, setMode] = useState("inline");
	const key = boxes
		.map((b) => `${b.short ?? b.label}\u0001${b.value}`)
		.join("\u0002");

	useLayoutEffect(() => {
		const grid = gridRef.current;
		if (!grid) return undefined;
		const entries = key.split("\u0002").map((e) => e.split("\u0001"));
		const measure = () => {
			const width = grid.clientWidth;
			if (width === 0) return;
			setMode(
				pickTileMode({
					width,
					valueWidths: entries.map(([, v]) =>
						measureInElement(grid, v, { fontSize: "18px", fontWeight: "600" }),
					),
					shortLabelWidths: entries.map(([short]) =>
						measureInElement(grid, short, {
							fontSize: "14px",
							fontWeight: "400",
						}),
					),
				}),
			);
		};
		measure();
		document.fonts?.ready?.then(measure);
		if (typeof ResizeObserver === "undefined") return undefined;
		const observer = new ResizeObserver(measure);
		observer.observe(grid);
		return () => observer.disconnect();
	}, [key]);

	return (
		<div
			ref={gridRef}
			className="grid grid-cols-1 gap-2 flex-1 min-h-0 content-center"
		>
			{boxes.map((box) => {
				const Icon = box.Icon;
				const content = (
					<div className="flex w-full items-center gap-2 min-w-0">
						<div
							className={`flex flex-1 min-w-0 ${mode === "stacked" ? "flex-col items-start gap-0.5" : "items-center gap-2"}`}
						>
							<Icon className={`h-5 w-5 ${box.icon_class} flex-shrink-0`} />
							<FitText
								as="p"
								text={box.short ? [box.label, box.short] : box.label}
								className="w-full min-w-0 text-sm text-secondary-500 dark:text-white"
							/>
						</div>
						<p className="text-lg font-semibold text-secondary-900 dark:text-white">
							<CountUp value={box.value} />
						</p>
					</div>
				);
				const className = `card px-3 py-2 flex items-center text-left w-full ${tileClassName} ${box.className ?? ""}`;
				if (box.onClick) {
					return (
						<button
							key={box.label}
							type="button"
							onClick={box.onClick}
							className={className}
						>
							{content}
						</button>
					);
				}
				return (
					<Link
						key={box.label}
						to={box.to}
						state={box.state}
						className={className}
					>
						{content}
					</Link>
				);
			})}
		</div>
	);
};

export default StatTileGrid;

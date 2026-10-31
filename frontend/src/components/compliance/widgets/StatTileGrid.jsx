import { useLayoutEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";
import CountUp from "../../glass/CountUp";
import FitText from "../../ui/FitText";
import { measureInElement } from "../../ui/measureDom";

const GAP = 12;
const TILE_PADDING = 32;
const ICON_SPACE = 28;
const LIST_PADDING = 24;

export const tilesFitTwoColumns = ({ width, labelWidths, valueWidths }) => {
	const textSpace = (width - GAP) / 2 - TILE_PADDING - ICON_SPACE;
	return Math.max(0, ...labelWidths, ...valueWidths) <= textSpace;
};

const StatTileGrid = ({ boxes, tileClassName = "" }) => {
	const gridRef = useRef(null);
	const [mode, setMode] = useState("grid");
	const stacked = mode !== "grid";
	const key = boxes
		.map((b) => `${b.label}\u0001${b.short ?? b.label}\u0001${b.value}`)
		.join("\u0002");

	useLayoutEffect(() => {
		const grid = gridRef.current;
		if (!grid) return undefined;
		const entries = key.split("\u0002").map((e) => e.split("\u0001"));
		const measure = () => {
			const width = grid.clientWidth;
			if (width === 0) return;
			const label = (t) =>
				measureInElement(grid, t, { fontSize: "14px", fontWeight: "400" });
			const words = entries.flatMap(([full]) => full.split(/\s+/));
			const values = entries.map(([, , v]) =>
				measureInElement(grid, v, { fontSize: "18px", fontWeight: "600" }),
			);
			if (
				tilesFitTwoColumns({
					width,
					labelWidths: words.map(label),
					valueWidths: values,
				})
			) {
				setMode("grid");
				return;
			}
			const labelSpace = width - LIST_PADDING - Math.max(0, ...values) - 8;
			const shortest = Math.max(...entries.map(([, short]) => label(short)));
			setMode(shortest <= labelSpace - ICON_SPACE ? "list" : "listStacked");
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
			className={`grid ${stacked ? "grid-cols-1 gap-2" : "grid-cols-2 gap-3"} flex-1 min-h-0 content-center`}
		>
			{boxes.map((box) => {
				const Icon = box.Icon;
				const content = stacked ? (
					<div className="flex w-full items-center gap-2 min-w-0">
						<div
							className={`flex flex-1 min-w-0 ${mode === "listStacked" ? "flex-col items-start gap-0.5" : "items-center gap-2"}`}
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
				) : (
					<div className="flex items-center">
						<Icon className={`h-5 w-5 ${box.icon_class} mr-2 flex-shrink-0`} />
						<div className="min-w-0">
							<p className="text-sm text-secondary-500 dark:text-white">
								{box.label}
							</p>
							<p className="text-xl font-semibold text-secondary-900 dark:text-white">
								<CountUp value={box.value} />
							</p>
						</div>
					</div>
				);
				const className = `card ${stacked ? "px-3 py-2" : "p-4"} flex items-center text-left w-full ${tileClassName} ${box.className ?? ""}`;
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

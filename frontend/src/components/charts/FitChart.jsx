import {
	forwardRef,
	useCallback,
	useEffect,
	useLayoutEffect,
	useMemo,
	useRef,
	useState,
} from "react";
import "./chartDpr";
import { measureInElement } from "../ui/measureDom";
import { barLabelsAbovePlugin, fitChart } from "./chartFit";

const PLUGINS = [barLabelsAbovePlugin];

const FitChart = forwardRef(
	({ chart: ChartComponent, data, options, className, legendAction }, ref) => {
		const boxRef = useRef(null);
		const chartRef = useRef(null);
		const [size, setSize] = useState(null);

		const setChartRef = useCallback(
			(chart) => {
				chartRef.current = chart;
				if (typeof ref === "function") ref(chart);
				else if (ref) ref.current = chart;
			},
			[ref],
		);

		useLayoutEffect(() => {
			const el = boxRef.current;
			if (!el) return undefined;
			const measure = () => {
				const width = Math.round(el.clientWidth);
				const height = Math.round(el.clientHeight);
				setSize((prev) =>
					prev && prev.width === width && prev.height === height
						? prev
						: { width, height },
				);
			};
			measure();
			if (typeof ResizeObserver === "undefined") return undefined;
			const observer = new ResizeObserver(measure);
			observer.observe(el);
			return () => observer.disconnect();
		}, []);

		const fitted = useMemo(
			() =>
				fitChart(options, data, size, (text) =>
					measureInElement(boxRef.current, text, {
						fontSize: "12px",
						fontWeight: "400",
					}),
				),
			[options, data, size],
		);

		// update() never resizes, so changed options would otherwise draw at the stale size.
		useEffect(() => {
			if (fitted) chartRef.current?.resize();
		}, [fitted]);

		const labelsKey = (data?.labels ?? []).join("\u0000");
		const labelCount = data?.labels?.length ?? 0;
		const [, setVisibilityVersion] = useState(0);
		const shownCount = useRef(0);
		// biome-ignore lint/correctness/useExhaustiveDependencies: reset when the label set changes
		useEffect(() => {
			const instance = chartRef.current;
			const span = Math.max(shownCount.current, labelCount);
			shownCount.current = labelCount;
			if (!instance?.getDataVisibility) return;
			let changed = false;
			for (let i = 0; i < span; i += 1) {
				if (!instance.getDataVisibility(i)) {
					instance.toggleDataVisibility(i);
					changed = true;
				}
			}
			if (changed) instance.update();
			setVisibilityVersion((v) => v + 1);
		}, [labelsKey]);

		const isHidden = (index) =>
			chartRef.current?.getDataVisibility
				? !chartRef.current.getDataVisibility(index)
				: false;

		const toggle = (index) => {
			const instance = chartRef.current;
			if (!instance) return;
			instance.toggleDataVisibility(index);
			instance.update();
			setVisibilityVersion((v) => v + 1);
		};

		const chart = size && (
			<ChartComponent
				ref={setChartRef}
				data={fitted.data}
				options={fitted.options}
				plugins={PLUGINS}
			/>
		);
		const arc = fitted.arcLayout;

		if (arc) {
			const legend = (
				<ul
					className={
						arc.position === "right"
							? "box-content flex flex-col gap-0 md:gap-1 overflow-y-auto max-h-full"
							: "box-content flex flex-wrap content-start justify-center gap-x-3 gap-y-0 md:gap-y-1 overflow-y-auto md:mt-2"
					}
					style={
						arc.position === "right"
							? { width: arc.legendWidth }
							: { height: arc.legendHeight }
					}
				>
					{arc.items.map((item, i) => {
						const action = legendAction?.(i);
						return (
							<li
								key={item.label}
								className="flex min-h-[44px] min-w-0 max-w-full items-center md:min-h-0"
							>
								<button
									type="button"
									onClick={action ? action.onClick : () => toggle(i)}
									aria-label={
										action
											? action.label
											: `${isHidden(i) ? "Show" : "Hide"} ${item.label}`
									}
									title={item.label}
									className="relative flex items-start gap-1.5 min-h-[20px] min-w-0 max-w-full py-0.5 text-left text-xs leading-4 text-secondary-700 hover:text-secondary-900 dark:text-secondary-200 dark:hover:text-white before:absolute before:-inset-x-1 before:-inset-y-2 before:content-[''] md:before:inset-y-0"
								>
									<span
										className="mt-[3px] h-2.5 w-2.5 flex-shrink-0 rounded-full"
										style={{ backgroundColor: item.colour }}
									/>
									<span
										className={`min-w-0 break-words ${isHidden(i) ? "line-through opacity-50" : ""}`}
									>
										{item.label}
									</span>
								</button>
							</li>
						);
					})}
					{arc.more?.length > 0 && (
						<li
							className="flex items-center h-5 text-xs text-secondary-500 dark:text-secondary-300"
							title={arc.more.join(", ")}
						>
							<span aria-hidden="true">+{arc.more.length} more</span>
							<span className="sr-only">{`Also: ${arc.more.join(", ")}`}</span>
						</li>
					)}
				</ul>
			);
			return (
				<div
					ref={boxRef}
					className={`relative min-h-[150px] ${className ?? ""}`}
				>
					{arc.position === "right" ? (
						<div className="absolute inset-0 flex items-center justify-center gap-4">
							<div
								className="relative h-full flex-shrink-0"
								style={{ width: arc.diameter + 4 }}
							>
								<div className="absolute inset-0">{chart}</div>
							</div>
							{legend}
						</div>
					) : (
						<div className="absolute inset-0 flex flex-col">
							<div className="relative flex-1 min-h-0">
								<div className="absolute inset-0">{chart}</div>
							</div>
							{legend}
						</div>
					)}
				</div>
			);
		}

		return (
			<div
				ref={boxRef}
				className={`relative min-h-[150px] ${className ?? ""}`}
				style={fitted.minHeight ? { minHeight: fitted.minHeight } : undefined}
			>
				<div className="absolute inset-0">{chart}</div>
			</div>
		);
	},
);

FitChart.displayName = "FitChart";

export default FitChart;

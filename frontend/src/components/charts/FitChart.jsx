import { forwardRef, useLayoutEffect, useMemo, useRef, useState } from "react";
import { barLabelsAbovePlugin, fitChart } from "./chartFit";

const PLUGINS = [barLabelsAbovePlugin];

const FitChart = forwardRef(
	({ chart: ChartComponent, data, options, className }, ref) => {
		const boxRef = useRef(null);
		const [size, setSize] = useState(null);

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
			() => fitChart(options, data, size),
			[options, data, size],
		);

		return (
			<div ref={boxRef} className={className}>
				{size && (
					<ChartComponent
						ref={ref}
						data={fitted.data}
						options={fitted.options}
						plugins={PLUGINS}
					/>
				)}
			</div>
		);
	},
);

FitChart.displayName = "FitChart";

export default FitChart;

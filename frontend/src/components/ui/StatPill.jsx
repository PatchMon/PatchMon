import { useLayoutEffect, useRef, useState } from "react";
import FitText from "./FitText";
import { measureInElement } from "./measureDom";

const ICON = 20;
const GAP = 8;

export const suffixFits = ({ width, shortLabel, value, suffix }) =>
	shortLabel + value + suffix + 4 + GAP * 2 + ICON <= width;

const StatPill = ({
	icon: Icon,
	iconClass = "",
	label,
	short,
	value,
	valueClass = "text-secondary-900 dark:text-white",
	suffix,
	onClick,
	title,
	className = "",
}) => {
	const ref = useRef(null);
	const valueRef = useRef(null);
	const [showSuffix, setShowSuffix] = useState(Boolean(suffix));
	const labels = short ? [label, short] : [label];
	const description = [label, suffix].filter(Boolean).join(", ");

	useLayoutEffect(() => {
		const el = ref.current;
		if (!el || !suffix) return undefined;
		const measure = () => {
			const cs = getComputedStyle(el);
			const width =
				el.clientWidth -
				Number.parseFloat(cs.paddingLeft) -
				Number.parseFloat(cs.paddingRight);
			if (width <= 0) return;
			const text = (t, size) =>
				measureInElement(el, t, { fontSize: size, fontWeight: "400" });
			setShowSuffix(
				suffixFits({
					width,
					shortLabel: text(short ?? label, "14px"),
					value: valueRef.current?.getBoundingClientRect().width ?? 0,
					suffix: text(suffix, "12px"),
				}),
			);
		};
		measure();
		document.fonts?.ready?.then(measure);
		if (typeof ResizeObserver === "undefined") return undefined;
		const observer = new ResizeObserver(measure);
		observer.observe(el);
		if (valueRef.current) observer.observe(valueRef.current);
		return () => observer.disconnect();
	}, [label, short, suffix]);

	return (
		<button
			ref={ref}
			type="button"
			onClick={onClick}
			title={title ?? description}
			className={`card motion-lift flex h-12 w-full min-w-0 items-center gap-2 px-3 text-left transition-shadow duration-200 hover:shadow-card-hover dark:hover:shadow-card-hover-dark ${className}`}
		>
			{Icon && <Icon className={`h-5 w-5 flex-shrink-0 ${iconClass}`} />}
			<FitText
				as="span"
				text={labels}
				title={description}
				className="min-w-0 flex-1 text-sm text-secondary-600 dark:text-secondary-200"
			/>
			<span className="flex flex-shrink-0 items-baseline gap-1 whitespace-nowrap">
				<span
					ref={valueRef}
					className={`text-base font-semibold tabular-nums ${valueClass}`}
				>
					{value}
				</span>
				{suffix && (
					<span
						className={
							showSuffix
								? "text-xs text-secondary-500 dark:text-secondary-300"
								: "sr-only"
						}
					>
						{suffix}
					</span>
				)}
			</span>
		</button>
	);
};

export default StatPill;

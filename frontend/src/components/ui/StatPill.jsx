import { useLayoutEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";
import FitText from "./FitText";
import { measureInElement } from "./measureDom";

const ICON = 20;
const GAP = 8;

const GRID_COLUMNS = {
	1: "grid-cols-1",
	2: "grid-cols-2",
	3: "grid-cols-2 md:grid-cols-3",
	4: "grid-cols-2 lg:grid-cols-4",
	5: "grid-cols-2 md:grid-cols-3 lg:grid-cols-5",
	6: "grid-cols-2 md:grid-cols-3 xl:grid-cols-6",
};

export const statPillGridClass = (count) =>
	`grid gap-2 sm:gap-3 ${count >= 3 ? "max-md:[&>*:last-child:nth-child(odd)]:col-span-2 " : ""}${GRID_COLUMNS[count] ?? GRID_COLUMNS[4]}`;

const STAT_TONES = {
	neutral: {
		iconClass: "text-secondary-500 dark:text-secondary-300",
		valueClass: "text-secondary-900 dark:text-white",
	},
	warning: {
		iconClass: "text-warning-600 dark:text-warning-400",
		valueClass: "text-warning-600 dark:text-warning-400",
	},
	danger: {
		iconClass: "text-danger-600 dark:text-danger-400",
		valueClass: "text-danger-600 dark:text-danger-400",
	},
};

export const statTone = (needsAttention, tone = "warning") =>
	STAT_TONES[needsAttention ? tone : "neutral"] ?? STAT_TONES.neutral;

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
	keepSuffix = false,
	tip,
	name,
	onClick,
	to,
	state,
	title,
	className = "",
	...rest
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

	const Tag = to ? Link : onClick ? "button" : "div";
	const interactive =
		to || onClick
			? "motion-lift transition-shadow duration-200 hover:shadow-card-hover dark:hover:shadow-card-hover-dark disabled:cursor-not-allowed disabled:opacity-50"
			: "";
	const wrapSuffix = Boolean(suffix) && keepSuffix && !showSuffix;
	const tagProps = to
		? { to, state }
		: { type: onClick ? "button" : undefined };

	const boxClass = `card flex ${wrapSuffix ? "min-h-12 py-1.5" : "h-12"} w-full min-w-0 items-center gap-2 px-3 text-left ${interactive} ${className}`;
	const content = (
		<>
			{Icon && <Icon className={`h-5 w-5 flex-shrink-0 ${iconClass}`} />}
			<FitText
				as="span"
				text={labels}
				title={description}
				className="min-w-0 flex-1 text-sm text-secondary-600 dark:text-secondary-200"
			/>
			<span
				className={`flex flex-shrink-0 whitespace-nowrap ${wrapSuffix ? "flex-col items-end" : "items-baseline gap-1"}`}
			>
				<span
					ref={valueRef}
					className={`text-base font-semibold tabular-nums ${valueClass}`}
				>
					{value}
					{tip}
				</span>
				{suffix && (
					<span
						className={
							showSuffix || wrapSuffix
								? "text-xs text-secondary-500 dark:text-secondary-300"
								: "sr-only"
						}
					>
						{suffix}
					</span>
				)}
			</span>
		</>
	);

	// A button cannot hold the button of the tip, so the tile's own one lies under it.
	if (tip && Tag !== "div") {
		return (
			<div ref={ref} className={`relative ${boxClass}`}>
				<Tag
					{...tagProps}
					onClick={onClick}
					title={title ?? description}
					aria-label={name ?? description}
					className="absolute inset-0 rounded-[inherit] focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500"
					{...rest}
				/>
				{content}
			</div>
		);
	}
	return (
		<Tag
			ref={ref}
			{...tagProps}
			onClick={onClick}
			title={title ?? description}
			className={boxClass}
			{...rest}
		>
			{content}
		</Tag>
	);
};

export default StatPill;

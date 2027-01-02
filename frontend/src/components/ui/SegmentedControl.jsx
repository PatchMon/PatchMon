import { useRef } from "react";
import { useGlassSegmented } from "../glass/useGlassSegmented";

const keyOf = (v) => (v === undefined || v === null ? "" : String(v));

const step = (key, index, count) => {
	switch (key) {
		case "ArrowRight":
		case "ArrowDown":
			return (index + 1) % count;
		case "ArrowLeft":
		case "ArrowUp":
			return (index - 1 + count) % count;
		case "Home":
			return 0;
		case "End":
			return count - 1;
		default:
			return null;
	}
};

export const nextIndex = (key, index, count, isDisabled = () => false) => {
	let next = step(key, index, count);
	if (next === null) return null;
	const backwards = key === "ArrowLeft" || key === "ArrowUp" || key === "End";
	for (let tries = 0; tries < count && isDisabled(next); tries += 1) {
		next = backwards ? (next - 1 + count) % count : (next + 1) % count;
	}
	return isDisabled(next) ? null : next;
};

const WIDE_LABEL = 20;
const LONG_GROUP = 34;

const labelLength = (opt) => String(opt.label ?? "").length;

export const shouldStack = (options) =>
	options.length >= 4 ||
	options.reduce((n, o) => n + labelLength(o), 0) > LONG_GROUP;

export const stackSpans = (options) => {
	const spans = options.map((o) => labelLength(o) > WIDE_LABEL);
	let col = 0;
	for (let i = 0; i < spans.length; i += 1) {
		if (spans[i]) {
			if (col === 1) spans[i - 1] = true;
			col = 0;
		} else {
			col = (col + 1) % 2;
		}
	}
	if (col === 1) spans[spans.length - 1] = true;
	return spans;
};

const SegmentedControl = ({
	value,
	options,
	onChange,
	disabled = false,
	ariaLabel,
	ariaLabelledby,
	ariaDescribedby,
	invalid = false,
	className = "",
}) => {
	const seg = useGlassSegmented([keyOf(value), options.length]);
	const buttons = useRef([]);
	const selected = options.findIndex((o) => keyOf(o.value) === keyOf(value));
	const focusable = Math.max(selected, 0);
	const stack = shouldStack(options);
	const spans = stack ? stackSpans(options) : [];
	const neutralSelected = Boolean(options[selected]?.neutral);

	const choose = (index) => {
		const opt = options[index];
		if (!opt || opt.disabled) return;
		if (keyOf(opt.value) !== keyOf(value)) onChange(opt.value);
	};

	const onKeyDown = (event, index) => {
		const next = nextIndex(event.key, index, options.length, (i) =>
			Boolean(options[i]?.disabled),
		);
		if (next === null) return;
		event.preventDefault();
		buttons.current[next]?.focus();
		choose(next);
	};

	return (
		<div
			ref={seg.ref}
			role="radiogroup"
			aria-label={ariaLabelledby ? undefined : ariaLabel}
			aria-labelledby={ariaLabelledby}
			aria-describedby={ariaDescribedby}
			aria-invalid={invalid || undefined}
			aria-disabled={disabled || undefined}
			data-track
			data-tone={neutralSelected ? undefined : "soft"}
			className={`glass-segmented max-w-full gap-1 rounded-lg p-1 bg-secondary-100 dark:bg-secondary-900/60 ${
				stack
					? "grid w-full grid-cols-2 sm:inline-flex sm:w-auto sm:flex-wrap sm:items-center"
					: "inline-flex flex-wrap items-center"
			} ${
				invalid ? "ring-1 ring-danger-500 dark:ring-danger-400" : ""
			} ${className}`}
		>
			{seg.indicator}
			{options.map((opt, index) => {
				const checked = index === selected;
				const spanLast = stack && spans[index];
				return (
					// biome-ignore lint/a11y/useSemanticElements: buttons keep the glass indicator and focus ring a native radio cannot
					<button
						key={keyOf(opt.value)}
						ref={(el) => {
							buttons.current[index] = el;
						}}
						type="button"
						role="radio"
						aria-checked={checked}
						data-active={checked ? "true" : undefined}
						tabIndex={index === focusable ? 0 : -1}
						disabled={disabled || opt.disabled}
						title={opt.title}
						aria-label={opt.ariaLabel}
						onClick={() => choose(index)}
						onKeyDown={(e) => onKeyDown(e, index)}
						className={`inline-flex items-center justify-center rounded-md px-3 py-1 text-sm transition-colors min-h-[44px] md:min-h-[34px] focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 disabled:cursor-not-allowed disabled:opacity-50 ${
							stack
								? "w-full text-center whitespace-nowrap sm:w-auto"
								: "whitespace-nowrap"
						} ${spanLast ? "col-span-2 sm:col-span-1" : ""} ${
							checked
								? opt.neutral
									? "font-semibold bg-white text-secondary-800 shadow-sm ring-1 ring-secondary-300 dark:bg-secondary-700 dark:text-white dark:ring-secondary-500"
									: "font-semibold bg-white text-primary-900 shadow-sm dark:bg-primary-600 dark:text-white"
								: "font-medium text-secondary-600 hover:text-secondary-900 hover:bg-white/60 dark:text-secondary-300 dark:hover:text-white dark:hover:bg-secondary-700"
						}`}
					>
						{opt.label}
					</button>
				);
			})}
		</div>
	);
};

export default SegmentedControl;

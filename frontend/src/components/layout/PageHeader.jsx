import { ChevronLeft, ChevronRight } from "lucide-react";
import {
	useCallback,
	useEffect,
	useLayoutEffect,
	useRef,
	useState,
} from "react";
import { createPortal } from "react-dom";
import { usePageHeaderSlots } from "../../contexts/PageHeaderContext";
import { useGlassSegmented } from "../glass/useGlassSegmented";
import EmphasisFrame from "../ui/EmphasisFrame";
import Tooltip from "../ui/Tooltip";

const PageHeader = ({ title, tabs, toolbar, actions }) => {
	const slots = usePageHeaderSlots();
	const setTitle = slots?.setTitle;

	useEffect(() => {
		if (!setTitle || !title) return undefined;
		setTitle(title);
		return () => setTitle(null);
	}, [setTitle, title]);

	if (!slots) {
		if (!tabs && !toolbar && !actions) return null;
		return (
			<div className="flex flex-wrap items-center justify-between gap-3 mb-4">
				<div className="flex min-w-0 flex-1 items-center gap-2">
					{tabs}
					{toolbar}
				</div>
				<div className="flex items-center gap-2">{actions}</div>
			</div>
		);
	}

	return (
		<>
			{(tabs || toolbar) && slots.toolbarEl
				? createPortal(
						<div className="flex w-full min-w-0 items-center gap-2">
							{tabs}
							{toolbar}
						</div>,
						slots.toolbarEl,
					)
				: null}
			{actions && slots.actionsEl
				? createPortal(
						<div className="flex items-center gap-2">{actions}</div>,
						slots.actionsEl,
					)
				: null}
		</>
	);
};

const PAD_STEP_PX = 4;

const prefersReducedMotion = () =>
	document.documentElement.dataset.reduceMotion === "true" ||
	Boolean(window.matchMedia?.("(prefers-reduced-motion: reduce)").matches);
const EDGE_ROOM_PX = 36;

const useTabStripOverflow = (stripRef, wrapperRef, tabCount, active) => {
	const [state, setState] = useState({
		compact: false,
		canLeft: false,
		canRight: false,
	});
	const compactRef = useRef(false);

	const measure = useCallback(() => {
		const el = stripRef.current;
		const wrapper = wrapperRef.current;
		if (!el || !wrapper) return;
		const delta = compactRef.current ? tabCount * PAD_STEP_PX * 2 : 0;
		const natural = el.scrollWidth + delta;
		const compact = natural > wrapper.clientWidth + 1;
		compactRef.current = compact;
		const canLeft = el.scrollLeft > 1;
		const canRight = el.scrollLeft + el.clientWidth < el.scrollWidth - 1;
		setState((prev) =>
			prev.compact === compact &&
			prev.canLeft === canLeft &&
			prev.canRight === canRight
				? prev
				: { compact, canLeft, canRight },
		);
	}, [stripRef, wrapperRef, tabCount]);

	useLayoutEffect(() => {
		const el = stripRef.current;
		if (!el) return undefined;
		measure();
		el.addEventListener("scroll", measure, { passive: true });
		if (typeof ResizeObserver === "undefined") {
			return () => el.removeEventListener("scroll", measure);
		}
		const observer = new ResizeObserver(measure);
		observer.observe(el);
		if (wrapperRef.current) observer.observe(wrapperRef.current);
		for (const child of el.children) observer.observe(child);
		return () => {
			el.removeEventListener("scroll", measure);
			observer.disconnect();
		};
	}, [measure, stripRef, wrapperRef]);

	const firstScrollRef = useRef(true);
	// biome-ignore lint/correctness/useExhaustiveDependencies: re-run when the active tab or layout density changes
	useLayoutEffect(() => {
		const el = stripRef.current;
		const tab = el?.querySelector('[aria-current="page"]');
		if (!el || !tab || el.scrollWidth <= el.clientWidth + 1) {
			firstScrollRef.current = false;
			return;
		}
		const left = tab.offsetLeft - EDGE_ROOM_PX;
		const right = tab.offsetLeft + tab.offsetWidth + EDGE_ROOM_PX;
		let target = null;
		if (left < el.scrollLeft) target = left;
		else if (right > el.scrollLeft + el.clientWidth)
			target = right - el.clientWidth;
		if (target !== null) {
			el.scrollTo({
				left: Math.max(0, target),
				behavior:
					firstScrollRef.current || prefersReducedMotion() ? "auto" : "smooth",
			});
		}
		firstScrollRef.current = false;
	}, [active, state.compact, stripRef]);

	const scrollBy = (direction) => {
		const el = stripRef.current;
		if (!el) return;
		el.scrollBy({
			left: direction * el.clientWidth * 0.6,
			behavior: prefersReducedMotion() ? "auto" : "smooth",
		});
	};

	return { ...state, scrollBy };
};

const fadeMask = (canLeft, canRight) => {
	if (!canLeft && !canRight) return undefined;
	const l = canLeft ? "transparent 0, #000 28px" : "#000 0";
	const r = canRight ? "#000 calc(100% - 28px), transparent 100%" : "#000 100%";
	const image = `linear-gradient(to right, ${l}, ${r})`;
	return { maskImage: image, WebkitMaskImage: image };
};

export const HeaderTabs = ({
	tabs,
	active,
	onChange,
	onPrefetch,
	label = "Sections",
}) => {
	const seg = useGlassSegmented([active, tabs.length]);
	const wrapperRef = useRef(null);
	const { compact, canLeft, canRight, scrollBy } = useTabStripOverflow(
		seg.ref,
		wrapperRef,
		tabs.length,
		active,
	);

	const chevron = (direction) => {
		const Icon = direction < 0 ? ChevronLeft : ChevronRight;
		return (
			<button
				type="button"
				tabIndex={-1}
				onClick={() => scrollBy(direction)}
				aria-label={
					direction < 0 ? "Scroll sections left" : "Scroll sections right"
				}
				className="hidden md:flex h-8 w-6 flex-shrink-0 items-center justify-center rounded-md text-secondary-500 hover:text-secondary-900 hover:bg-secondary-100 dark:text-secondary-300 dark:hover:text-white dark:hover:bg-secondary-700"
			>
				<Icon className="h-4 w-4" />
			</button>
		);
	};

	return (
		<div ref={wrapperRef} className="flex w-full min-w-0 items-center gap-0.5">
			{canLeft && chevron(-1)}
			<nav
				ref={seg.ref}
				aria-label={label}
				data-overflowing={canLeft || canRight || undefined}
				className="glass-segmented flex min-w-0 items-center overflow-x-auto scrollbar-hide"
				style={fadeMask(canLeft, canRight)}
				data-variant="underline"
			>
				{seg.indicator}
				{tabs.map((tab) => {
					const isActive = tab.id === active;
					const Icon = tab.icon;
					const iconOnly = Boolean(tab.iconOnly && Icon);
					const button = (
						<button
							key={tab.id}
							type="button"
							aria-current={isActive ? "page" : undefined}
							aria-label={iconOnly ? tab.label : undefined}
							onClick={() => onChange(tab.id)}
							onMouseEnter={onPrefetch ? () => onPrefetch(tab.id) : undefined}
							onFocus={onPrefetch ? () => onPrefetch(tab.id) : undefined}
							className={`inline-flex flex-shrink-0 items-center gap-1.5 whitespace-nowrap border-b-2 text-sm font-medium transition-colors min-h-[44px] md:h-14 ${
								compact ? "px-2" : "px-3"
							}${iconOnly ? " justify-center min-w-[44px] md:min-w-0" : ""} ${
								isActive
									? "border-primary-500 text-primary-600 dark:text-primary-400"
									: "border-transparent text-secondary-500 hover:text-secondary-800 dark:text-secondary-300 dark:hover:text-white"
							}`}
						>
							{Icon && (
								<Icon
									className="h-4 w-4 flex-shrink-0"
									aria-hidden={iconOnly || undefined}
								/>
							)}
							{!iconOnly && tab.label}
							{tab.badge != null && tab.badge !== "" && (
								<span className="ml-0.5 inline-flex items-center justify-center rounded px-1.5 text-xs font-medium bg-secondary-100 text-secondary-700 dark:bg-secondary-600 dark:text-secondary-100">
									{tab.badge}
								</span>
							)}
						</button>
					);
					return iconOnly ? (
						<Tooltip
							key={tab.id}
							content={tab.label}
							side="bottom"
							variant="label"
						>
							{button}
						</Tooltip>
					) : (
						button
					);
				})}
			</nav>
			{canRight && chevron(1)}
		</div>
	);
};

export const HeaderSection = ({ icon: Icon, label }) => (
	<h2 className="flex min-w-0 items-center gap-1.5 px-3 text-sm font-semibold text-secondary-900 dark:text-white min-h-[44px] md:h-14">
		<Icon className="h-4 w-4 flex-shrink-0" aria-hidden="true" />
		<span className="truncate">{label}</span>
	</h2>
);

export const HeaderIconButton = ({
	icon: Icon,
	label,
	onClick,
	disabled = false,
	spinning = false,
	emphasis = false,
	className = "",
}) => (
	<EmphasisFrame active={emphasis}>
		<Tooltip content={label} side="bottom" variant="label">
			<button
				type="button"
				aria-label={label}
				onClick={onClick}
				disabled={disabled}
				className={`btn-outline p-0 h-[38px] w-[38px] min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 disabled:opacity-50 disabled:cursor-not-allowed ${className}`}
			>
				<Icon className={`h-4 w-4 ${spinning ? "animate-spin" : ""}`} />
			</button>
		</Tooltip>
	</EmphasisFrame>
);

export const HeaderActionButton = ({
	icon: Icon,
	label,
	onClick,
	disabled = false,
	spinning = false,
	primary = false,
}) => (
	<button
		type="button"
		onClick={onClick}
		disabled={disabled}
		title={label}
		className={`${primary ? "btn-primary" : "btn-outline"} gap-2 whitespace-nowrap px-0 sm:px-3 h-[38px] min-h-[44px] min-w-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed`}
	>
		<Icon
			className={`h-4 w-4 flex-shrink-0 ${spinning ? "animate-spin" : ""}`}
			aria-hidden="true"
		/>
		<span className="sr-only sm:not-sr-only">{label}</span>
	</button>
);

export default PageHeader;

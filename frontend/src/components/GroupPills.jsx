import { useLayoutEffect, useRef, useState } from "react";
import { useMediaQuery } from "../hooks/useMediaQuery";
import { fullPillsThatFit } from "../utils/groupPills";
import { measureInElement } from "./ui/measureDom";
import Tooltip from "./ui/Tooltip";

const PILL_PADDING = 20;
const COUNT_PADDING = 12;
const ROWS_PER_COLUMN = 10;
const COLUMN_REM = 15;
const PILL_TEXT = { fontSize: "12px", fontWeight: 500 };

const Pill = ({ group, className = "" }) => (
	<span
		className={`rounded-md px-2.5 py-0.5 text-xs font-medium text-white ${className}`}
		style={{ backgroundColor: group.color }}
	>
		{group.name}
	</span>
);

const AllNames = ({ groups }) => {
	const columns = Math.ceil(groups.length / ROWS_PER_COLUMN);
	return (
		<span
			className="block gap-4"
			style={{
				columnCount: columns,
				width: `min(${columns * COLUMN_REM}rem, calc(100vw - 3rem))`,
			}}
		>
			{groups.map((g) => (
				<span key={g.id} className="block break-inside-avoid">
					{g.name}
				</span>
			))}
		</span>
	);
};

// The groups that fit, then how many more there are. If anything is cut, focus or a tap names them all.
const OneLine = ({ groups }) => {
	const ref = useRef(null);
	const [fit, setFit] = useState({ shown: groups.length, cut: false });
	const names = groups.map((g) => g.name).join(", ");

	// biome-ignore lint/correctness/useExhaustiveDependencies: names stands for the groups
	useLayoutEffect(() => {
		const el = ref.current;
		if (!el) return undefined;
		const measure = () => {
			const next = fullPillsThatFit(
				groups.map(
					(g) => measureInElement(el, g.name, PILL_TEXT) + PILL_PADDING,
				),
				el.clientWidth,
				measureInElement(el, `+${groups.length - 1}`, PILL_TEXT) +
					COUNT_PADDING,
			);
			setFit((now) =>
				now.shown === next.shown && now.cut === next.cut ? now : next,
			);
		};
		measure();
		document.fonts?.ready?.then(measure);
		if (typeof ResizeObserver === "undefined") return undefined;
		const observer = new ResizeObserver(measure);
		observer.observe(el);
		return () => observer.disconnect();
	}, [names]);

	const more = groups.length - fit.shown;
	const pills = (
		<>
			{groups.slice(0, fit.shown).map((group) => (
				<Pill key={group.id} group={group} className="min-w-0 truncate" />
			))}
			{more > 0 && (
				<span className="flex-shrink-0 rounded-md bg-secondary-200 px-1.5 py-0.5 text-xs font-medium text-secondary-700 dark:bg-secondary-600 dark:text-white">
					+{more}
				</span>
			)}
		</>
	);
	return (
		<div ref={ref} className="relative min-w-0 flex-1 truncate">
			{fit.cut ? (
				<Tooltip
					content={<AllNames groups={groups} />}
					variant="large"
					className="[overflow-wrap:anywhere]"
				>
					<button
						type="button"
						aria-label={`Host groups: ${names}`}
						className="flex max-w-full cursor-default items-center gap-1 rounded-md text-left focus-visible:outline focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-primary-500"
					>
						{pills}
					</button>
				</Tooltip>
			) : (
				<div className="flex items-center gap-1">{pills}</div>
			)}
		</div>
	);
};

const GroupPills = ({ groups }) =>
	useMediaQuery("(min-width: 1024px)") ? (
		<OneLine groups={groups} />
	) : (
		<div className="flex flex-wrap items-center gap-1">
			{groups.map((group) => (
				<Pill key={group.id} group={group} />
			))}
		</div>
	);

export default GroupPills;

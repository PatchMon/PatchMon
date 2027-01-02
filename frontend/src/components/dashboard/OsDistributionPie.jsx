import { ArrowLeft, List } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import FitChart from "../charts/FitChart";
import CardLinkIcon, { ChartCardHeader } from "../ui/CardLinkIcon";
import { formatHosts, topOsSlices } from "./osDistributionGroups";

const SLICE_COLOURS = [
	"#3B82F6",
	"#10B981",
	"#F59E0B",
	"#8B5CF6",
	"#06B6D4",
	"#EC4899",
];
const OTHERS_COLOUR = "#6B7280";

const OsDistributionPie = ({ distribution, chart, options }) => {
	const navigate = useNavigate();
	const [showOthers, setShowOthers] = useState(false);
	const { slices, others } = useMemo(
		() => topOsSlices(distribution),
		[distribution],
	);
	const othersIndex = others.length > 0 ? slices.length : -1;
	const othersLabel = `And ${others.length} others`;

	const backRef = useRef(null);
	const listButtonRef = useRef(null);
	const focusAfterToggle = useRef(false);

	useEffect(() => {
		if (!focusAfterToggle.current) return;
		focusAfterToggle.current = false;
		(showOthers ? backRef : listButtonRef).current?.focus();
	}, [showOthers]);

	const openOthers = () => {
		focusAfterToggle.current = true;
		setShowOthers(true);
	};
	const closeOthers = () => {
		focusAfterToggle.current = true;
		setShowOthers(false);
	};

	useEffect(() => {
		if (others.length === 0) setShowOthers(false);
	}, [others.length]);

	const chartData = useMemo(
		() => ({
			labels: [
				...slices.map((slice) => slice.label),
				...(othersIndex >= 0 ? [othersLabel] : []),
			],
			datasets: [
				{
					data: [
						...slices.map((slice) => slice.count),
						...(othersIndex >= 0
							? [others.reduce((sum, slice) => sum + slice.count, 0)]
							: []),
					],
					backgroundColor: [
						...slices.map((_, i) => SLICE_COLOURS[i]),
						...(othersIndex >= 0 ? [OTHERS_COLOUR] : []),
					],
					borderWidth: 0,
				},
			],
		}),
		[slices, others, othersIndex, othersLabel],
	);

	const chartOptions = {
		...options,
		onClick: (_event, elements) => {
			if (elements.length === 0) return;
			const index = elements[0].index;
			if (index === othersIndex) {
				openOthers();
				return;
			}
			const href = slices[index]?.href;
			if (href) navigate(href);
		},
		onHover: (event, elements) => {
			event.native.target.style.cursor =
				elements.length > 0 ? "pointer" : "default";
		},
	};

	const legendAction = (index) =>
		index === othersIndex
			? {
					label: `${othersLabel}: list the remaining operating systems`,
					onClick: openOthers,
				}
			: null;

	return (
		<div
			className="card p-4 sm:p-6 w-full h-full flex flex-col"
			onKeyDown={(event) => {
				if (showOthers && event.key === "Escape" && !event.defaultPrevented) {
					event.preventDefault();
					closeOthers();
				}
			}}
		>
			<ChartCardHeader title="OS Distribution">
				{others.length > 0 && !showOthers ? (
					<CardLinkIcon
						icon={List}
						buttonRef={listButtonRef}
						onClick={openOthers}
						label={`List the ${others.length} other operating systems`}
					/>
				) : null}
				{showOthers ? (
					<button
						ref={backRef}
						type="button"
						onClick={closeOthers}
						aria-label="Back to chart"
						className="inline-flex items-center gap-1 min-h-[44px] sm:min-h-0 -my-2 sm:-my-1 px-2 rounded-lg text-sm font-medium text-primary-700 hover:bg-secondary-100 dark:text-primary-300 dark:hover:bg-secondary-700/60"
					>
						<ArrowLeft className="h-4 w-4" aria-hidden="true" />
						Back
					</button>
				) : null}
			</ChartCardHeader>
			{slices.length === 0 ? (
				<p className="flex-1 flex items-center justify-center text-sm text-secondary-500 dark:text-secondary-400">
					No operating system data yet.
				</p>
			) : showOthers ? (
				<ul
					className="flex-1 min-h-0 overflow-y-auto pr-1 divide-y divide-secondary-200 dark:divide-secondary-700"
					aria-label="Other operating systems"
				>
					{others.map((slice) => (
						<li key={slice.key}>
							{slice.href ? (
								<Link
									to={slice.href}
									className="flex items-center justify-between gap-3 min-h-[44px] sm:min-h-[36px] px-2 rounded-md text-sm text-secondary-900 hover:bg-secondary-100 dark:text-white dark:hover:bg-secondary-700/60"
								>
									<span className="min-w-0 break-words">{slice.label}</span>
									<span className="flex-shrink-0 tabular-nums text-secondary-600 dark:text-secondary-300">
										{formatHosts(slice.count)}
									</span>
								</Link>
							) : (
								<span className="flex items-center justify-between gap-3 min-h-[44px] sm:min-h-[36px] px-2 text-sm text-secondary-900 dark:text-white">
									<span className="min-w-0 break-words">{slice.label}</span>
									<span className="flex-shrink-0 tabular-nums text-secondary-600 dark:text-secondary-300">
										{formatHosts(slice.count)}
									</span>
								</span>
							)}
						</li>
					))}
				</ul>
			) : (
				<div className="relative w-full flex-1 min-h-[12rem]">
					<div className="absolute inset-0">
						<FitChart
							chart={chart}
							data={chartData}
							options={chartOptions}
							legendAction={legendAction}
							className="w-full h-full"
						/>
					</div>
				</div>
			)}
		</div>
	);
};

export default OsDistributionPie;

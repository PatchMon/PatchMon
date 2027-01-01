import {
	ArcElement,
	CategoryScale,
	Chart as ChartJS,
	Filler,
	Legend,
	LinearScale,
	LineElement,
	PointElement,
	Tooltip,
} from "chart.js";
import { Wrench } from "lucide-react";
import { useMemo, useRef, useState } from "react";
import { Doughnut, Line } from "react-chartjs-2";
import { decorateLineDatasets } from "../../components/charts/chartGradients";
import {
	chartGridColor,
	getDoughnutOptions,
} from "../../components/compliance/widgets/chartOptions";
import { useGlassSegmented } from "../../components/glass/useGlassSegmented";
import { ChartCardHeader } from "../../components/ui/CardLinkIcon";
import InfoTooltip from "../../components/ui/InfoTooltip";
import { useTheme } from "../../contexts/ThemeContext";
import { useFitRows } from "../../hooks/useFitRows";
import { FIX_STATES, fixLabel, packageFixState } from "./fixState";
import { LimitTip } from "./limitTips";
import { StatusBadge } from "./shared";
import {
	atLeast,
	LOWER_LIMIT_TEXT,
	packageLimitText,
	severityMeta,
} from "./vulnUtils";

ChartJS.register(
	ArcElement,
	CategoryScale,
	LinearScale,
	PointElement,
	LineElement,
	Filler,
	Tooltip,
	Legend,
);

export const FIXABILITY_SLICES = [
	{ keys: ["fixable"], state: "fixable" },
	{ keys: ["reboot"], state: "reboot_required" },
	{ keys: ["not_offered"], state: "not_offered" },
	{ keys: ["no_fix"], state: "no_fix" },
	{ keys: ["fix_unknown"], state: "unknown", optional: true },
	{ keys: ["mitigated"], state: "mitigated", optional: true },
].map((s) => ({
	...s,
	label: fixLabel(s.state),
	hex: FIX_STATES[s.state].hex,
}));

export const FixabilityDoughnut = ({
	fixability,
	incomplete = false,
	onSlice,
	onPatchAll,
	patching,
	coverage,
	className = "",
}) => {
	const { isDark } = useTheme();
	const slices = FIXABILITY_SLICES.map((s) => ({
		...s,
		value: s.keys.reduce((n, k) => n + (Number(fixability?.[k]) || 0), 0),
	})).filter((s) => !s.optional || s.value > 0);
	const total = slices.reduce((n, s) => n + s.value, 0);
	const data = {
		labels: slices.map((s) => s.label),
		datasets: [
			{
				data: slices.map((s) => s.value),
				backgroundColor: slices.map((s) => s.hex),
				borderWidth: 0,
			},
		],
	};
	const base = getDoughnutOptions(isDark, false);
	const options = {
		...base,
		cutout: "72%",
		layout: { padding: 2 },
		plugins: { ...base.plugins, legend: { display: false } },
		onClick: (_e, elements) => {
			if (elements.length > 0) onSlice?.(slices[elements[0].index].state);
		},
		onHover: (event, elements) => {
			if (event.native?.target) {
				event.native.target.style.cursor =
					elements.length > 0 ? "pointer" : "default";
			}
		},
	};
	const fixableNow =
		(Number(fixability?.fixable) || 0) + (Number(fixability?.reboot) || 0);
	const fixablePct = total ? Math.round((fixableNow / total) * 100) : 0;
	const ringText = `${fixablePct}% of ${incomplete ? "the listed" : "these"} CVEs can be fixed today by patching or restarting.${incomplete ? ` ${LOWER_LIMIT_TEXT}` : ""}`;

	return (
		<div className={`card p-4 w-full min-h-0 flex flex-col ${className}`}>
			<ChartCardHeader
				title={
					<span className="flex items-center gap-1.5">
						Can it be fixed?
						{total > 0 && (
							<InfoTooltip label={ringText} content={ringText} side="bottom" />
						)}
					</span>
				}
				link={
					onSlice
						? { onClick: () => onSlice("all"), label: "View all CVEs" }
						: undefined
				}
			/>
			{total > 0 ? (
				<>
					<div className="-mt-2 flex min-h-0 flex-1 items-center gap-4">
						<div className="relative aspect-square h-28 sm:h-full max-h-40 min-h-[6rem] flex-shrink-0">
							<div className="absolute inset-0">
								<Doughnut data={data} options={options} />
							</div>
							<span className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center">
								<span className="text-lg font-semibold tabular-nums text-secondary-900 dark:text-white">
									{fixablePct}%
								</span>
								<span className="text-center text-xs leading-tight text-secondary-500 dark:text-white/70">
									fixable
									{incomplete && (
										<span className="block">
											of listed<span className="sr-only"> CVEs</span>
										</span>
									)}
								</span>
							</span>
						</div>
						<ul className="min-w-0 flex-1">
							{slices.map((sl) => (
								<li key={sl.state}>
									<button
										type="button"
										onClick={() => onSlice?.(sl.state)}
										disabled={!onSlice || sl.value === 0}
										className="w-full flex items-center justify-between gap-2 rounded-md px-1.5 text-left min-h-[44px] sm:min-h-[22px] text-sm leading-5 text-secondary-700 dark:text-white/90 enabled:hover:bg-secondary-100 dark:enabled:hover:bg-white/10 disabled:opacity-60"
										aria-label={`${sl.label}: ${atLeast(sl.value, incomplete)}. View these CVEs`}
									>
										<span className="flex min-w-0 items-center gap-2">
											<span
												aria-hidden="true"
												className="h-2.5 w-2.5 flex-shrink-0 rounded-full"
												style={{ backgroundColor: sl.hex }}
											/>
											<span className="truncate">{sl.label}</span>
										</span>
										<span className="tabular-nums font-semibold text-secondary-900 dark:text-white">
											{atLeast(sl.value, incomplete)}
										</span>
									</button>
								</li>
							))}
						</ul>
					</div>
					{onPatchAll && (
						<button
							type="button"
							onClick={onPatchAll}
							disabled={patching}
							className="btn-primary mt-3 gap-2 w-full flex-shrink-0 py-0 min-h-[44px] sm:min-h-0 sm:h-8 disabled:opacity-50 disabled:cursor-not-allowed"
						>
							<Wrench className="h-4 w-4" />
							Patch everything with a fix
						</button>
					)}
				</>
			) : (
				<div className="flex flex-1 flex-col items-center justify-center gap-1 py-4 text-center text-sm text-secondary-500 dark:text-white">
					<span>
						{incomplete ? "No CVEs found so far" : "No vulnerabilities found"}
					</span>
					{coverage && (
						<span data-testid="coverage-note" className="text-xs">
							{coverage}
						</span>
					)}
				</div>
			)}
		</div>
	);
};

const dayLabel = (date) =>
	new Date(date).toLocaleDateString("en-GB", {
		day: "numeric",
		month: "short",
		timeZone: "UTC",
	});

const pillBase =
	"text-xs font-medium px-2.5 py-1 min-h-[44px] sm:min-h-[26px] rounded-full transition-colors";
const pillActive =
	"bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-300";
const pillInactive =
	"bg-secondary-100 text-secondary-600 dark:bg-secondary-800 dark:text-secondary-300 hover:bg-secondary-200 dark:hover:bg-secondary-700";

export const RiskTrend = ({ trend, onViewAll, className = "" }) => {
	const { isDark, isGlass } = useTheme();
	const [view, setView] = useState("score");
	const seg = useGlassSegmented([view]);
	const points = trend || [];
	const text = isDark ? "#ffffff" : "#374151";
	const grid = chartGridColor(isDark, isGlass);

	const data = useMemo(() => {
		const labels = points.map((p) => dayLabel(p.date));
		const datasets =
			view === "score"
				? [
						{
							label: "Risk score",
							data: points.map((p) => p.score),
							borderColor: "#3B82F6",
							backgroundColor: "rgba(59, 130, 246, 0.08)",
							fill: true,
							tension: 0.3,
							pointRadius: 3,
							pointHoverRadius: 5,
						},
					]
				: [
						{
							label: "Critical",
							data: points.map((p) => p.critical),
							borderColor: severityMeta("critical").hex,
							backgroundColor: "rgba(239, 68, 68, 0.08)",
							fill: true,
							tension: 0.3,
							pointRadius: 3,
							pointHoverRadius: 5,
						},
						{
							label: "High",
							data: points.map((p) => p.high),
							borderColor: severityMeta("high").hex,
							backgroundColor: "rgba(249, 115, 22, 0.08)",
							fill: true,
							tension: 0.3,
							pointRadius: 3,
							pointHoverRadius: 5,
						},
					];
		return { labels, datasets: decorateLineDatasets(datasets) };
	}, [points, view]);

	const options = {
		responsive: true,
		maintainAspectRatio: false,
		interaction: { mode: "index", intersect: false },
		plugins: {
			legend: {
				display: view !== "score",
				position: "top",
				align: "end",
				labels: {
					color: text,
					font: { size: 11 },
					usePointStyle: true,
					pointStyle: "circle",
					padding: 12,
				},
			},
		},
		scales: {
			x: {
				ticks: {
					color: text,
					font: { size: 11 },
					maxRotation: 0,
					autoSkipPadding: 16,
				},
				grid: { color: grid },
			},
			y: {
				beginAtZero: true,
				...(view === "score" ? { max: 100 } : {}),
				ticks: { color: text, font: { size: 11 }, precision: 0 },
				grid: { color: grid },
			},
		},
	};

	return (
		<div className={`card p-4 w-full min-h-0 flex flex-col ${className}`}>
			<ChartCardHeader
				title={<span className="whitespace-nowrap">Risk trend</span>}
				link={
					onViewAll
						? { onClick: onViewAll, label: "View all hosts" }
						: undefined
				}
			>
				<div
					ref={seg.ref}
					className="flex gap-1 glass-segmented"
					data-tone="soft"
				>
					{seg.indicator}
					<button
						type="button"
						onClick={() => setView("score")}
						aria-pressed={view === "score"}
						className={`${pillBase} ${view === "score" ? pillActive : pillInactive}`}
					>
						Score
					</button>
					<button
						type="button"
						onClick={() => setView("severity")}
						aria-pressed={view === "severity"}
						className={`${pillBase} ${view === "severity" ? pillActive : pillInactive}`}
					>
						Critical, high
					</button>
				</div>
			</ChartCardHeader>
			{points.length > 1 ? (
				<div className="-mt-2 relative flex-1 min-h-[12rem] lg:min-h-0">
					<div className="absolute inset-0">
						<Line data={data} options={options} />
					</div>
				</div>
			) : (
				<div className="flex flex-1 items-center justify-center py-10 text-sm text-center text-secondary-500 dark:text-white">
					{points.length === 1
						? `Risk score ${points[0].score} today. The trend appears after scans on two different days.`
						: "The trend appears after scans on two different days."}
				</div>
			)}
		</div>
	);
};

const PACKAGE_ROWS = 8;
const PACKAGE_ROW = 30;

export const TopPackages = ({
	packages,
	incomplete = false,
	onPackage,
	onViewAll,
	coverage,
	className = "",
}) => {
	const areaRef = useRef(null);
	const fit = useFitRows(areaRef, {
		row: PACKAGE_ROW,
		rowSelector: "li",
		max: PACKAGE_ROWS,
		fallback: PACKAGE_ROWS,
		phone: 5,
		query: "(min-width: 1024px)",
	});
	const rows = (packages || []).slice(0, fit ?? 1);
	return (
		<div className={`card p-4 w-full min-h-0 flex flex-col ${className}`}>
			<ChartCardHeader
				title="Top vulnerable packages"
				link={
					onViewAll
						? { onClick: onViewAll, label: "View all packages" }
						: undefined
				}
			/>
			<div ref={areaRef} className="-mt-2 min-h-0 flex-1 lg:overflow-hidden">
				{rows.length === 0 ? (
					<div className="flex h-full flex-col items-center justify-center gap-1 py-4 text-center text-sm text-secondary-500 dark:text-white">
						<span>
							{incomplete ? "No CVEs found so far" : "No vulnerable packages"}
						</span>
						{coverage && (
							<span data-testid="coverage-note" className="text-xs">
								{coverage}
							</span>
						)}
					</div>
				) : (
					<ul>
						{rows.map((p) => (
							<li key={p.name} className="flex items-center lg:h-[30px]">
								<button
									type="button"
									onClick={() => onPackage?.(p)}
									aria-label={`${p.name}: ${atLeast(p.cves, p.counts_incomplete)} CVEs on ${p.hosts} hosts`}
									className="flex h-full min-h-[44px] w-full min-w-0 flex-1 items-center gap-2 rounded-md px-1.5 text-left text-sm lg:min-h-0 hover:bg-secondary-100 dark:hover:bg-white/10"
								>
									<span
										aria-hidden="true"
										className="h-2.5 w-2.5 flex-shrink-0 rounded-full"
										style={{
											backgroundColor: severityMeta(p.max_severity).hex,
										}}
									/>
									<span
										className="min-w-0 flex-1 truncate font-mono text-secondary-900 dark:text-white"
										title={p.name}
									>
										{p.name}
									</span>
									<span className="flex-shrink-0 whitespace-nowrap tabular-nums text-secondary-700 dark:text-white/80">
										{atLeast(p.cves, p.counts_incomplete)}{" "}
										{p.cves === 1 && !p.counts_incomplete ? "CVE" : "CVEs"}
									</span>
									<span className="flex flex-shrink-0 justify-end">
										<StatusBadge status={packageFixState(p)} />
									</span>
								</button>
								<LimitTip text={packageLimitText(p)} side="left" />
							</li>
						))}
					</ul>
				)}
			</div>
		</div>
	);
};

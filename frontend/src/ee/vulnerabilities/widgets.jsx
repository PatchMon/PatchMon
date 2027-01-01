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
import { useMemo, useState } from "react";
import { Doughnut, Line } from "react-chartjs-2";
import { decorateLineDatasets } from "../../components/charts/chartGradients";
import FitChart from "../../components/charts/FitChart";
import {
	chartGridColor,
	getDoughnutOptions,
} from "../../components/compliance/widgets/chartOptions";
import { useGlassSegmented } from "../../components/glass/useGlassSegmented";
import { ChartCardHeader } from "../../components/ui/CardLinkIcon";
import { useTheme } from "../../contexts/ThemeContext";
import { formatDateOnly } from "../../utils/api";
import { packageFixStates, severityMeta, statusMeta } from "./vulnUtils";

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
	{ key: "fixable", label: "Fix available", hex: "#10B981", filter: "fixable" },
	{
		key: "reboot",
		label: "Reboot to apply",
		hex: "#f97316",
		filter: "reboot_required",
	},
	{
		key: "not_offered",
		label: "Fix not in your repositories",
		hex: "#8B5CF6",
		filter: "not_offered",
	},
	{ key: "no_fix", label: "No fix yet", hex: "#EF4444", filter: "no_fix" },
	{
		key: "unconfirmed",
		label: "Awaiting distro fix",
		hex: "#94A3B8",
		filter: "unconfirmed",
	},
	{ key: "mitigated", label: "Mitigated", hex: "#3B82F6", filter: "mitigated" },
];

export const FixabilityDoughnut = ({ fixability, onSlice, coverage }) => {
	const { isDark } = useTheme();
	const values = FIXABILITY_SLICES.map((s) => Number(fixability?.[s.key]) || 0);
	const total = values.reduce((a, b) => a + b, 0);
	const data = {
		labels: FIXABILITY_SLICES.map((s) => s.label),
		datasets: [
			{
				data: values,
				backgroundColor: FIXABILITY_SLICES.map((s) => s.hex),
				borderWidth: 0,
			},
		],
	};
	const base = getDoughnutOptions(isDark, false);
	const options = {
		...base,
		layout: { padding: 4 },
		plugins: { ...base.plugins, legend: { display: false } },
		onClick: (_e, elements) => {
			if (elements.length > 0 && onSlice) {
				onSlice(FIXABILITY_SLICES[elements[0].index].filter);
			}
		},
		onHover: (event, elements) => {
			if (event.native?.target) {
				event.native.target.style.cursor =
					elements.length > 0 ? "pointer" : "default";
			}
		},
	};
	const unconfirmed = Number(fixability?.unconfirmed) || 0;
	const confirmed = total - unconfirmed;
	const fixablePct = confirmed
		? Math.round(((values[0] + values[1]) / confirmed) * 100)
		: 0;

	return (
		<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
			<ChartCardHeader
				title="Can it be fixed?"
				link={
					onSlice
						? { onClick: () => onSlice("all"), label: "View all CVEs" }
						: undefined
				}
			/>
			{total > 0 ? (
				<>
					<p className="text-sm text-secondary-600 dark:text-white/80 mb-2 flex-shrink-0">
						<span className="font-semibold text-success-600 dark:text-success-400">
							{fixablePct}%
						</span>{" "}
						of confirmed CVEs can be fixed today by patching or rebooting.
						{unconfirmed > 0 &&
							` ${unconfirmed.toLocaleString("en-GB")} more are awaiting a fix from the distribution.`}
					</p>
					<div className="flex flex-1 flex-col sm:flex-row lg:flex-col 2xl:flex-row items-center gap-4 min-h-0">
						<div className="relative w-40 h-40 flex-shrink-0">
							<div className="absolute inset-0">
								<FitChart
									chart={Doughnut}
									data={data}
									options={options}
									className="w-full h-full"
								/>
							</div>
						</div>
						<ul className="w-full space-y-1">
							{FIXABILITY_SLICES.map((sl, i) => (
								<li key={sl.key}>
									<button
										type="button"
										onClick={() => onSlice?.(sl.filter)}
										disabled={!onSlice || values[i] === 0}
										className="w-full flex items-center justify-between gap-3 rounded-md px-2 py-1.5 text-left min-h-[44px] sm:min-h-[32px] text-sm text-secondary-700 dark:text-white/90 enabled:hover:bg-secondary-100 dark:enabled:hover:bg-white/10 disabled:opacity-60"
										aria-label={`${sl.label}: ${values[i]}. View these CVEs`}
									>
										<span className="flex items-center gap-2">
											<span
												aria-hidden="true"
												className="h-2.5 w-2.5 rounded-full"
												style={{ backgroundColor: sl.hex }}
											/>
											{sl.label}
										</span>
										<span className="tabular-nums font-semibold text-secondary-900 dark:text-white">
											{values[i].toLocaleString("en-GB")}
										</span>
									</button>
								</li>
							))}
						</ul>
					</div>
				</>
			) : (
				<div className="flex flex-1 flex-col items-center justify-center gap-1 py-10 text-center text-sm text-secondary-500 dark:text-white">
					<span>No vulnerabilities found</span>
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

const pillBase =
	"text-xs font-medium px-2.5 py-1 min-h-[32px] rounded-full transition-colors";
const pillActive =
	"bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-300";
const pillInactive =
	"bg-secondary-100 text-secondary-600 dark:bg-secondary-800 dark:text-secondary-300 hover:bg-secondary-200 dark:hover:bg-secondary-700";

export const RiskTrend = ({ trend }) => {
	const { isDark, isGlass } = useTheme();
	const [view, setView] = useState("score");
	const seg = useGlassSegmented([view]);
	const points = trend || [];
	const text = isDark ? "#ffffff" : "#374151";
	const grid = chartGridColor(isDark, isGlass);

	const data = useMemo(() => {
		const labels = points.map((p) => formatDateOnly(p.date));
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
			x: { ticks: { color: text, font: { size: 11 } }, grid: { color: grid } },
			y: {
				beginAtZero: true,
				...(view === "score" ? { max: 100 } : {}),
				ticks: { color: text, font: { size: 11 }, precision: 0 },
				grid: { color: grid },
			},
		},
	};

	return (
		<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
			<ChartCardHeader title="Risk trend">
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
						Critical and high
					</button>
				</div>
			</ChartCardHeader>
			{points.length > 1 ? (
				<div className="relative flex-1 min-h-[12rem]">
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

export const TopPackages = ({ packages, onPackage, onViewAll, coverage }) => {
	const rows = (packages || []).slice(0, 8);
	const max = Math.max(1, ...rows.map((p) => Number(p.cves) || 0));
	return (
		<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
			<ChartCardHeader
				title="Top vulnerable packages"
				link={
					onViewAll
						? { onClick: onViewAll, label: "View all packages" }
						: undefined
				}
			/>
			{rows.length === 0 ? (
				<div className="flex flex-1 flex-col items-center justify-center gap-1 py-10 text-center text-sm text-secondary-500 dark:text-white">
					<span>No vulnerable packages</span>
					{coverage && (
						<span data-testid="coverage-note" className="text-xs">
							{coverage}
						</span>
					)}
				</div>
			) : (
				<ul className="space-y-2 max-h-80 overflow-y-auto pr-1">
					{rows.map((p) => {
						const sev = severityMeta(p.max_severity);
						const width = Math.max(6, Math.round(((p.cves || 0) / max) * 100));
						return (
							<li key={p.name}>
								<button
									type="button"
									onClick={() => onPackage?.(p)}
									className="relative w-full overflow-hidden rounded-md bg-secondary-100 dark:bg-white/5 text-left min-h-[44px] sm:min-h-[40px] hover:ring-2 hover:ring-primary-500 transition-shadow"
									aria-label={`${p.name}: ${p.cves} CVEs on ${p.hosts} hosts`}
								>
									<span
										aria-hidden="true"
										className="absolute inset-y-0 left-0 rounded-md"
										style={{
											width: `${width}%`,
											backgroundColor: sev.hex,
											opacity: 0.22,
										}}
									/>
									<span
										aria-hidden="true"
										className="absolute inset-y-0 left-0 w-1 rounded-l-md"
										style={{ backgroundColor: sev.hex }}
									/>
									<span className="relative flex items-center justify-between gap-3 px-3 py-2">
										<span className="min-w-0 font-mono text-sm text-secondary-900 dark:text-white [overflow-wrap:anywhere]">
											{p.name}
										</span>
										<span className="flex flex-shrink-0 items-center gap-2 text-xs text-secondary-700 dark:text-white/80">
											<span className="tabular-nums font-semibold text-secondary-900 dark:text-white">
												{p.cves}
											</span>
											CVEs
											<span className="hidden sm:inline">
												· {p.hosts} {p.hosts === 1 ? "host" : "hosts"}
											</span>
											{packageFixStates(p)
												.slice(0, 1)
												.map(({ status }) => (
													<span
														key={status}
														className={`${statusMeta(status).badge} hidden md:inline-flex`}
													>
														{statusMeta(status).label}
													</span>
												))}
										</span>
									</span>
								</button>
							</li>
						);
					})}
				</ul>
			)}
		</div>
	);
};

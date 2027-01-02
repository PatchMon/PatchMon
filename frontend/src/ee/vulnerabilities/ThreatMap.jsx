import { useMemo, useRef } from "react";
import { ChartCardHeader } from "../../components/ui/CardLinkIcon";
import InfoTooltip from "../../components/ui/InfoTooltip";
import TableShell from "../../components/ui/TableShell";
import { useFitRows } from "../../hooks/useFitRows";
import { LimitTip } from "./limitTips";
import {
	atLeast,
	heatIntensity,
	hexToRgba,
	hostLimitText,
	riskMeta,
	SEVERITIES,
	SEVERITY_META,
} from "./vulnUtils";

const UNMEASURED_ROWS = 12;
const PHONE_ROWS = 8;
const ROW = 32;
const HEAD = 20;
const KEV_HEX = "#991b1b";

export const THREAT_COLUMNS = [
	...SEVERITIES.map((s) => ({
		key: s,
		label: SEVERITY_META[s].label,
		short: SEVERITY_META[s].label.slice(0, 4),
		hex: SEVERITY_META[s].hex,
	})),
	{ key: "unknown", label: "Unknown", short: "Unk", hex: "#64748B" },
	{ key: "kev", label: "Known exploited", short: "KEV", hex: KEV_HEX },
];

export const sortThreatRows = (rows) =>
	[...(rows || [])].sort(
		(a, b) =>
			(Number(b.risk) || 0) - (Number(a.risk) || 0) ||
			(b.kev || 0) - (a.kev || 0) ||
			(b.critical || 0) - (a.critical || 0) ||
			String(a.hostname || "").localeCompare(String(b.hostname || "")),
	);

const CELL =
	"flex items-center justify-center rounded-md h-11 sm:h-7 w-full text-xs sm:text-sm tabular-nums font-medium";
const EMPTY_CELL =
	"bg-secondary-100 text-secondary-400 dark:bg-white/5 dark:text-white/30";

const HeatCell = ({ count, more, max, hex, label, onClick, darkText }) => {
	const n = Number(count) || 0;
	if (n <= 0) {
		return (
			<td className="p-0.5">
				<span className={`${CELL} ${EMPTY_CELL}`} title={label}>
					{atLeast(0, more)}
				</span>
			</td>
		);
	}
	const intensity = heatIntensity(n, max);
	const strong = intensity >= 0.55;
	return (
		<td className="p-0.5">
			<button
				type="button"
				onClick={onClick}
				disabled={!onClick}
				aria-label={label}
				title={label}
				className={`${CELL} ${strong ? "" : "text-secondary-900 dark:text-white"} enabled:hover:ring-2 enabled:hover:ring-primary-500 focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-500 transition-shadow`}
				style={{
					backgroundColor: hexToRgba(hex, intensity),
					color: strong ? (darkText ? "#111827" : "#ffffff") : undefined,
				}}
			>
				{atLeast(n, more)}
			</button>
		</td>
	);
};

const ThreatMap = ({ rows, onCell, onHost, onViewAll, className = "" }) => {
	const areaRef = useRef(null);
	const fit = useFitRows(areaRef, {
		row: ROW,
		head: HEAD,
		rowSelector: "tbody > tr",
		headSelector: "thead",
		fallback: UNMEASURED_ROWS,
		phone: PHONE_ROWS,
		query: "(min-width: 1024px)",
	});
	const sorted = useMemo(() => sortThreatRows(rows), [rows]);
	const columns = useMemo(
		() =>
			THREAT_COLUMNS.filter(
				(c) => c.key !== "unknown" || sorted.some((r) => Number(r.unknown) > 0),
			),
		[sorted],
	);
	const max = useMemo(() => {
		const m = {};
		for (const c of columns) {
			m[c.key] = Math.max(0, ...sorted.map((r) => Number(r[c.key]) || 0));
		}
		return m;
	}, [sorted, columns]);
	const visible = sorted.slice(0, fit ?? 1);

	return (
		<div className={`card p-4 w-full min-h-0 flex flex-col ${className}`}>
			<ChartCardHeader
				title={
					<span className="flex items-center gap-1.5">
						Threat map: hosts by risk
						<InfoTooltip
							label="About the threat map"
							content="Darker cells hold more CVEs. Risk runs from 0 to 100 and weighs known exploitation, EPSS and exposure."
						/>
					</span>
				}
				link={
					onViewAll
						? { onClick: onViewAll, label: "View all hosts" }
						: undefined
				}
			/>
			<div ref={areaRef} className="-mt-2 min-h-0 flex-1 lg:overflow-hidden">
				{sorted.length === 0 ? (
					<div className="flex h-full items-center justify-center py-10 text-sm text-secondary-500 dark:text-white">
						No scanned hosts yet
					</div>
				) : (
					<TableShell unbounded>
						<table
							className="w-full table-fixed"
							aria-label="Vulnerabilities by host and severity"
						>
							<colgroup>
								<col className="w-[34%] sm:w-[30%]" />
								{columns.map((c) => (
									<col key={c.key} />
								))}
								<col />
							</colgroup>
							<thead>
								<tr>
									<th className="px-1 pb-1 text-left text-xs font-medium text-secondary-500 dark:text-white">
										Host
									</th>
									{columns.map((c) => (
										<th
											key={c.key}
											className="px-0.5 pb-1 text-left text-xs font-medium text-secondary-500 dark:text-white"
											title={c.label}
										>
											<span className="block text-center">
												<span className="sm:hidden">{c.short}</span>
												<span className="hidden sm:inline">
													{c.key === "kev" ? "KEV" : c.label}
												</span>
											</span>
										</th>
									))}
									<th className="px-0.5 pb-1 text-left text-xs font-medium text-secondary-500 dark:text-white">
										<span className="block text-center">Risk</span>
									</th>
								</tr>
							</thead>
							<tbody>
								{visible.map((r) => {
									const risk = Math.round(Number(r.risk) || 0);
									const rm = riskMeta(risk);
									const name = r.hostname || r.host_id;
									const limit = hostLimitText(r);
									return (
										<tr key={r.host_id}>
											<th scope="row" className="px-1 text-left font-normal">
												<span className="flex items-center">
													<button
														type="button"
														onClick={() => onHost?.(r)}
														title={name}
														className="min-w-0 text-left text-xs sm:text-sm font-mono text-secondary-900 dark:text-white hover:text-primary-700 dark:hover:text-primary-300 hover:underline block truncate min-h-[44px] sm:min-h-0"
													>
														{name}
													</button>
													<LimitTip text={limit} side="right" />
												</span>
											</th>
											{columns.map((c) => (
												<HeatCell
													key={c.key}
													count={r[c.key]}
													more={r.counts_incomplete}
													max={max[c.key]}
													hex={c.hex}
													darkText={c.key === "medium"}
													label={`${name}: ${atLeast(r[c.key], r.counts_incomplete)} ${c.key === "kev" ? "known exploited" : c.label.toLowerCase()} CVEs${limit ? `. ${limit}` : ""}`}
													onClick={onCell ? () => onCell(r, c.key) : undefined}
												/>
											))}
											<td className="p-0.5">
												<span
													className={`${CELL} font-semibold ${risk >= 40 ? "" : "text-secondary-900 dark:text-white"}`}
													style={{
														backgroundColor: hexToRgba(
															rm.hex,
															0.15 + (Math.min(risk, 100) / 100) * 0.75,
														),
														color: risk >= 40 ? "#ffffff" : undefined,
													}}
													title={`Risk ${risk} of 100 (${rm.label})`}
												>
													{risk}
												</span>
											</td>
										</tr>
									);
								})}
							</tbody>
						</table>
					</TableShell>
				)}
			</div>
		</div>
	);
};

export default ThreatMap;

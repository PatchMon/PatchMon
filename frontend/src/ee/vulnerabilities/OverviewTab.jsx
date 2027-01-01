import { CheckCircle } from "lucide-react";
import { useMemo, useRef, useState } from "react";
import { ChartCardHeader } from "../../components/ui/CardLinkIcon";
import LoadingBlock from "../../components/ui/LoadingBlock";
import { useFitRows } from "../../hooks/useFitRows";
import { checkedHostsPhrase, vulnCoverage } from "../../utils/securityCoverage";
import ActionButton from "./ActionButton";
import ActionPanel from "./ActionPanel";
import { actionRows, hostsLabel } from "./actionRows";
import { ErrorPanel, SeverityBadge } from "./shared";
import ThreatMap from "./ThreatMap";
import { useVulnCoverage } from "./useVulnCoverage";
import { nothingFoundText } from "./vulnUtils";
import { FixabilityDoughnut, RiskTrend, TopPackages } from "./widgets";

export const BOARD_QUERY = "(min-width: 1024px)";
const MAX_ACTIONS = 7;
const ACTION_ROW = 41;

const lineOf = (row, showHosts) =>
	[
		row.cves
			? `${row.cves.toLocaleString("en-GB")} ${row.cves === 1 ? "CVE" : "CVEs"}`
			: null,
		showHosts ? hostsLabel(row.hosts) : null,
	]
		.filter(Boolean)
		.join(", ");

export const WhatToDoNext = ({
	rows,
	isLoading,
	error,
	onRetry,
	todo,
	onOpen,
	onViewAll,
	linkTo,
	title = "What to do next",
	showHosts = true,
	emptyText = "Nothing to do right now. Keep agents reporting and scans running so new CVEs are caught the day they are published.",
	known = true,
	className = "",
}) => {
	const areaRef = useRef(null);
	const fit = useFitRows(areaRef, {
		row: ACTION_ROW,
		rowSelector: "li",
		max: MAX_ACTIONS,
		fallback: MAX_ACTIONS,
		phone: MAX_ACTIONS,
		query: BOARD_QUERY,
	});
	const coverage = useVulnCoverage();

	return (
		<section
			aria-labelledby="vuln-next-heading"
			className={`card p-4 w-full min-h-0 flex flex-col ${className}`}
		>
			<ChartCardHeader
				title={<span id="vuln-next-heading">{title}</span>}
				link={
					rows?.length
						? {
								...(linkTo ? { to: linkTo } : { onClick: onViewAll }),
								label: `View all ${rows.length} actions`,
							}
						: undefined
				}
			/>
			<div ref={areaRef} className="-mt-2 min-h-0 flex-1 lg:overflow-hidden">
				{error && !rows?.length ? (
					<ErrorPanel
						error={error}
						onRetry={onRetry}
						title="Could not load the action plan"
					/>
				) : isLoading || !rows ? (
					<LoadingBlock className="h-40" />
				) : rows.length === 0 ? (
					<div
						className={`flex items-center gap-3 rounded-lg border p-4 ${
							known
								? "bg-success-50 dark:bg-success-900/20 border-success-200 dark:border-success-700 text-success-800 dark:text-success-200"
								: "border-secondary-200 dark:border-secondary-600 text-secondary-600 dark:text-white/80"
						}`}
					>
						{known && (
							<CheckCircle className="h-6 w-6 flex-shrink-0 text-success-600 dark:text-success-400" />
						)}
						<div className="text-sm">
							<p>{emptyText}</p>
							{showHosts && coverage && (
								<p data-testid="coverage-note" className="mt-1 text-xs">
									{coverage}
								</p>
							)}
						</div>
					</div>
				) : (
					<ul className="divide-y divide-secondary-200 dark:divide-secondary-600">
						{rows.slice(0, fit ?? 1).map((row) => (
							<li
								key={row.id}
								className="flex min-h-[3.5rem] items-center gap-2.5 lg:h-10 lg:min-h-0"
							>
								<span className="w-16 flex-shrink-0">
									<SeverityBadge severity={row.severity} />
								</span>
								<button
									type="button"
									onClick={() => onOpen(row.id)}
									aria-haspopup="dialog"
									title={[row.title, lineOf(row, showHosts)]
										.filter(Boolean)
										.join(": ")}
									className="min-w-0 flex-1 truncate text-left text-sm text-secondary-900 dark:text-white hover:underline min-h-[44px] lg:min-h-0"
								>
									<span className="font-medium">{row.title}</span>
									<span className="text-secondary-500 dark:text-white/70">
										{" "}
										{lineOf(row, showHosts)}
									</span>
								</button>
								<ActionButton
									row={row}
									actions={todo}
									onOpen={(r) => onOpen(r.id)}
								/>
							</li>
						))}
					</ul>
				)}
			</div>
		</section>
	);
};

const OverviewTab = ({
	summary,
	actions,
	actionsLoading,
	actionsError,
	refetchActions,
	todo,
	goTo,
}) => {
	const { scanned, total } = vulnCoverage(summary?.totals);
	const checked = checkedHostsPhrase(scanned, total);
	const [openId, setOpenId] = useState(null);
	const rows = useMemo(() => actions && actionRows(actions), [actions]);
	const openRow = rows?.find((r) => r.id === openId);
	const patchable = (rows ?? []).filter((r) => r.canPatch);

	return (
		<>
			<div className="grid min-h-0 flex-1 grid-cols-1 gap-3 md:grid-cols-2 lg:grid-cols-12 lg:[grid-template-rows:clamp(14rem,35%,22rem)_minmax(0,1fr)]">
				<WhatToDoNext
					rows={rows}
					isLoading={actionsLoading}
					error={actionsError}
					onRetry={refetchActions}
					todo={todo}
					onOpen={setOpenId}
					onViewAll={() => goTo("actions")}
					{...(summary?.counts_incomplete && {
						emptyText: nothingFoundText(),
						known: false,
					})}
					className="md:col-span-2 lg:col-span-5 lg:col-start-8 lg:row-start-2"
				/>
				<RiskTrend
					trend={summary?.risk?.trend}
					onViewAll={() => goTo("hosts")}
					className="lg:col-span-4 lg:col-start-1 lg:row-start-1"
				/>
				<FixabilityDoughnut
					incomplete={Boolean(summary?.counts_incomplete)}
					coverage={checked}
					fixability={summary?.fixability}
					onSlice={(filter) => goTo("cves", { status: filter })}
					onPatchAll={
						todo.canPatch && patchable.length > 0
							? () => todo.patch(patchable)
							: undefined
					}
					patching={todo.patching}
					className="lg:col-span-4 lg:col-start-5 lg:row-start-1"
				/>
				<TopPackages
					incomplete={Boolean(summary?.counts_incomplete)}
					coverage={checked}
					packages={summary?.top_packages}
					onPackage={(p) => goTo("cves", { package: p.name })}
					onViewAll={() => goTo("packages")}
					className="lg:col-span-4 lg:col-start-9 lg:row-start-1"
				/>
				<ThreatMap
					rows={summary?.severity_by_host}
					onCell={(row, key) =>
						goTo(
							"cves",
							key === "kev"
								? { host_id: row.host_id, kev: "1" }
								: { host_id: row.host_id, severity: key },
						)
					}
					onHost={(row) => goTo("cves", { host_id: row.host_id })}
					onViewAll={() => goTo("hosts")}
					className="lg:col-span-7 lg:col-start-1 lg:row-start-2"
				/>
			</div>
			{openRow && (
				<ActionPanel
					row={openRow}
					onClose={() => setOpenId(null)}
					canPatch={todo.canPatch}
					canReboot={todo.canReboot}
					patching={todo.patching}
					onPatch={(r) => {
						setOpenId(null);
						todo.patch([r]);
					}}
					onReboot={(r) => {
						setOpenId(null);
						todo.reboot(r);
					}}
					onOpenCve={(id) => goTo("cves", { cve: id })}
					onViewCves={(name) => goTo("cves", { package: name })}
				/>
			)}
		</>
	);
};

export default OverviewTab;

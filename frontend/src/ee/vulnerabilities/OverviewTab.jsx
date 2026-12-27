import { CheckCircle, ListTodo } from "lucide-react";
import { useMemo } from "react";
import { ChartCardHeader } from "../../components/ui/CardLinkIcon";
import LoadingBlock from "../../components/ui/LoadingBlock";
import { checkedHostsPhrase, vulnCoverage } from "../../utils/securityCoverage";
import ActionCard from "./ActionCard";
import { ErrorPanel } from "./shared";
import ThreatMap from "./ThreatMap";
import { useVulnCoverage } from "./useVulnCoverage";
import { pct, planImpact, sortActions } from "./vulnUtils";
import { FixabilityDoughnut, RiskTrend, TopPackages } from "./widgets";

const TOP_ACTIONS = 5;

export const WhatToDoNext = ({
	actions,
	isLoading,
	error,
	onRetry,
	totals,
	canManage,
	onPatch,
	onViewAll,
	onViewCve,
}) => {
	const top = useMemo(
		() => sortActions(actions).slice(0, TOP_ACTIONS),
		[actions],
	);
	const impact = planImpact(top);
	const coverage = useVulnCoverage();
	const share =
		impact.cves <= (totals?.cves || 0) ? pct(impact.cves, totals?.cves) : 0;

	return (
		<section
			aria-labelledby="vuln-next-heading"
			className="card p-4 sm:p-6 w-full"
		>
			<ChartCardHeader
				title={
					<span id="vuln-next-heading" className="flex items-center gap-2">
						<ListTodo className="h-5 w-5 text-primary-600 dark:text-primary-400" />
						What to do next
					</span>
				}
				link={
					onViewAll && (actions?.length || 0) > 0
						? {
								onClick: onViewAll,
								label: `View all ${actions.length} actions`,
							}
						: undefined
				}
			/>
			{isLoading ? (
				<LoadingBlock className="h-40" />
			) : error && !actions ? (
				<ErrorPanel
					error={error}
					onRetry={onRetry}
					title="Could not load the action plan"
				/>
			) : top.length === 0 ? (
				<div className="flex items-center gap-3 rounded-lg bg-success-50 dark:bg-success-900/20 border border-success-200 dark:border-success-700 p-4">
					<CheckCircle className="h-6 w-6 flex-shrink-0 text-success-600 dark:text-success-400" />
					<div className="text-sm text-success-800 dark:text-success-200">
						<p>
							Nothing to do right now. Keep agents reporting and scans running
							so new CVEs are caught the day they are published.
						</p>
						{coverage && (
							<p data-testid="coverage-note" className="mt-1 text-xs">
								{coverage}
							</p>
						)}
					</div>
				</div>
			) : (
				<>
					<p className="text-sm text-secondary-600 dark:text-white/80 mb-4">
						{top.length === 1
							? "This action fixes"
							: `These ${top.length} actions fix`}{" "}
						<strong className="text-secondary-900 dark:text-white">
							{impact.cves.toLocaleString("en-GB")} CVEs
						</strong>
						{share > 0 ? ` (${share}% of all open CVEs)` : ""}
						{impact.kernel > 0
							? `, ${impact.kernel.toLocaleString("en-GB")} of them through the kernel upgrade`
							: ""}
						{impact.kev > 0 && (
							<>
								, including{" "}
								<strong className="text-danger-700 dark:text-danger-300">
									{impact.kev} known exploited
								</strong>
							</>
						)}
						, across {impact.hosts} {impact.hosts === 1 ? "host" : "hosts"}.
					</p>
					<ol className="divide-y divide-secondary-200 dark:divide-secondary-600">
						{top.map((a, i) => (
							<ActionCard
								key={a.id || `${a.kind}-${i}`}
								action={a}
								rank={i + 1}
								canManage={canManage}
								onPatch={onPatch}
								onViewCves={onViewCve}
							/>
						))}
					</ol>
				</>
			)}
		</section>
	);
};

const OverviewTab = ({
	summary,
	actions,
	actionsLoading,
	actionsError,
	refetchActions,
	canManage,
	onPatch,
	goTo,
}) => {
	const { scanned, total } = vulnCoverage(summary?.totals);
	const checked = checkedHostsPhrase(scanned, total);
	return (
		<div className="flex flex-col gap-4 sm:gap-6">
			<WhatToDoNext
				actions={actions}
				isLoading={actionsLoading}
				error={actionsError}
				onRetry={refetchActions}
				totals={summary?.totals}
				canManage={canManage}
				onPatch={onPatch}
				onViewAll={() => goTo("actions")}
				onViewCve={(id) => goTo("cves", { cve: id })}
			/>
			<div className="grid grid-cols-1 lg:grid-cols-3 gap-4 sm:gap-6 motion-stagger">
				<div className="lg:col-span-2">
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
					/>
				</div>
				<FixabilityDoughnut
					coverage={checked}
					fixability={summary?.fixability}
					onSlice={(filter) => goTo("cves", { status: filter })}
				/>
				<div className="lg:col-span-2">
					<RiskTrend trend={summary?.risk?.trend} />
				</div>
				<TopPackages
					coverage={checked}
					packages={summary?.top_packages}
					onPackage={(p) => goTo("cves", { search: p.name })}
					onViewAll={() => goTo("packages")}
				/>
			</div>
		</div>
	);
};

export default OverviewTab;

import { useQuery } from "@tanstack/react-query";
import { History, ScanSearch } from "lucide-react";
import { Link } from "react-router-dom";
import LoadingBlock from "../../components/ui/LoadingBlock";
import TableShell from "../../components/ui/TableShell";
import { useInWorkspace } from "../msp/workspaces/useInWorkspace";
import {
	EmptyState,
	ErrorPanel,
	RelativeTime,
	TABLE_CLASS,
	TBODY_CLASS,
	TD_CLASS,
	TH_CLASS,
	THEAD_CLASS,
} from "./shared";
import { vulnAPI, vulnKeys } from "./vulnApi";
import {
	foundNothingKnown,
	isScanActive,
	pct,
	scanErrorText,
	scanStatusBadge,
} from "./vulnUtils";

const duration = (s) => {
	if (!s.started_at || !s.finished_at) return null;
	const ms = new Date(s.finished_at) - new Date(s.started_at);
	if (!Number.isFinite(ms) || ms < 0) return null;
	if (ms < 1000) return "<1s";
	const sec = Math.round(ms / 1000);
	return sec < 60 ? `${sec}s` : `${Math.floor(sec / 60)}m ${sec % 60}s`;
};

const cacheText = (s) => {
	const sent = Number(s.items_sent) || 0;
	const hits = Number(s.cache_hits) || 0;
	const total = Number(s.items_total) || sent + hits;
	if (!total) return "-";
	return `${hits.toLocaleString("en-GB")} (${pct(hits, total)}%)`;
};

const TRIGGER_LABELS = {
	manual: "Manual",
	schedule: "Daily",
	scheduled: "Daily",
	agent: "Agent",
	report: "Agent report",
	feed: "CVE update",
};

const triggerLabel = (t) => TRIGGER_LABELS[t] || t || "-";

const ScanNowButton = ({ onScan, scanning }) => (
	<button
		type="button"
		onClick={() => onScan({ all: true })}
		disabled={scanning}
		className="btn-primary flex items-center gap-2 mx-auto min-h-[44px] sm:min-h-[36px] disabled:opacity-50 disabled:cursor-not-allowed"
	>
		<ScanSearch className="h-4 w-4" />
		Scan all hosts now
	</button>
);

const cvesFound = (s) =>
	foundNothingKnown(s) && !isScanActive(s) ? "-" : (s.cves_found ?? "-");

const ScansTab = ({ canManage, readOnly, onScan, scanning }) => {
	const provider = useInWorkspace();
	const { data, isLoading, error, refetch } = useQuery({
		queryKey: vulnKeys.scans,
		queryFn: vulnAPI.getScans,
		refetchInterval: (query) =>
			(query.state.data || []).some(isScanActive) ? 5000 : false,
	});
	const rows = data || [];

	if (isLoading) return <LoadingBlock />;
	if (error && !data) return <ErrorPanel error={error} onRetry={refetch} />;

	if (rows.length === 0) {
		return (
			<div className="card">
				<EmptyState
					icon={History}
					title="No scans yet"
					action={
						canManage ? (
							<ScanNowButton onScan={onScan} scanning={scanning} />
						) : null
					}
				>
					Agents collect an inventory once a day. Run the first scan now to see
					results straight away.
					{!canManage &&
						(readOnly
							? " Your licence for vulnerability scanning is read-only, so new scans cannot start."
							: " Ask an administrator to start one.")}
				</EmptyState>
			</div>
		);
	}

	return (
		<div className="card p-4 sm:p-6 flex flex-col gap-4">
			<p className="text-sm text-secondary-600 dark:text-white/80">
				Each scan sends only packages that were not matched in the last 24
				hours. Cache hits are answered from the stored results.
			</p>
			<TableShell className="hidden md:block">
				<table className={TABLE_CLASS}>
					<thead className={THEAD_CLASS}>
						<tr>
							<th className={TH_CLASS}>Host</th>
							<th className={TH_CLASS}>Started</th>
							<th className={TH_CLASS}>Duration</th>
							<th className={TH_CLASS}>Status</th>
							<th className={TH_CLASS}>Trigger</th>
							<th className={TH_CLASS}>Items looked up</th>
							<th className={TH_CLASS}>Cache hits</th>
							<th className={TH_CLASS}>CVEs found</th>
							<th className={TH_CLASS}>Note</th>
						</tr>
					</thead>
					<tbody className={TBODY_CLASS}>
						{rows.map((s) => {
							const st = scanStatusBadge(s.status);
							return (
								<tr key={s.id} className="row-hover">
									<td className={`${TD_CLASS} whitespace-nowrap`}>
										<Link
											to={`/hosts/${s.host_id}?tab=vulnerabilities`}
											className="font-mono text-primary-700 dark:text-primary-300 hover:underline"
										>
											{s.hostname || s.host_id}
										</Link>
									</td>
									<td className={`${TD_CLASS} whitespace-nowrap`}>
										<RelativeTime value={s.started_at} fallback="-" />
									</td>
									<td className={`${TD_CLASS} tabular-nums`}>
										{duration(s) || "-"}
									</td>
									<td className={TD_CLASS}>
										<span className={st.badge}>{st.label}</span>
									</td>
									<td className={TD_CLASS}>{triggerLabel(s.trigger)}</td>
									<td className={`${TD_CLASS} tabular-nums`}>
										{(Number(s.items_sent) || 0).toLocaleString("en-GB")}
										{s.items_total ? (
											<span className="text-secondary-500 dark:text-white/60">
												{" "}
												of {Number(s.items_total).toLocaleString("en-GB")}
											</span>
										) : null}
										{Number(s.items_unanswered) > 0 ? (
											<span className="block text-xs text-warning-700 dark:text-warning-300">
												{Number(s.items_unanswered).toLocaleString("en-GB")}{" "}
												unanswered
											</span>
										) : null}
									</td>
									<td className={`${TD_CLASS} tabular-nums`}>{cacheText(s)}</td>
									<td className={`${TD_CLASS} tabular-nums`}>{cvesFound(s)}</td>
									<td
										className={`${TD_CLASS} text-xs text-warning-700 dark:text-warning-300 [overflow-wrap:anywhere] max-w-xs`}
									>
										{scanErrorText(s, { provider, canScan: canManage })}
									</td>
								</tr>
							);
						})}
					</tbody>
				</table>
			</TableShell>
			<ul className="md:hidden space-y-3" data-glass-table>
				{rows.map((s) => {
					const st = scanStatusBadge(s.status);
					return (
						<li key={s.id} className="card p-4 space-y-2">
							<div className="flex items-center justify-between gap-2">
								<Link
									to={`/hosts/${s.host_id}?tab=vulnerabilities`}
									className="font-mono text-base font-semibold text-primary-700 dark:text-primary-300 min-h-[44px] flex items-center"
								>
									{s.hostname || s.host_id}
								</Link>
								<span className={st.badge}>{st.label}</span>
							</div>
							<p className="text-sm text-secondary-600 dark:text-white/80">
								<RelativeTime value={s.started_at} fallback="-" />
								{duration(s) ? `, took ${duration(s)}` : ""}
							</p>
							<div className="pt-2 border-t border-secondary-200 dark:border-secondary-600 grid grid-cols-3 gap-2 text-xs text-secondary-600 dark:text-white/80">
								<span>{Number(s.items_sent) || 0} looked up</span>
								<span>{cacheText(s)} cached</span>
								<span>{cvesFound(s)} CVEs</span>
							</div>
							{scanErrorText(s, { provider, canScan: canManage }) && (
								<p className="text-xs text-warning-700 dark:text-warning-300 [overflow-wrap:anywhere]">
									{scanErrorText(s, { provider, canScan: canManage })}
								</p>
							)}
						</li>
					);
				})}
			</ul>
		</div>
	);
};

export default ScansTab;

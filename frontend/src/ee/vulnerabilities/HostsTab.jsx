import { useQuery } from "@tanstack/react-query";
import {
	CheckSquare,
	RotateCcw,
	ScanSearch,
	Search,
	Server,
	Square,
} from "lucide-react";
import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import BulkActionBar from "../../components/BulkActionBar";
import LicenceLimitLink from "../../components/licence/LicenceLimitLink";
import LoadingBlock from "../../components/ui/LoadingBlock";
import MobileSelectAll from "../../components/ui/MobileSelectAll";
import TableShell from "../../components/ui/TableShell";
import { clientVulnHosts } from "../msp/client/vulnScope";
import { useClientMode } from "../msp/useClientMode";
import { useWorkspacesOn } from "../msp/workspaces/useWorkspacesOn";
import {
	EmptyState,
	ErrorPanel,
	RelativeTime,
	RiskMeter,
	SearchBox,
	TABLE_CLASS,
	TBODY_CLASS,
	TD_CLASS,
	TH_CLASS,
	THEAD_CLASS,
	useUrlSearch,
} from "./shared";
import { SortTh, useSortable } from "./sortable";
import { limitReasonText, vulnAPI, vulnKeys } from "./vulnApi";
import {
	cveLimitText,
	incompleteLabel,
	notCheckedText,
	resultsFromText,
	showsIncomplete,
} from "./vulnUtils";

const ACCESSORS = {
	hostname: (h) => h.hostname,
	risk: (h) => Number(h.risk) || 0,
	critical: (h) => Number(h.critical) || 0,
	high: (h) => Number(h.high) || 0,
	kev: (h) => Number(h.kev) || 0,
	fixable: (h) => Number(h.fixable) || 0,
	exposed: (h) => (h.exposed ? 1 : 0),
	findings: (h) => Number(h.findings) || 0,
	last_scan: (h) => (h.last_scan_at ? new Date(h.last_scan_at).getTime() : 0),
};

const known = (h, value) =>
	h.scanned === false || (h.not_checked && !value) ? null : value;

const unscannedLabel = (h) => {
	if (h.not_checked) return notCheckedText(h);
	return h.limit_reason === "host_limit"
		? "Not scanned: host limit"
		: "Not scanned";
};

const IncompleteBadge = ({ host }) =>
	showsIncomplete(host) ? (
		<span
			className="badge-warning whitespace-nowrap"
			title={[
				resultsFromText(host),
				"The last scan brought no complete result. Open the host to see why.",
			]
				.filter(Boolean)
				.join(". ")}
		>
			{incompleteLabel(host)}
		</span>
	) : null;

export const ExposedBadge = ({ exposed }) =>
	exposed ? (
		<span
			className="badge-warning whitespace-nowrap"
			title="A vulnerable package owns a port that other machines can reach"
		>
			Exposed
		</span>
	) : (
		<span className="text-secondary-400 dark:text-white/40">
			{exposed === null ? "-" : "No"}
		</span>
	);

export const FirewallBadge = ({ firewall }) => {
	if (!firewall) return <span className="badge-secondary">Unknown</span>;
	if (firewall.active)
		return (
			<span className="badge-success whitespace-nowrap">
				{firewall.backend || "On"}
			</span>
		);
	if (!firewall.backend || firewall.backend === "none")
		return <span className="badge-danger whitespace-nowrap">None</span>;
	return (
		<span className="badge-danger whitespace-nowrap">
			{firewall.backend} off
		</span>
	);
};

const Count = ({ value, tone }) => (
	<span
		className={`tabular-nums ${Number(value) > 0 ? `font-semibold ${tone}` : "text-secondary-400 dark:text-white/40"}`}
	>
		{value === null ? "-" : Number(value) || 0}
	</span>
);

const HostsTab = ({ canManage, onScan, scanning, onViewHostCves }) => {
	const workspacesOn = useWorkspacesOn();
	const [search, setSearch, urlSearch] = useUrlSearch("q");
	const [selected, setSelected] = useState([]);
	const q = urlSearch.toLowerCase();
	const clientMode = useClientMode();
	const { data, isLoading, error, refetch } = useQuery({
		queryKey: vulnKeys.hosts,
		queryFn: vulnAPI.getHosts,
		select: clientMode ? clientVulnHosts : undefined,
	});
	const filtered = useMemo(
		() =>
			(data || []).filter(
				(h) =>
					!q ||
					String(h.hostname || "")
						.toLowerCase()
						.includes(q) ||
					String(h.os || "")
						.toLowerCase()
						.includes(q),
			),
		[data, q],
	);
	const sort = useSortable(filtered, ACCESSORS, "risk");
	const visibleSelected = selected.filter((id) =>
		filtered.some((h) => h.host_id === id),
	);
	const allSelected =
		filtered.length > 0 && filtered.every((h) => selected.includes(h.host_id));
	const toggle = (id) =>
		setSelected((s) =>
			s.includes(id) ? s.filter((x) => x !== id) : [...s, id],
		);
	const toggleAll = () =>
		setSelected(allSelected ? [] : filtered.map((h) => h.host_id));

	if (isLoading) return <LoadingBlock />;
	if (error && !data) return <ErrorPanel error={error} onRetry={refetch} />;

	const overLimit = (data || []).filter((h) => h.limit_reason === "host_limit");

	return (
		<div className="card p-4 sm:p-6 flex flex-col gap-4">
			{overLimit.length > 0 && (
				<p className="rounded-md border border-warning-200 bg-warning-50 p-3 text-sm text-warning-800 dark:border-warning-700 dark:bg-warning-900/30 dark:text-warning-200">
					{overLimit.length} {overLimit.length === 1 ? "host is" : "hosts are"}{" "}
					not scanned.{" "}
					{limitReasonText(
						"host_limit",
						overLimit[0].limit_value,
						workspacesOn,
					)}{" "}
					<LicenceLimitLink />
				</p>
			)}
			<SearchBox
				value={search}
				onChange={setSearch}
				placeholder="Search hosts or OS"
			/>
			{(data || []).length === 0 ? (
				<EmptyState icon={Server} title="No hosts scanned yet">
					Hosts appear here after their first vulnerability scan.
				</EmptyState>
			) : filtered.length === 0 ? (
				<EmptyState icon={Search} title="No hosts match your search" />
			) : (
				<>
					<TableShell className="hidden md:block">
						<table className={TABLE_CLASS}>
							<thead className={THEAD_CLASS}>
								<tr>
									{canManage && (
										<th className={`${TH_CLASS} w-10`}>
											<button
												type="button"
												onClick={toggleAll}
												aria-label={
													allSelected ? "Clear selection" : "Select all hosts"
												}
											>
												{allSelected ? (
													<CheckSquare className="h-4 w-4 text-primary-600" />
												) : (
													<Square className="h-4 w-4 text-secondary-400" />
												)}
											</button>
										</th>
									)}
									<SortTh label="Host" field="hostname" sort={sort} />
									<SortTh label="Risk" field="risk" sort={sort} />
									<SortTh label="Critical" field="critical" sort={sort} />
									<SortTh label="High" field="high" sort={sort} />
									<SortTh label="KEV" field="kev" sort={sort} />
									<SortTh label="Fix available" field="fixable" sort={sort} />
									<th className={TH_CLASS}>Reboot</th>
									<SortTh label="Exposed" field="exposed" sort={sort} />
									<th className={TH_CLASS}>Firewall</th>
									<SortTh label="Findings" field="findings" sort={sort} />
									<SortTh label="Last scan" field="last_scan" sort={sort} />
								</tr>
							</thead>
							<tbody className={TBODY_CLASS}>
								{sort.sorted.map((h) => {
									const isSel = selected.includes(h.host_id);
									return (
										<tr
											key={h.host_id}
											className={isSel ? "row-selected" : "row-hover"}
										>
											{canManage && (
												<td className={TD_CLASS}>
													<button
														type="button"
														onClick={() => toggle(h.host_id)}
														aria-label={`${isSel ? "Deselect" : "Select"} ${h.hostname}`}
													>
														{isSel ? (
															<CheckSquare className="h-4 w-4 text-primary-600" />
														) : (
															<Square className="h-4 w-4 text-secondary-400" />
														)}
													</button>
												</td>
											)}
											<td className={`${TD_CLASS} whitespace-nowrap`}>
												<Link
													to={`/hosts/${h.host_id}?tab=vulnerabilities`}
													className="font-mono text-primary-700 dark:text-primary-300 hover:underline"
												>
													{h.hostname || h.host_id}
												</Link>
												{h.os && (
													<p className="text-xs text-secondary-500 dark:text-white/60">
														{h.os}
													</p>
												)}
											</td>
											<td className={TD_CLASS}>
												{h.not_checked || h.scanned === false ? (
													<span
														className="badge-secondary whitespace-nowrap"
														title={
															h.cve_limit
																? cveLimitText(h.cve_limit)
																: h.limit_reason
																	? limitReasonText(
																			h.limit_reason,
																			h.limit_value,
																			workspacesOn,
																		)
																	: h.not_checked
																		? "The CVE service could not check this host. Open the host to see why."
																		: undefined
														}
													>
														{unscannedLabel(h)}
													</span>
												) : (
													<RiskMeter score={h.risk} />
												)}
											</td>
											<td className={TD_CLASS}>
												<button
													type="button"
													onClick={() => onViewHostCves(h, "critical")}
													className="hover:underline"
													aria-label={`View critical CVEs on ${h.hostname}`}
												>
													<Count
														value={known(h, h.critical)}
														tone="text-danger-600 dark:text-danger-400"
													/>
												</button>
											</td>
											<td className={TD_CLASS}>
												<button
													type="button"
													onClick={() => onViewHostCves(h, "high")}
													className="hover:underline"
													aria-label={`View high CVEs on ${h.hostname}`}
												>
													<Count
														value={known(h, h.high)}
														tone="text-orange-600 dark:text-orange-400"
													/>
												</button>
											</td>
											<td className={TD_CLASS}>
												<button
													type="button"
													onClick={() => onViewHostCves(h, "kev")}
													className="hover:underline"
													aria-label={`View known exploited CVEs on ${h.hostname}`}
												>
													<Count
														value={known(h, h.kev)}
														tone="text-danger-700 dark:text-danger-300"
													/>
												</button>
											</td>
											<td className={TD_CLASS}>
												<Count
													value={known(h, h.fixable)}
													tone="text-success-600 dark:text-success-400"
												/>
											</td>
											<td className={TD_CLASS}>
												{h.reboot_pending ? (
													<span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-md text-xs font-medium bg-orange-100 text-orange-800 dark:bg-orange-900 dark:text-orange-200">
														<RotateCcw className="h-3 w-3" />
														Required
													</span>
												) : (
													<span className="text-secondary-400 dark:text-white/40">
														-
													</span>
												)}
											</td>
											<td className={TD_CLASS}>
												<ExposedBadge exposed={h.exposed} />
											</td>
											<td className={TD_CLASS}>
												<FirewallBadge firewall={h.firewall} />
											</td>
											<td className={TD_CLASS}>
												<Count
													value={h.findings}
													tone="text-secondary-900 dark:text-white"
												/>
											</td>
											<td
												className={`${TD_CLASS} whitespace-nowrap text-secondary-600 dark:text-white/80`}
											>
												<RelativeTime value={h.last_scan_at} />{" "}
												<IncompleteBadge host={h} />
											</td>
										</tr>
									);
								})}
							</tbody>
						</table>
					</TableShell>
					{canManage && (
						<MobileSelectAll
							checked={allSelected}
							onToggle={toggleAll}
							label="Select all hosts"
							checkedLabel="Clear selection"
						/>
					)}
					<ul className="md:hidden space-y-3" data-glass-table>
						{sort.sorted.map((h) => {
							const isSel = selected.includes(h.host_id);
							return (
								<li
									key={h.host_id}
									className={`card p-4 space-y-3 ${isSel ? "ring-2 ring-primary-500" : ""}`}
								>
									<div className="flex items-start gap-2">
										{canManage && (
											<button
												type="button"
												onClick={() => toggle(h.host_id)}
												aria-label={`${isSel ? "Deselect" : "Select"} ${h.hostname}`}
												className="min-w-[44px] min-h-[44px] -m-2 flex items-center justify-center"
											>
												{isSel ? (
													<CheckSquare className="h-5 w-5 text-primary-600" />
												) : (
													<Square className="h-5 w-5 text-secondary-400" />
												)}
											</button>
										)}
										<div className="min-w-0 flex-1">
											<Link
												to={`/hosts/${h.host_id}?tab=vulnerabilities`}
												className="font-mono text-base font-semibold text-primary-700 dark:text-primary-300 [overflow-wrap:anywhere]"
											>
												{h.hostname || h.host_id}
											</Link>
											{h.os && (
												<p className="text-sm text-secondary-500 dark:text-white/60">
													{h.os}
												</p>
											)}
										</div>
										<FirewallBadge firewall={h.firewall} />
									</div>
									{h.not_checked || h.scanned === false ? (
										<span className="badge-secondary">{unscannedLabel(h)}</span>
									) : (
										<RiskMeter score={h.risk} />
									)}
									<div className="grid grid-cols-4 gap-2 text-center text-xs text-secondary-500 dark:text-white/70">
										<div>
											<Count
												value={known(h, h.critical)}
												tone="text-danger-600 dark:text-danger-400"
											/>
											<p>Critical</p>
										</div>
										<div>
											<Count
												value={known(h, h.high)}
												tone="text-orange-600 dark:text-orange-400"
											/>
											<p>High</p>
										</div>
										<div>
											<Count
												value={known(h, h.kev)}
												tone="text-danger-700 dark:text-danger-300"
											/>
											<p>KEV</p>
										</div>
										<div>
											<ExposedBadge exposed={h.exposed} />
											<p>Exposed</p>
										</div>
									</div>
									<div className="pt-2 border-t border-secondary-200 dark:border-secondary-600 flex items-center justify-between text-xs text-secondary-500 dark:text-white/70">
										<span>
											Scanned <RelativeTime value={h.last_scan_at} />{" "}
											<IncompleteBadge host={h} />
										</span>
										{h.reboot_pending && (
											<span className="inline-flex items-center gap-1 text-orange-700 dark:text-orange-300">
												<RotateCcw className="h-3 w-3" />
												Reboot required
											</span>
										)}
									</div>
								</li>
							);
						})}
					</ul>
				</>
			)}
			{canManage && (
				<BulkActionBar
					open={visibleSelected.length > 0}
					summary={`${visibleSelected.length} ${visibleSelected.length === 1 ? "host" : "hosts"} selected`}
					onClear={() => setSelected([])}
					label="Bulk vulnerability actions"
				>
					<button
						type="button"
						disabled={scanning}
						onClick={() =>
							onScan({ host_ids: visibleSelected }, () => setSelected([]))
						}
						aria-label="Scan selected hosts now"
						className="btn-primary flex items-center gap-1.5 px-3 min-h-[44px] sm:min-h-[36px] text-sm disabled:opacity-50 disabled:cursor-not-allowed"
					>
						<ScanSearch className="h-4 w-4 flex-shrink-0" />
						<span className="hidden sm:inline">Scan now</span>
					</button>
				</BulkActionBar>
			)}
		</div>
	);
};

export default HostsTab;

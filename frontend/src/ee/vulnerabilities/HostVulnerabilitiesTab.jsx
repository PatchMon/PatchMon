import { useQuery } from "@tanstack/react-query";
import {
	ArrowUpRight,
	CheckCircle,
	RefreshCw,
	RotateCcw,
	ScanSearch,
	Search,
} from "lucide-react";
import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import LicenceLimitLink from "../../components/licence/LicenceLimitLink";
import LoadingBlock from "../../components/ui/LoadingBlock";
import TableShell from "../../components/ui/TableShell";
import { useAuth } from "../../contexts/AuthContext";
import { vulnActionsQuery } from "../../queries/pageQueries";
import { isProxmox } from "../../utils/proxmox";
import { hostVulnCoverageSentence } from "../../utils/securityCoverage";
import {
	clientVulnHost,
	hasFailedChecks,
	isClientInventory,
} from "../msp/client/vulnScope";
import { useClientMode } from "../msp/useClientMode";
import { useInWorkspace } from "../msp/workspaces/useInWorkspace";
import { useWorkspacesOn } from "../msp/workspaces/useWorkspacesOn";
import ActionCard from "./ActionCard";
import CveDrawer from "./CveDrawer";
import { FindingsList } from "./ExposureTab";
import { FirewallBadge } from "./HostsTab";
import { INVENTORY_SECTIONS, InventorySection } from "./InventorySections";
import PatchActionWizard from "./PatchActionWizard";
import {
	EmptyState,
	ErrorPanel,
	KevBadge,
	RelativeTime,
	RiskMeter,
	ROW_CLASS,
	SELECT_CLASS,
	SearchBox,
	SectionTitle,
	SeverityBadge,
	StatusBadge,
	TABLE_CLASS,
	TBODY_CLASS,
	TD_CLASS,
	TH_CLASS,
	THEAD_CLASS,
	useDebouncedValue,
} from "./shared";
import { useVulnScan } from "./useVulnScan";
import {
	hostRefetchMs,
	isLimitReason,
	lastScanSummary,
	scanBlockText,
	vulnAPI,
	vulnKeys,
} from "./vulnApi";
import {
	actionHosts,
	actionPackageNames,
	cveLimitText,
	formatCvss,
	formatEpss,
	lastScanText,
	listCutText,
	noCoverageText,
	noVersionText,
	SEVERITIES,
	SEVERITY_META,
	scanProblemText,
	severityRank,
	sortActions,
	unsupportedText,
} from "./vulnUtils";

const Stat = ({ label, value, tone = "" }) => (
	<div className="rounded-lg bg-secondary-50 dark:bg-white/5 px-3 py-2 min-w-[5.5rem]">
		<p className="text-xs text-secondary-500 dark:text-white/70">{label}</p>
		<p
			className={`text-lg font-semibold tabular-nums text-secondary-900 dark:text-white ${tone}`}
		>
			{value === null ? "-" : Number(value) || 0}
		</p>
	</div>
);

const VULN_PAGE = 50;

const PROGRESS_TEXT = {
	requested:
		"The agent was asked to scan this host. The scan starts by itself, and the results appear here.",
	running:
		"A scan of this host is running. The results appear here when it ends.",
};

const ScanProgress = ({ text }) => (
	<span
		role="status"
		className="flex items-center gap-2 text-sm text-primary-700 dark:text-primary-300"
	>
		<RefreshCw className="h-4 w-4 flex-shrink-0 animate-spin" />
		{text}
	</span>
);

const ScanBlockNote = ({ id, block, lastScan, workspacesOn }) => (
	<span id={id} className="text-xs text-warning-700 dark:text-warning-300">
		{block.reason === "daily_limit" && lastScan ? `${lastScan} ` : ""}
		{scanBlockText(block, workspacesOn)}
		{isLimitReason(block.reason) && (
			<>
				{" "}
				<LicenceLimitLink />
			</>
		)}
	</span>
);

const isIncomplete = (view) =>
	["partial", "failed"].includes(view?.last_scan?.status) ||
	Boolean(view?.host?.cve_limit?.incomplete);

const sortVulns = (rows) =>
	[...rows].sort(
		(a, b) =>
			(b.kev ? 1 : 0) - (a.kev ? 1 : 0) ||
			severityRank(b.severity) - severityRank(a.severity) ||
			(Number(b.epss) || 0) - (Number(a.epss) || 0),
	);

const KernelNote = ({ os }) =>
	isProxmox(os) ? (
		<p className="text-sm text-secondary-600 dark:text-white/80">
			The Proxmox kernel is not checked for CVEs yet.
		</p>
	) : null;

const HostVulnerabilitiesTab = ({ hostId, hostName }) => {
	const { canManageHosts, entitlements } = useAuth();
	const workspacesOn = useWorkspacesOn();
	const inWorkspace = useInWorkspace();
	const canManage = canManageHosts();
	const clientMode = useClientMode();
	const canScan = canManage && entitlements?.modules?.pmvas !== "read_only";
	const [cveId, setCveId] = useState(null);
	const [patchTarget, setPatchTarget] = useState(null);
	const [search, setSearch] = useState("");
	const [severity, setSeverity] = useState("all");
	const [limit, setLimit] = useState(VULN_PAGE);
	const q = useDebouncedValue(search.trim().toLowerCase());

	const { data, isLoading, error, refetch, isFetching } = useQuery({
		queryKey: vulnKeys.host(hostId),
		queryFn: () => vulnAPI.getHost(hostId),
		enabled: Boolean(hostId),
		refetchInterval: (query) => hostRefetchMs(query.state.data),
		select: clientMode ? clientVulnHost : undefined,
	});
	const actionsQ = useQuery({ ...vulnActionsQuery, enabled: !clientMode });

	const scan = useVulnScan();

	const host = data?.host || {};
	const name = host.hostname || hostName || hostId;
	const vulns = useMemo(() => sortVulns(data?.vulnerabilities || []), [data]);
	const filtered = useMemo(
		() =>
			vulns.filter((v) => {
				if (severity !== "all" && v.severity !== severity) return false;
				if (!q) return true;
				return `${v.cve_id} ${v.package}`.toLowerCase().includes(q);
			}),
		[vulns, severity, q],
	);
	const hostActions = useMemo(
		() =>
			sortActions(
				(actionsQ.data || []).filter((a) =>
					actionHosts(a).some((h) => h.id === hostId),
				),
			).slice(0, 5),
		[actionsQ.data, hostId],
	);
	const blocked =
		host.scan_block ??
		(host.limit_reason
			? { reason: host.limit_reason, limit: host.limit_value }
			: null);
	const showsBlock =
		blocked &&
		!(host.scan_progress && blocked.reason === "scan_running") &&
		(canScan || isLimitReason(blocked.reason)) &&
		!clientMode;
	const problemOptions = {
		os: host.os,
		provider: clientMode || inWorkspace,
	};
	const problem = scanProblemText(data?.last_scan, problemOptions);
	const lastScan = lastScanText(data?.last_scan, problemOptions);
	const progress = PROGRESS_TEXT[host.scan_progress];
	const scanLabel =
		problem && data?.last_scan?.reason !== "no_data" ? "Scan again" : null;
	const known = (value) => (host.not_checked ? null : value);
	const presetHost = { id: hostId, hostname: name, friendly_name: name };

	if (isLoading) return <LoadingBlock />;
	const missing = error?.response?.status === 404;
	if (error && !missing && !data) {
		return <ErrorPanel error={error} onRetry={refetch} />;
	}

	if (blocked?.reason === "unsupported_os") {
		return (
			<div className="card">
				<EmptyState icon={ScanSearch} title={unsupportedText(host.os)}>
					Only Linux and macOS hosts are scanned. Turning CVE scanning on for
					this host has no effect.
				</EmptyState>
			</div>
		);
	}

	if (missing || data?.host?.scanned === false) {
		return (
			<div className="card">
				<div className="px-4 pt-4 sm:px-6 empty:hidden">
					<KernelNote os={host.os} />
				</div>
				<EmptyState
					icon={ScanSearch}
					title={
						host.not_checked || problem
							? "Not checked yet"
							: "This host has not been scanned yet"
					}
					action={
						canScan ? (
							<button
								type="button"
								onClick={() => scan.run({ host_ids: [hostId] })}
								disabled={scan.isPending || Boolean(blocked || progress)}
								aria-describedby={showsBlock ? "scan-block" : undefined}
								className="btn-primary inline-flex items-center gap-2 min-h-[44px] disabled:opacity-50"
							>
								<ScanSearch className="h-4 w-4" />
								{scanLabel ?? "Scan this host now"}
							</button>
						) : null
					}
				>
					{host.cve_limit ? (
						cveLimitText(host.cve_limit)
					) : progress ? (
						<ScanProgress text={progress} />
					) : problem ? (
						problem
					) : host.no_coverage ? (
						noCoverageText(host.os)
					) : showsBlock ? null : clientMode ? (
						"Results show here after its first scan. Ask your provider if you expected one."
					) : (
						"The agent sends an inventory once a day. Results show here after the first scan."
					)}
					{showsBlock && (
						<span className="mt-2 block">
							<ScanBlockNote
								id="scan-block"
								block={blocked}
								lastScan={lastScanSummary(data?.last_scan)}
								workspacesOn={workspacesOn}
							/>
						</span>
					)}
				</EmptyState>
			</div>
		);
	}

	const firewallRows = data?.firewall
		? [{ ...data.firewall, host_id: hostId, hostname: name }]
		: [];
	const exposure = {
		listening: data?.listening || [],
		firewall: firewallRows,
		users: data?.users || [],
		websites: data?.websites || [],
		unmanaged: data?.unmanaged || [],
	};

	return (
		<div className="space-y-6">
			<div className="card p-4 sm:p-6">
				<div className="flex flex-col lg:flex-row lg:items-center justify-between gap-4">
					<div className="flex flex-wrap items-center gap-3">
						<div className="min-w-[10rem]">
							<p className="text-xs text-secondary-500 dark:text-white/70 mb-1">
								Risk score
							</p>
							{host.not_checked ? (
								<span className="badge-secondary whitespace-nowrap">
									Not checked yet
								</span>
							) : (
								<RiskMeter score={host.risk} />
							)}
						</div>
						<Stat
							label="Critical"
							value={known(host.critical)}
							tone="text-danger-600 dark:text-danger-400"
						/>
						<Stat
							label="High"
							value={known(host.high)}
							tone="text-orange-600 dark:text-orange-400"
						/>
						<Stat
							label="Known exploited"
							value={known(host.kev)}
							tone="text-danger-700 dark:text-danger-300"
						/>
						<Stat
							label="Fixable"
							value={known(host.fixable)}
							tone="text-success-600 dark:text-success-400"
						/>
					</div>
					<div className="flex flex-wrap items-center gap-2">
						{host.reboot_pending && (
							<span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-md text-xs font-medium bg-orange-100 text-orange-800 dark:bg-orange-900 dark:text-orange-200">
								<RotateCcw className="h-3 w-3" />
								Reboot required
							</span>
						)}
						<FirewallBadge firewall={data?.firewall || host.firewall} />
						<span className="text-xs text-secondary-500 dark:text-white/70">
							Scanned <RelativeTime value={host.last_scan_at} />
						</span>
						{showsBlock && (
							<ScanBlockNote
								id="scan-block"
								block={blocked}
								lastScan={lastScanSummary(data?.last_scan)}
								workspacesOn={workspacesOn}
							/>
						)}
						<button
							type="button"
							onClick={() => refetch()}
							disabled={isFetching}
							aria-label="Refresh host vulnerabilities"
							className="btn-outline p-0 h-[38px] w-[38px] min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 disabled:opacity-50"
						>
							<RefreshCw
								className={`h-4 w-4 ${isFetching ? "animate-spin" : ""}`}
							/>
						</button>
						{canScan && (
							<button
								type="button"
								onClick={() => scan.run({ host_ids: [hostId] })}
								disabled={scan.isPending || Boolean(blocked || progress)}
								aria-describedby={showsBlock ? "scan-block" : undefined}
								className="btn-outline flex items-center gap-2 min-h-[44px] md:min-h-0 disabled:opacity-50"
							>
								<ScanSearch className="h-4 w-4" />
								{scanLabel ?? "Scan now"}
							</button>
						)}
						<Link
							to={`/vulnerabilities?tab=cves&host_id=${encodeURIComponent(hostId)}`}
							className="btn-outline flex items-center gap-2 min-h-[44px] md:min-h-0"
						>
							Open in Vulnerabilities
							<ArrowUpRight className="h-4 w-4" />
						</Link>
					</div>
				</div>
			</div>

			{!clientMode && (
				<div className="card p-4 sm:p-6">
					<SectionTitle>What to do on this host</SectionTitle>
					{actionsQ.isLoading ? (
						<LoadingBlock className="h-24" />
					) : hostActions.length === 0 && host.not_checked ? (
						<p className="text-sm text-secondary-600 dark:text-white/80">
							Nothing is known yet: this host is not checked.
						</p>
					) : hostActions.length === 0 ? (
						<p className="flex items-center gap-2 text-sm text-success-700 dark:text-success-300">
							<CheckCircle className="h-4 w-4" />
							Nothing to do on this host right now.
						</p>
					) : (
						<ol className="divide-y divide-secondary-200 dark:divide-secondary-600">
							{hostActions.map((a, i) => (
								<ActionCard
									key={a.id || `${a.kind}-${i}`}
									action={{
										...a,
										hosts: [presetHost],
										impact: { ...a.impact, hosts: 1 },
									}}
									rank={i + 1}
									canManage={canManage}
									onPatch={(act) =>
										setPatchTarget({
											packageNames: actionPackageNames(act),
											presetHosts: [presetHost],
										})
									}
									onViewCves={setCveId}
								/>
							))}
						</ol>
					)}
				</div>
			)}

			<div className="card p-4 sm:p-6 flex flex-col gap-4">
				<SectionTitle>
					{host.not_checked && vulns.length === 0
						? "Vulnerabilities"
						: `Vulnerabilities (${vulns.length})`}
				</SectionTitle>
				<KernelNote os={host.os} />
				{noVersionText(data?.no_version) && (
					<p className="text-sm text-secondary-600 dark:text-white/80 [overflow-wrap:anywhere]">
						{noVersionText(data.no_version)}
					</p>
				)}
				{host.cve_limit && (
					<p className="text-sm text-warning-700 dark:text-warning-300">
						{cveLimitText(host.cve_limit, {
							resultsFrom: host.not_checked ? null : host.last_scan_at,
						})}
					</p>
				)}
				{progress && <ScanProgress text={progress} />}
				{listCutText(data?.last_scan) && (
					<p className="text-sm text-secondary-600 dark:text-white/80">
						{listCutText(data.last_scan)}
					</p>
				)}
				{lastScan && (
					<p className="text-sm text-warning-700 dark:text-warning-300 [overflow-wrap:anywhere]">
						{lastScan}
						{data.last_scan.status === "failed" &&
							vulns.length > 0 &&
							" The list below is from an earlier scan and can be out of date."}
					</p>
				)}
				{vulns.length === 0 && host.not_checked ? (
					<EmptyState icon={ScanSearch} title="Not checked yet">
						PatchMon could not look up all software on this host, so it does not
						know whether the host has CVEs.
					</EmptyState>
				) : vulns.length === 0 && isIncomplete(data) ? (
					<EmptyState
						icon={ScanSearch}
						title="No CVEs found so far"
						note={hostVulnCoverageSentence(host)}
					>
						The last scan did not check everything on this host, so CVEs can be
						missing here.
					</EmptyState>
				) : vulns.length === 0 ? (
					<EmptyState
						icon={CheckCircle}
						title="No known vulnerabilities"
						note={hostVulnCoverageSentence(host)}
					>
						No installed package on this host matches a known CVE.
					</EmptyState>
				) : (
					<>
						<div className="flex flex-col sm:flex-row gap-3">
							<SearchBox
								value={search}
								onChange={setSearch}
								placeholder="Search CVE or package"
							/>
							<select
								className={SELECT_CLASS}
								value={severity}
								onChange={(e) => setSeverity(e.target.value)}
								aria-label="Severity"
							>
								<option value="all">All severities</option>
								{SEVERITIES.map((s) => (
									<option key={s} value={s}>
										{SEVERITY_META[s].label}
									</option>
								))}
							</select>
						</div>
						{filtered.length === 0 ? (
							<EmptyState icon={Search} title="No CVEs match your filters" />
						) : (
							<>
								<TableShell className="hidden md:block">
									<table className={TABLE_CLASS}>
										<thead className={THEAD_CLASS}>
											<tr>
												<th className={TH_CLASS}>CVE</th>
												<th className={TH_CLASS}>Severity</th>
												<th className={TH_CLASS}>CVSS</th>
												<th className={TH_CLASS}>EPSS</th>
												<th className={TH_CLASS}>Package</th>
												<th className={TH_CLASS}>Installed</th>
												<th className={TH_CLASS}>Fixed in</th>
												<th className={TH_CLASS}>Status</th>
											</tr>
										</thead>
										<tbody className={TBODY_CLASS}>
											{filtered.slice(0, limit).map((v) => (
												<tr
													key={`${v.cve_id}-${v.package}-${v.source || ""}-${v.installed_version || ""}`}
													className={ROW_CLASS}
												>
													<td className={`${TD_CLASS} whitespace-nowrap`}>
														<div className="flex items-center gap-2">
															<button
																type="button"
																onClick={() => setCveId(v.cve_id)}
																className="font-mono text-primary-700 dark:text-primary-300 hover:underline"
															>
																{v.cve_id}
															</button>
															<KevBadge kev={v.kev} />
														</div>
													</td>
													<td className={TD_CLASS}>
														<SeverityBadge severity={v.severity} />
													</td>
													<td className={`${TD_CLASS} tabular-nums`}>
														{formatCvss(v.cvss)}
													</td>
													<td className={`${TD_CLASS} tabular-nums`}>
														{formatEpss(v.epss)}
													</td>
													<td className={`${TD_CLASS} font-mono`}>
														{v.package}
													</td>
													<td className={`${TD_CLASS} font-mono text-xs`}>
														{v.installed_version || "-"}
													</td>
													<td className={`${TD_CLASS} font-mono text-xs`}>
														{v.fixed_version || "-"}
													</td>
													<td className={`${TD_CLASS} whitespace-nowrap`}>
														<StatusBadge status={v.status} />
													</td>
												</tr>
											))}
										</tbody>
									</table>
								</TableShell>
								<ul className="md:hidden space-y-3" data-glass-table>
									{filtered.slice(0, limit).map((v) => (
										<li
											key={`${v.cve_id}-${v.package}-${v.source || ""}-${v.installed_version || ""}`}
										>
											<button
												type="button"
												onClick={() => setCveId(v.cve_id)}
												className="card w-full text-left p-4 space-y-2"
											>
												<div className="flex items-center justify-between gap-2">
													<span className="font-mono text-base font-semibold text-primary-700 dark:text-primary-300">
														{v.cve_id}
													</span>
													<SeverityBadge severity={v.severity} />
												</div>
												<div className="flex flex-wrap gap-2">
													<KevBadge kev={v.kev} />
													<StatusBadge status={v.status} />
												</div>
												<p className="font-mono text-xs text-secondary-600 dark:text-white/80 break-all">
													{v.package} {v.installed_version}
													{v.fixed_version ? ` → ${v.fixed_version}` : ""}
												</p>
											</button>
										</li>
									))}
								</ul>
								{filtered.length > limit && (
									<div className="flex justify-center">
										<button
											type="button"
											onClick={() => setLimit((n) => n + VULN_PAGE)}
											className="btn-outline min-h-[44px] sm:min-h-[36px]"
										>
											Show more ({filtered.length - limit} remaining)
										</button>
									</div>
								)}
							</>
						)}
					</>
				)}
			</div>

			{(data?.findings || []).length > 0 && (
				<div className="card p-4 sm:p-6 flex flex-col gap-4">
					<SectionTitle>Other findings ({data.findings.length})</SectionTitle>
					<FindingsList
						allNames={!clientMode}
						rows={data.findings.map((f) => ({
							...f,
							host_id: f.host_id || hostId,
							hostname: f.hostname || name,
						}))}
					/>
				</div>
			)}

			<div className="card p-4 sm:p-6 space-y-6">
				<SectionTitle>Exposure</SectionTitle>
				{clientMode ? (
					hasFailedChecks(data) && (
						<p className="text-sm text-warning-700 dark:text-warning-300">
							Some checks could not run on this host, so this section may be
							incomplete.
						</p>
					)
				) : (data?.collector_errors || []).length > 0 ? (
					<p className="text-sm text-warning-700 dark:text-warning-300">
						Some checks could not run on this host:{" "}
						{data.collector_errors
							.map((e) => `${e.collector} (${e.error})`)
							.join("; ")}
					</p>
				) : null}
				{INVENTORY_SECTIONS.filter(
					(s) => !clientMode || isClientInventory(s),
				).map((s) => {
					const rows = exposure[s.id];
					const Icon = s.icon;
					return (
						<section key={s.id} aria-label={s.label} className="space-y-3">
							<h4 className="flex items-center gap-2 text-sm font-medium text-secondary-900 dark:text-white">
								<Icon className="h-4 w-4 text-secondary-500 dark:text-white/70" />
								{s.label}
								{s.id !== "firewall" && (
									<span className="text-secondary-500 dark:text-white/60 tabular-nums">
										({rows.length})
									</span>
								)}
							</h4>
							{rows.length === 0 ? (
								<p className="text-sm text-secondary-500 dark:text-white/70">
									Nothing reported.
								</p>
							) : (
								<InventorySection kind={s.id} rows={rows} />
							)}
						</section>
					);
				})}
			</div>

			<CveDrawer
				key={cveId || "none"}
				cveId={cveId}
				onClose={() => setCveId(null)}
				canManage={canManage}
				showAdvisory={!clientMode}
				onPatch={(target) => {
					setCveId(null);
					setPatchTarget({ ...target, presetHosts: [presetHost] });
				}}
			/>
			<PatchActionWizard
				target={patchTarget}
				onClose={() => setPatchTarget(null)}
			/>
		</div>
	);
};

export default HostVulnerabilitiesTab;

import { useQuery } from "@tanstack/react-query";
import { ScanSearch, Search, Server } from "lucide-react";
import { useMemo, useRef, useState } from "react";
import { Link } from "react-router-dom";
import LicenceLimitLink from "../../components/licence/LicenceLimitLink";
import FitTable, { useTableRows } from "../../components/ui/FitTable";
import LoadingBlock from "../../components/ui/LoadingBlock";
import { useColumnChoice } from "../../hooks/useColumnChoice";
import { clientVulnHosts } from "../msp/client/vulnScope";
import { useClientMode } from "../msp/useClientMode";
import { useWorkspacesOn } from "../msp/workspaces/useWorkspacesOn";
import { LimitTip } from "./limitTips";
import {
	ClearFilters,
	ColumnsButton,
	FilterToggle,
	HostScopeSelect,
	toggleKeys,
	useHostScope,
} from "./listControls";
import {
	EmptyState,
	ErrorPanel,
	OldResultMark,
	RelativeTime,
	RiskMeter,
	SearchBox,
	ShortTime,
	useUrlSearch,
} from "./shared";
import { sortRows } from "./sortable";
import { useListParams } from "./useListParams";
import { limitReasonText, vulnAPI, vulnKeys } from "./vulnApi";
import {
	atLeast,
	cveLimitText,
	hostLimitText,
	incompleteLabel,
	notCheckedText,
	resultsFromText,
	showsIncomplete,
} from "./vulnUtils";

const SORTS = {
	hostname: (h) => h.hostname,
	os: (h) => h.os,
	restart: (h) => (h.reboot_pending ? 1 : 0),
	firewall: (h) => (h.firewall?.active ? 1 : 0),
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

const IncompleteMark = ({ host }) =>
	showsIncomplete(host) ? (
		<OldResultMark
			warning
			text={[
				incompleteLabel(host),
				resultsFromText(host),
				"The last scan brought no complete result. Open the host to see why",
			]
				.filter(Boolean)
				.join(". ")}
		/>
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

const Count = ({ value, tone, more = false }) => (
	<span
		className={`tabular-nums ${Number(value) > 0 ? `font-semibold ${tone}` : "text-secondary-400 dark:text-white/40"}`}
	>
		{value === null ? "-" : atLeast(value, more)}
	</span>
);

const UnscannedBadge = ({ host, workspacesOn }) => (
	<span
		className="badge-secondary whitespace-nowrap"
		title={
			host.cve_limit
				? cveLimitText(host.cve_limit)
				: host.limit_reason
					? limitReasonText(host.limit_reason, host.limit_value, workspacesOn)
					: host.not_checked
						? "The CVE service could not check this host. Open the host to see why."
						: undefined
		}
	>
		{unscannedLabel(host)}
	</span>
);

const RestartBadge = ({ needed }) =>
	needed ? (
		<span className="badge-warning whitespace-nowrap">Needed</span>
	) : (
		<span className="text-secondary-400 dark:text-white/40">-</span>
	);

const isUnscanned = (h) => Boolean(h.not_checked) || h.scanned === false;

const CountLink = ({ host, value, tone, label, onClick }) => (
	<button
		type="button"
		onClick={onClick}
		className="hover:underline"
		aria-label={`View ${label} CVEs on ${host.hostname}${host.counts_incomplete && value !== null ? `: at least ${atLeast(value)}` : ""}`}
	>
		<Count value={value} tone={tone} more={host.counts_incomplete} />
	</button>
);

const TOGGLES = [
	{ id: "exposed", label: "Exposed", test: (h) => Boolean(h.exposed) },
	{
		id: "restart",
		label: "Restart needed",
		test: (h) => Boolean(h.reboot_pending),
	},
	{ id: "unscanned", label: "Not scanned", test: isUnscanned },
];
const FILTERS = ["q", "host_id", "group_id", ...TOGGLES.map((t) => t.id)];

const hostColumns = ({ onViewHostCves, workspacesOn }) => [
	{
		id: "hostname",
		label: "Host",
		sort: "hostname",
		min: 230,
		text: (h) => h.hostname,
		cell: (h) => (
			<Link
				to={`/hosts/${h.host_id}?tab=vulnerabilities`}
				className="font-mono text-primary-700 dark:text-primary-300 hover:underline"
			>
				{h.hostname || h.host_id}
			</Link>
		),
		after: (h) => <LimitTip text={hostLimitText(h)} />,
	},
	{
		id: "os",
		label: "System",
		sort: "os",
		width: 150,
		drop: 1,
		text: (h) => h.os,
		cell: (h) => h.os || "-",
	},
	{
		id: "risk",
		label: "Risk",
		sort: "risk",
		width: 150,
		cell: (h) =>
			isUnscanned(h) ? (
				<UnscannedBadge host={h} workspacesOn={workspacesOn} />
			) : (
				<RiskMeter score={h.risk} />
			),
	},
	{
		id: "critical",
		label: "Critical",
		sort: "critical",
		width: 84,
		cell: (h) => (
			<CountLink
				host={h}
				value={known(h, h.critical)}
				tone="text-danger-600 dark:text-danger-400"
				label="critical"
				onClick={() => onViewHostCves(h, "critical")}
			/>
		),
	},
	{
		id: "high",
		label: "High",
		sort: "high",
		width: 70,
		cell: (h) => (
			<CountLink
				host={h}
				value={known(h, h.high)}
				tone="text-orange-600 dark:text-orange-400"
				label="high"
				onClick={() => onViewHostCves(h, "high")}
			/>
		),
	},
	{
		id: "kev",
		label: "KEV",
		title: "Known to be exploited",
		sort: "kev",
		width: 70,
		drop: 5,
		cell: (h) => (
			<CountLink
				host={h}
				value={known(h, h.kev)}
				tone="text-danger-700 dark:text-danger-300"
				label="known exploited"
				onClick={() => onViewHostCves(h, "kev")}
			/>
		),
	},
	{
		id: "fixable",
		label: "Fix available",
		sort: "fixable",
		width: 116,
		drop: 3,
		cell: (h) => (
			<Count
				more={h.counts_incomplete}
				value={known(h, h.fixable)}
				tone="text-success-600 dark:text-success-400"
			/>
		),
	},
	{
		id: "restart",
		label: "Restart",
		sort: "restart",
		width: 90,
		cell: (h) => <RestartBadge needed={h.reboot_pending} />,
	},
	{
		id: "exposed",
		label: "Exposed",
		sort: "exposed",
		width: 92,
		cell: (h) => <ExposedBadge exposed={h.exposed} />,
	},
	{
		id: "firewall",
		label: "Firewall",
		sort: "firewall",
		width: 96,
		drop: 4,
		cell: (h) => <FirewallBadge firewall={h.firewall} />,
	},
	{
		id: "findings",
		label: "Findings",
		sort: "findings",
		width: 92,
		drop: 2,
		cell: (h) => (
			<Count value={h.findings} tone="text-secondary-900 dark:text-white" />
		),
	},
	{
		id: "last_scan",
		label: "Last scan",
		sort: "last_scan",
		width: 116,
		drop: 6,
		cell: (h) => (
			<span className="inline-flex items-center gap-1.5">
				<ShortTime value={h.last_scan_at} />
				<IncompleteMark host={h} />
			</span>
		),
	},
];

const HostMobileCard = ({ host: h, select, workspacesOn }) => (
	<div className="space-y-3">
		<div className="flex items-start gap-2">
			{select}
			<div className="min-w-0 flex-1">
				<Link
					to={`/hosts/${h.host_id}?tab=vulnerabilities`}
					className="font-mono text-base font-semibold text-primary-700 dark:text-primary-300 [overflow-wrap:anywhere]"
				>
					{h.hostname || h.host_id}
				</Link>
				<LimitTip text={hostLimitText(h)} />
				{h.os && (
					<p className="text-sm text-secondary-500 dark:text-white/60">
						{h.os}
					</p>
				)}
			</div>
			<FirewallBadge firewall={h.firewall} />
		</div>
		{isUnscanned(h) ? (
			<UnscannedBadge host={h} workspacesOn={workspacesOn} />
		) : (
			<RiskMeter score={h.risk} />
		)}
		<div className="grid grid-cols-4 gap-2 text-center text-xs text-secondary-500 dark:text-white/70">
			<div>
				<Count
					more={h.counts_incomplete}
					value={known(h, h.critical)}
					tone="text-danger-600 dark:text-danger-400"
				/>
				<p>Critical</p>
			</div>
			<div>
				<Count
					more={h.counts_incomplete}
					value={known(h, h.high)}
					tone="text-orange-600 dark:text-orange-400"
				/>
				<p>High</p>
			</div>
			<div>
				<Count
					more={h.counts_incomplete}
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
		<div className="pt-2 border-t border-secondary-200 dark:border-secondary-600 flex items-center justify-between gap-2 text-xs text-secondary-500 dark:text-white/70">
			<span>
				Scanned <RelativeTime value={h.last_scan_at} />
				{showsIncomplete(h) && (
					<span className="block text-warning-700 dark:text-warning-300">
						{incompleteLabel(h)}
					</span>
				)}
			</span>
			{h.reboot_pending && (
				<span className="text-warning-700 dark:text-warning-300">
					Restart needed
				</span>
			)}
		</div>
	</div>
);

const HostsTab = ({ canManage, onScan, scanning, onViewHostCves }) => {
	const workspacesOn = useWorkspacesOn();
	const clientMode = useClientMode();
	const params = useListParams({ ascending: ["hostname", "os"] });
	const [search, setSearch, urlSearch] = useUrlSearch("q");
	const [chosen, setChosen] = useState(() => new Set());
	const areaRef = useRef(null);
	const pageSize = useTableRows(areaRef);
	const scope = useHostScope(params);
	const { data, isLoading, error, refetch } = useQuery({
		queryKey: vulnKeys.hosts,
		queryFn: vulnAPI.getHosts,
		select: clientMode ? clientVulnHosts : undefined,
	});
	const allColumns = hostColumns({ onViewHostCves, workspacesOn });
	const choice = useColumnChoice("vuln-hosts", allColumns);
	const q = urlSearch.toLowerCase();
	const on = TOGGLES.filter((t) => params.get(t.id) === "1")
		.map((t) => t.id)
		.join(",");
	const field = params.sort?.field;
	const order = params.sort?.order;
	const filtered = useMemo(() => {
		const tests = TOGGLES.filter((t) => on.split(",").includes(t.id));
		const kept = (data || []).filter(
			(h) =>
				(!scope.ids || scope.ids.has(h.host_id)) &&
				tests.every((t) => t.test(h)) &&
				(!q || `${h.hostname || ""} ${h.os || ""}`.toLowerCase().includes(q)),
		);
		return SORTS[field]
			? sortRows(kept, SORTS[field], order)
			: sortRows(kept, SORTS.risk, "desc");
	}, [data, scope.ids, on, q, field, order]);

	const size = pageSize || 1;
	const shown = filtered.slice((params.page - 1) * size, params.page * size);
	const picked = filtered
		.filter((h) => chosen.has(h.host_id))
		.map((h) => h.host_id);
	const overLimit = (data || []).filter((h) => h.limit_reason === "host_limit");
	const filtersActive = FILTERS.some((k) => params.get(k));

	let state = null;
	if (error && !data?.length)
		state = <ErrorPanel error={error} onRetry={refetch} />;
	else if (scope.error && !scope.ids)
		state = (
			<ErrorPanel
				error={scope.error}
				onRetry={scope.refetch}
				title="Could not load the hosts of this group"
			/>
		);
	else if (isLoading || !data || scope.isLoading) state = <LoadingBlock />;
	else if (data.length === 0)
		state = (
			<EmptyState icon={Server} title="No hosts scanned yet">
				Hosts appear here after their first vulnerability scan.
			</EmptyState>
		);
	else if (filtered.length === 0)
		state = <EmptyState icon={Search} title="No hosts match your filters" />;

	return (
		<>
			{overLimit.length > 0 && (
				<p className="flex-shrink-0 rounded-md border border-warning-200 bg-warning-50 px-3 py-2 text-sm text-warning-800 dark:border-warning-700 dark:bg-warning-900/30 dark:text-warning-200">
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
			<div className="card flex-shrink-0 px-3 py-2.5 flex flex-col sm:flex-row sm:flex-wrap gap-2 sm:items-center">
				<div className="flex sm:min-w-[12rem] flex-1">
					<SearchBox
						value={search}
						onChange={setSearch}
						placeholder="Search hosts or systems"
						compact
					/>
				</div>
				<div className="grid grid-cols-2 gap-2 sm:contents">
					{!clientMode && (
						<HostScopeSelect
							params={params}
							all="All hosts"
							className="sm:max-w-[11rem]"
						/>
					)}
					{TOGGLES.map((t) => (
						<FilterToggle
							key={t.id}
							on={params.get(t.id) === "1"}
							onClick={() =>
								params.set({ [t.id]: params.get(t.id) === "1" ? null : "1" })
							}
						>
							{t.label}
						</FilterToggle>
					))}
					<ColumnsButton choice={choice} iconOnly />
					{canManage && (
						<button
							type="button"
							disabled={scanning || picked.length === 0}
							onClick={() =>
								onScan({ host_ids: picked }, () => setChosen(new Set()))
							}
							className="btn-primary col-span-2 gap-2 px-3 min-h-[44px] sm:min-h-0 sm:h-9 whitespace-nowrap disabled:opacity-50 disabled:cursor-not-allowed"
						>
							<ScanSearch className="h-4 w-4" />
							Scan selected ({picked.length})
						</button>
					)}
					<ClearFilters
						show={filtersActive}
						onClear={() => {
							setSearch("");
							params.set(Object.fromEntries(FILTERS.map((k) => [k, null])));
						}}
					/>
				</div>
			</div>
			<div className="card min-h-0 flex-1 px-3 pt-3 pb-2 flex flex-col">
				<FitTable
					areaRef={areaRef}
					pageSize={pageSize}
					label="Hosts"
					columns={choice.visible}
					dropsColumns={choice.isDefault}
					rows={shown}
					rowKey={(h) => h.host_id}
					rowLabel={(h) => h.hostname}
					total={filtered.length}
					page={params.page}
					onPage={params.setPage}
					one="host"
					many="hosts"
					sort={params.sort}
					onSort={params.onSort}
					selection={
						canManage
							? {
									keys: chosen,
									can: () => true,
									set: toggleKeys(setChosen),
								}
							: undefined
					}
					renderCard={(h, { select }) => (
						<HostMobileCard
							host={h}
							select={select}
							workspacesOn={workspacesOn}
						/>
					)}
				>
					{state}
				</FitTable>
			</div>
		</>
	);
};

export default HostsTab;

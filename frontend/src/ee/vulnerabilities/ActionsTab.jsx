import { useQuery } from "@tanstack/react-query";
import { CheckCircle, ScanSearch, Search, Wrench } from "lucide-react";
import { useMemo, useRef, useState } from "react";
import { useGlassSegmented } from "../../components/glass/useGlassSegmented";
import FitTable, { useTableRows } from "../../components/ui/FitTable";
import InfoTooltip from "../../components/ui/InfoTooltip";
import LoadingBlock from "../../components/ui/LoadingBlock";
import { useColumnChoice } from "../../hooks/useColumnChoice";
import ActionButton from "./ActionButton";
import ActionPanel from "./ActionPanel";
import {
	ACTION_SORTS,
	ACTION_VIEWS,
	actionRows,
	hostsLabel,
	matchesSearch,
	viewOfKind,
} from "./actionRows";
import { FIX_STATES, fixLabel } from "./fixState";
import {
	ClearFilters,
	ColumnsButton,
	HostScopeSelect,
	hostScopeOf,
	listFilter,
	SeveritySelect,
	severityFilter,
	toggleKeys,
} from "./listControls";
import { usePanelSteps } from "./SidePanel";
import {
	Chip,
	EarlierMark,
	EarlierText,
	EmptyState,
	ErrorPanel,
	KevBadge,
	SearchBox,
	SeverityBadge,
	StatusBadge,
	useUrlSearch,
} from "./shared";
import { sortRows } from "./sortable";
import { useListParams } from "./useListParams";
import {
	useCountsIncomplete,
	useNothingChecked,
	useVulnCoverage,
} from "./useVulnCoverage";
import { vulnAPI, vulnKeys } from "./vulnApi";
import { LOWER_LIMIT_TEXT, planImpact } from "./vulnUtils";

const ASCENDING = ["action", "type", "fix"];
const NO_FILTERS = {
	kind: null,
	severity: null,
	type: null,
	fix: null,
	group_id: null,
	host_id: null,
	q: null,
};

const planText = (rows) => {
	const plan = planImpact(rows.map((r) => r.action));
	const n = (value, one, many) =>
		`${value.toLocaleString("en-GB")} ${value === 1 ? one : many}`;
	if (plan.cves === 0) return "";
	return [
		`${n(rows.length, "action", "actions")} in this list: up to ${n(plan.cves, "CVE", "CVEs")}`,
		plan.kernel > 0
			? `, ${plan.kernel.toLocaleString("en-GB")} through the kernel update`
			: "",
		plan.kev > 0
			? `, ${plan.kev.toLocaleString("en-GB")} known to be exploited`
			: "",
		".",
	].join("");
};

const number = (n) => (n === null ? "" : n.toLocaleString("en-GB"));

const COLUMNS = [
	{
		id: "severity",
		label: "Severity",
		sort: "severity",
		width: 118,
		cell: (r) => <SeverityBadge severity={r.severity} />,
	},
	{
		id: "action",
		label: "Action",
		sort: "action",
		min: 200,
		text: (r) => r.title,
		opens: true,
		cell: (r) => <span className="font-medium">{r.title}</span>,
		after: (r) => <EarlierMark row={r.action} />,
	},
	{
		id: "type",
		label: "Type",
		sort: "type",
		drop: 2,
		width: 104,
		cell: (r) => r.type,
	},
	{
		id: "cves",
		label: "CVEs",
		sort: "cves",
		width: 76,
		className: "tabular-nums",
		cell: (r) => number(r.cves),
	},
	{
		id: "critical",
		label: "Critical",
		sort: "critical",
		drop: 1,
		width: 88,
		className: "tabular-nums",
		cell: (r) => number(r.critical),
	},
	{
		id: "kev",
		label: "Exploited",
		title: "CVEs known to be exploited",
		sort: "kev",
		width: 100,
		hidden: true,
		className: "tabular-nums",
		cell: (r) => (r.kev ? <KevBadge kev /> : r.fix ? "0" : ""),
	},
	{
		id: "hosts",
		label: "Hosts",
		sort: "hosts",
		drop: 3,
		width: 150,
		text: (r) => r.hosts.map((h) => h.hostname).join(", "),
		cell: (r) => hostsLabel(r.hosts),
	},
	{
		id: "fix",
		label: "Fix",
		sort: "fix",
		width: 172,
		cell: (r) => (r.fix ? <StatusBadge status={r.fix} /> : ""),
	},
];

const ActionMobileCard = ({ row, select, action, onOpen }) => (
	<>
		<div className="flex items-start gap-2">
			{select}
			<button
				type="button"
				onClick={() => onOpen(row)}
				className="min-w-0 flex-1 text-left"
			>
				<span className="flex flex-wrap items-center gap-1.5">
					<SeverityBadge severity={row.severity} />
					<KevBadge kev={row.kev > 0} />
					{row.fix && <StatusBadge status={row.fix} />}
				</span>
				<span className="mt-2 block text-base font-semibold text-secondary-900 dark:text-white [overflow-wrap:anywhere]">
					{row.title}
				</span>
			</button>
		</div>
		<div className="mt-3 pt-3 border-t border-secondary-200 dark:border-secondary-600 flex items-center justify-between gap-3">
			<span className="text-sm text-secondary-600 dark:text-white/80">
				{[
					row.cves === null
						? row.type
						: `${number(row.cves)} ${row.cves === 1 ? "CVE" : "CVEs"}`,
					hostsLabel(row.hosts),
				].join(", ")}
				<EarlierText row={row.action} />
			</span>
			{action}
		</div>
	</>
);

const ActionsTab = ({
	actions: fleetActions,
	isLoading: fleetLoading,
	error: fleetError,
	refetch: refetchFleet,
	todo,
	onViewCve,
	onViewCves,
}) => {
	const params = useListParams({ ascending: ASCENDING });
	const [search, setSearch, urlSearch] = useUrlSearch("q");
	const [chosen, setChosen] = useState(() => new Set());
	const areaRef = useRef(null);
	const pageSize = useTableRows(areaRef);
	const coverage = useVulnCoverage();
	const nothingChecked = useNothingChecked();
	const incomplete = useCountsIncomplete();
	const scope = hostScopeOf(params.get("host_id"), params.get("group_id"));
	const scopedQ = useQuery({
		queryKey: vulnKeys.scopedActions(scope),
		queryFn: () => vulnAPI.getActions(scope),
		enabled: Boolean(scope),
	});
	const actions = scope ? scopedQ.data : fleetActions;
	const isLoading = scope ? scopedQ.isLoading : fleetLoading;
	const error = scope ? scopedQ.error : fleetError;
	const refetch = scope ? scopedQ.refetch : refetchFleet;
	const view = viewOfKind(params.get("kind"));
	const seg = useGlassSegmented([view]);

	const rows = useMemo(() => actionRows(actions), [actions]);
	const counts = useMemo(() => {
		const n = {};
		for (const r of rows) n[r.view] = (n[r.view] || 0) + 1;
		return n;
	}, [rows]);

	const severity = params.get("severity");
	const type = params.get("type");
	const fix = params.get("fix");
	const q = urlSearch.toLowerCase();
	const sortField = params.sort?.field;
	const sortOrder = params.sort?.order;
	const filtered = useMemo(() => {
		const has = (value, list) => !list || list.split(",").includes(value ?? "");
		const kept = rows.filter(
			(r) =>
				(view === "all" || r.view === view) &&
				has(r.severity, severity) &&
				has(r.type, type) &&
				has(r.fix, fix) &&
				matchesSearch(r, q),
		);
		const by = ACTION_SORTS[sortField];
		return by ? sortRows(kept, by, sortOrder) : kept;
	}, [rows, view, severity, type, fix, q, sortField, sortOrder]);

	const size = pageSize || 1;
	const pages = Math.max(1, Math.ceil(filtered.length / size));
	const shown = filtered.slice((params.page - 1) * size, params.page * size);
	const openRow = rows.find((r) => r.id === params.get("action"));
	const open = (id) => params.openPanel("action", id);

	usePanelSteps({
		openKey: params.get("cve") ? null : openRow?.id,
		keys: shown.map((r) => r.id),
		page: params.page,
		pages,
		onPage: params.setPage,
		onOpen: open,
	});

	const choice = useColumnChoice("vuln-actions", COLUMNS);
	const types = useMemo(
		() => [...new Set(rows.map((r) => r.type))].sort(),
		[rows],
	);
	const filters = {
		severity: severityFilter(params),
		type: listFilter(params, "type", types, (t) => t),
		fix: listFilter(
			params,
			"fix",
			Object.keys(FIX_STATES).filter((s) => rows.some((r) => r.fix === s)),
			fixLabel,
		),
	};
	const columns = choice.visible.map((c) =>
		filters[c.id] ? { ...c, filter: filters[c.id] } : c,
	);

	const picked = filtered.filter((r) => chosen.has(r.id) && r.canPatch);
	const filtersActive = Object.keys(NO_FILTERS).some((k) => params.get(k));
	const selection = todo.canPatch
		? {
				keys: chosen,
				can: (r) => r.canPatch,
				set: toggleKeys(setChosen),
			}
		: undefined;

	let state = null;
	if (error && rows.length === 0)
		state = <ErrorPanel error={error} onRetry={refetch} />;
	else if (isLoading || !actions) state = <LoadingBlock />;
	else if (rows.length === 0 && !scope)
		state = (
			<EmptyState
				icon={nothingChecked || incomplete ? ScanSearch : CheckCircle}
				title={
					nothingChecked
						? "Not checked yet"
						: incomplete
							? "No actions found so far"
							: "No actions needed"
				}
				note={coverage}
			>
				{nothingChecked
					? null
					: incomplete
						? LOWER_LIMIT_TEXT
						: "Every scanned host is clear of known vulnerabilities and exposure findings. New CVEs are matched on every scan."}
			</EmptyState>
		);
	else if (filtered.length === 0)
		state = (
			<EmptyState icon={Search} title="No actions match your filters">
				Try another filter or clear the search.
			</EmptyState>
		);

	return (
		<>
			{(rows.length > 0 || scope) && (
				<div className="card flex-shrink-0 px-3 py-2.5 flex flex-col gap-2.5">
					<div className="flex items-center gap-2">
						<div
							ref={seg.ref}
							className="flex min-w-0 flex-wrap gap-2 glass-segmented"
							data-tone="soft"
						>
							{seg.indicator}
							<Chip
								active={view === "all"}
								onClick={() => params.set({ kind: null })}
								count={rows.length}
							>
								All
							</Chip>
							{ACTION_VIEWS.filter(
								(v) => !v.optional || counts[v.id] || view === v.id,
							).map((v) => (
								<Chip
									key={v.id}
									active={view === v.id}
									onClick={() => params.set({ kind: v.id })}
									count={counts[v.id] ?? 0}
								>
									{v.label}
								</Chip>
							))}
						</div>
						<InfoTooltip
							label="About the order of the actions"
							content={`Work top to bottom. The list starts with what is known to be exploited, then goes by severity and by how much each action fixes. ${planText(filtered)}`}
						/>
					</div>
					<div className="flex flex-col sm:flex-row sm:flex-wrap lg:flex-nowrap gap-2 sm:items-center">
						<div className="flex sm:min-w-[16rem] flex-1">
							<SearchBox
								value={search}
								onChange={setSearch}
								placeholder="Search actions, hosts, packages or CVEs"
								compact
							/>
						</div>
						<div className="grid grid-cols-2 sm:flex sm:items-center gap-2">
							<SeveritySelect params={params} />
							<HostScopeSelect params={params} />
							<ColumnsButton choice={choice} />
							{todo.canPatch && (
								<button
									type="button"
									onClick={() => todo.patch(picked)}
									disabled={picked.length === 0 || todo.patching}
									className="btn-primary col-span-2 gap-2 px-3 min-h-[44px] sm:min-h-0 sm:h-9 whitespace-nowrap disabled:opacity-50 disabled:cursor-not-allowed"
								>
									<Wrench className="h-4 w-4" />
									Patch selected ({picked.length})
								</button>
							)}
							<ClearFilters
								show={filtersActive}
								onClear={() => {
									setSearch("");
									params.set(NO_FILTERS);
								}}
							/>
						</div>
					</div>
				</div>
			)}
			<div className="card min-h-0 flex-1 px-3 pt-3 pb-2 flex flex-col">
				<FitTable
					areaRef={areaRef}
					pageSize={pageSize}
					label="Actions"
					columns={columns}
					dropsColumns={choice.isDefault}
					rows={shown}
					rowLabel={(r) => r.title}
					total={filtered.length}
					page={params.page}
					onPage={params.setPage}
					one="action"
					many="actions"
					sort={params.sort}
					onSort={params.onSort}
					selection={selection}
					onOpen={(r) => open(r.id)}
					openKey={openRow?.id}
					rowAction={(r) => (
						<ActionButton row={r} actions={todo} onOpen={(x) => open(x.id)} />
					)}
					renderCard={(r, parts) => (
						<ActionMobileCard row={r} {...parts} onOpen={(x) => open(x.id)} />
					)}
				>
					{state}
				</FitTable>
			</div>
			{openRow && (
				<ActionPanel
					row={openRow}
					onClose={() => open(null)}
					canPatch={todo.canPatch}
					canReboot={todo.canReboot}
					patching={todo.patching}
					onPatch={(r) => {
						open(null);
						todo.patch([r]);
					}}
					onReboot={(r) => {
						open(null);
						todo.reboot(r);
					}}
					scope={scope}
					onOpenCve={onViewCve}
					onViewCves={(name) => onViewCves(name, scope)}
				/>
			)}
		</>
	);
};

export default ActionsTab;

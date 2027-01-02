import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { ArrowUpRight, History, ScanSearch, Search } from "lucide-react";
import { useCallback, useMemo, useRef } from "react";
import { Link } from "react-router-dom";
import FitTable, { useTableRows } from "../../components/ui/FitTable";
import InfoTooltip from "../../components/ui/InfoTooltip";
import LoadingBlock from "../../components/ui/LoadingBlock";
import { useColumnChoice } from "../../hooks/useColumnChoice";
import { formatDate } from "../../utils/api";
import { useInWorkspace } from "../msp/workspaces/useInWorkspace";
import {
	ClearFilters,
	ColumnsButton,
	HostScopeSelect,
	ListSelect,
	listFilter,
} from "./listControls";
import SidePanel, { usePanelSteps } from "./SidePanel";
import {
	EmptyState,
	ErrorPanel,
	RelativeTime,
	SearchBox,
	ShortTime,
	useUrlSearch,
} from "./shared";
import { useListParams } from "./useListParams";
import { asItems, vulnAPI, vulnKeys } from "./vulnApi";
import {
	atLeast,
	foundNothingKnown,
	isScanActive,
	pct,
	scanErrorText,
	scanStatusBadge,
} from "./vulnUtils";

const ABOUT =
	"Each scan sends only packages that were not matched in the last 24 hours. Cache hits are answered from the stored results.";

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

const STATUS_FILTERS = [
	{ value: "completed", label: "Completed" },
	{ value: "partial", label: "Partial" },
	{ value: "failed", label: "Failed" },
	{ value: "matching", label: "Running" },
	{ value: "superseded", label: "Superseded" },
];
const FILTERS = ["search", "status", "host_id", "group_id"];

const cvesFound = (s) =>
	foundNothingKnown(s) && !isScanActive(s)
		? "-"
		: s.cves_found == null
			? "-"
			: atLeast(s.cves_found, s.items_cut > 0);

const itemsText = (s) =>
	[
		(Number(s.items_sent) || 0).toLocaleString("en-GB"),
		s.items_total
			? `of ${Number(s.items_total).toLocaleString("en-GB")}`
			: null,
		Number(s.items_unanswered) > 0
			? `(${Number(s.items_unanswered).toLocaleString("en-GB")} unanswered)`
			: null,
	]
		.filter(Boolean)
		.join(" ");

const StatusCell = ({ scan }) => {
	const st = scanStatusBadge(scan.status);
	return <span className={st.badge}>{st.label}</span>;
};

const scanColumns = (noteOf) => [
	{
		id: "host",
		label: "Host",
		sort: "host",
		min: 180,
		text: (s) => s.hostname,
		cell: (s) => (
			<Link
				to={`/hosts/${s.host_id}?tab=vulnerabilities`}
				className="font-mono text-primary-700 dark:text-primary-300 hover:underline"
			>
				{s.hostname || s.host_id}
			</Link>
		),
	},
	{
		id: "started",
		label: "Started",
		sort: "started",
		width: 116,
		opens: true,
		cell: (s) => <ShortTime value={s.started_at} fallback="-" />,
	},
	{
		id: "duration",
		label: "Duration",
		sort: "duration",
		width: 96,
		drop: 2,
		className: "tabular-nums",
		cell: (s) => duration(s) || "-",
	},
	{
		id: "status",
		label: "Status",
		sort: "status",
		width: 112,
		cell: (s) => <StatusCell scan={s} />,
	},
	{
		id: "trigger",
		label: "Trigger",
		width: 86,
		drop: 1,
		cell: (s) => triggerLabel(s.trigger),
	},
	{
		id: "items",
		label: "Items looked up",
		width: 140,
		drop: 4,
		className: "tabular-nums",
		text: itemsText,
		cell: itemsText,
	},
	{
		id: "cache",
		label: "Cache hits",
		width: 104,
		drop: 3,
		className: "tabular-nums",
		cell: cacheText,
	},
	{
		id: "cves",
		label: "CVEs found",
		sort: "cves",
		width: 108,
		className: "tabular-nums",
		cell: cvesFound,
	},
	{
		id: "note",
		label: "Note",
		min: 130,
		text: noteOf,
		cell: (s) => (
			<span className="text-xs text-warning-700 dark:text-warning-300">
				{noteOf(s)}
			</span>
		),
	},
];

const ScanPanel = ({ scan, note, onClose }) => (
	<SidePanel
		title={`Scan of ${scan.hostname || scan.host_id}`}
		closeLabel="Close scan details"
		onClose={onClose}
		badges={<StatusCell scan={scan} />}
	>
		{note && (
			<p className="text-sm text-warning-700 dark:text-warning-300 [overflow-wrap:anywhere]">
				{note}
			</p>
		)}
		<dl className="grid grid-cols-2 gap-3 text-sm">
			{[
				["Started", scan.started_at ? formatDate(scan.started_at) : "-"],
				["Duration", duration(scan) || "-"],
				["Trigger", triggerLabel(scan.trigger)],
				["CVEs found", cvesFound(scan)],
				["Items looked up", itemsText(scan)],
				["Cache hits", cacheText(scan)],
			].map(([label, value]) => (
				<div key={label}>
					<dt className="text-xs text-secondary-500 dark:text-white/70">
						{label}
					</dt>
					<dd className="text-secondary-900 dark:text-white">{value}</dd>
				</div>
			))}
		</dl>
		<p className="text-sm text-secondary-600 dark:text-white/80">{ABOUT}</p>
		<Link
			to={`/hosts/${scan.host_id}?tab=vulnerabilities`}
			className="btn-outline gap-2 min-h-[44px] sm:min-h-[36px]"
		>
			Open host
			<ArrowUpRight className="h-4 w-4" />
		</Link>
	</SidePanel>
);

const ScanMobileCard = ({ scan: s, note, onOpen }) => (
	<div className="space-y-2">
		<div className="flex items-center justify-between gap-2">
			<Link
				to={`/hosts/${s.host_id}?tab=vulnerabilities`}
				className="font-mono text-base font-semibold text-primary-700 dark:text-primary-300 min-h-[44px] flex items-center"
			>
				{s.hostname || s.host_id}
			</Link>
			<StatusCell scan={s} />
		</div>
		<button
			type="button"
			onClick={() => onOpen(s.id)}
			className="block w-full text-left text-sm text-secondary-600 dark:text-white/80 min-h-[44px]"
		>
			<RelativeTime value={s.started_at} fallback="-" />
			{duration(s) ? `, took ${duration(s)}` : ""}
			<span className="block text-xs">
				{itemsText(s)} looked up, {cvesFound(s)} CVEs
			</span>
			{note && (
				<span className="block text-xs text-warning-700 dark:text-warning-300 [overflow-wrap:anywhere]">
					{note}
				</span>
			)}
		</button>
	</div>
);

const ScansTab = ({ canManage, readOnly, onScan, scanning }) => {
	const params = useListParams({ ascending: ["host", "status"] });
	const [search, setSearch] = useUrlSearch("search");
	const areaRef = useRef(null);
	const pageSize = useTableRows(areaRef);
	const provider = useInWorkspace();
	const noteOf = useCallback(
		(s) => scanErrorText(s, { provider, canScan: canManage }),
		[provider, canManage],
	);
	const columns = useMemo(() => scanColumns(noteOf), [noteOf]);
	const choice = useColumnChoice("vuln-scans", columns);
	const query = {
		search: params.get("search") || undefined,
		status: params.get("status") || undefined,
		host_id: params.get("host_id") || undefined,
		group_id: params.get("group_id") || undefined,
		sort: params.sort?.field,
		order: params.sort?.order,
		page: params.page,
		page_size: pageSize,
	};
	const { data, error, refetch, isPlaceholderData } = useQuery({
		queryKey: vulnKeys.scanPage(query),
		queryFn: () => vulnAPI.getScans(query),
		placeholderData: keepPreviousData,
		enabled: Boolean(pageSize),
		refetchInterval: (q) =>
			asItems(q.state.data).some(isScanActive) ? 5000 : false,
	});
	const rows = asItems(data).slice(0, pageSize || undefined);
	const total = data?.total ?? rows.length;
	const filtersActive = FILTERS.some((k) => params.get(k));
	const openRow = rows.find((s) => s.id === params.get("scan"));
	const open = (id) => params.openPanel("scan", id);

	usePanelSteps({
		openKey: openRow?.id,
		keys: rows.map((s) => s.id),
		page: params.page,
		pages: Math.max(1, Math.ceil(total / (pageSize || 1))),
		onPage: params.setPage,
		onOpen: open,
	});

	const statusFilter = {
		...listFilter(
			params,
			"status",
			STATUS_FILTERS.map((s) => s.value),
			(v) => STATUS_FILTERS.find((s) => s.value === v)?.label ?? v,
		),
	};

	let state = null;
	if (error && !total) state = <ErrorPanel error={error} onRetry={refetch} />;
	else if (!data || (isPlaceholderData && total === 0))
		state = <LoadingBlock />;
	else if (total === 0)
		state = filtersActive ? (
			<EmptyState icon={Search} title="No scans match your filters" />
		) : (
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
		);

	return (
		<>
			<div className="card flex-shrink-0 px-3 py-2.5 flex flex-col sm:flex-row sm:flex-wrap gap-2 sm:items-center">
				<div className="flex sm:min-w-[14rem] flex-1">
					<SearchBox
						value={search}
						onChange={setSearch}
						placeholder="Search hosts"
						compact
					/>
				</div>
				<div className="grid grid-cols-2 gap-2 sm:contents">
					<ListSelect
						label="Status"
						all="Any status"
						values={params.list("status")}
						options={STATUS_FILTERS}
						onChange={(status) => params.set({ status })}
					/>
					<HostScopeSelect params={params} />
					<ColumnsButton choice={choice} />
					<InfoTooltip label="About the scans" content={ABOUT} />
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
					label="Scans"
					columns={choice.visible.map((c) =>
						c.id === "status" ? { ...c, filter: statusFilter } : c,
					)}
					dropsColumns={choice.isDefault}
					rows={rows}
					total={total}
					page={params.page}
					onPage={params.setPage}
					one="scan"
					many="scans"
					sort={params.sort}
					onSort={params.onSort}
					onOpen={(s) => open(s.id)}
					openKey={openRow?.id}
					busy={isPlaceholderData}
					renderCard={(s) => (
						<ScanMobileCard scan={s} note={noteOf(s)} onOpen={open} />
					)}
				>
					{state}
				</FitTable>
			</div>
			{openRow && (
				<ScanPanel
					scan={openRow}
					note={noteOf(openRow)}
					onClose={() => open(null)}
				/>
			)}
		</>
	);
};

export default ScansTab;

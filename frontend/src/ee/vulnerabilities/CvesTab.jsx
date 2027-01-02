import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Bug, ScanSearch, Search, X } from "lucide-react";
import { useRef } from "react";
import FitTable, { useTableRows } from "../../components/ui/FitTable";
import LoadingBlock from "../../components/ui/LoadingBlock";
import { useColumnChoice } from "../../hooks/useColumnChoice";
import { formatDateOnly } from "../../utils/api";
import { useClientMode } from "../msp/useClientMode";
import { FIX_FILTER_STATES, fixLabel, statusQuery } from "./fixState";
import {
	ClearFilters,
	ColumnsButton,
	FilterToggle,
	FixSelect,
	HostScopeSelect,
	listFilter,
	ROW_BUTTON,
	SeveritySelect,
	severityFilter,
} from "./listControls";
import { usePanelSteps } from "./SidePanel";
import {
	EarlierMark,
	EarlierText,
	EmptyState,
	ErrorPanel,
	KevBadge,
	KevMark,
	SearchBox,
	SeverityBadge,
	StatusBadge,
	useUrlSearch,
} from "./shared";
import { useListParams } from "./useListParams";
import { useNothingChecked, useVulnCoverage } from "./useVulnCoverage";
import { asItems, vulnAPI, vulnKeys } from "./vulnApi";
import {
	firstSentence,
	formatCvss,
	formatEpss,
	LOWER_LIMIT_TEXT,
} from "./vulnUtils";

const FILTERS = [
	"search",
	"severity",
	"status",
	"kev",
	"exploit",
	"exposed",
	"host_id",
	"group_id",
	"package",
];
const ASCENDING = ["cve", "package"];

export const cveQueryParams = (params) => {
	const flag = (key) => (params.get(key) === "1" ? "true" : undefined);
	return {
		search: params.get("search") || undefined,
		severity: params.get("severity") || undefined,
		status: statusQuery(params.list("status")),
		kev: flag("kev"),
		exploit: flag("exploit"),
		exposed: flag("exposed"),
		host_id: params.get("host_id") || undefined,
		group_id: params.get("group_id") || undefined,
		package: params.get("package") || undefined,
		sort: params.sort?.field,
		order: params.sort?.order,
		page: params.page,
	};
};

const hostLabel = (row) => {
	const hosts = row.hosts || [];
	const n = row.hosts_count ?? hosts.length;
	if (n === 1 && hosts[0]?.hostname) return hosts[0].hostname;
	return `${n.toLocaleString("en-GB")} ${n === 1 ? "host" : "hosts"}`;
};

const packageNames = (row) =>
	(row.packages || []).map((p) => (typeof p === "string" ? p : p?.name));

const packagesLabel = (row) => {
	const names = packageNames(row);
	if (names.length <= 2) return names.join(", ");
	return `${names.slice(0, 2).join(", ")} +${names.length - 2}`;
};

const publishedText = (row) =>
	row.published ? formatDateOnly(row.published) : "-";

const COLUMNS = [
	{
		id: "cve",
		label: "CVE",
		sort: "cve",
		width: 178,
		text: (r) => r.id,
		opens: true,
		cell: (r) => <span className="font-mono">{r.id}</span>,
		after: (r) => (
			<>
				{r.kev && (
					<span className="ml-1.5 inline-flex flex-shrink-0">
						<KevMark />
					</span>
				)}
				<EarlierMark row={r} />
			</>
		),
	},
	{
		id: "summary",
		label: "What it is",
		min: 160,
		text: (r) => firstSentence(r.summary),
		cell: (r) => (
			<span className="text-secondary-600 dark:text-white/80">
				{r.summary ? firstSentence(r.summary) : "No summary yet"}
			</span>
		),
	},
	{
		id: "severity",
		label: "Severity",
		sort: "severity",
		width: 118,
		cell: (r) => <SeverityBadge severity={r.severity} />,
	},
	{
		id: "cvss",
		label: "CVSS",
		sort: "cvss",
		width: 72,
		className: "tabular-nums",
		cell: (r) => formatCvss(r.cvss),
	},
	{
		id: "epss",
		label: "EPSS",
		title: "How likely it is to be exploited in the next 30 days",
		sort: "epss",
		width: 70,
		drop: 1,
		className: "tabular-nums",
		cell: (r) => formatEpss(r.epss),
	},
	{
		id: "exploit",
		label: "Exploit",
		width: 84,
		hidden: true,
		cell: (r) => (r.has_exploit ? "Public" : "-"),
	},
	{
		id: "published",
		label: "Published",
		sort: "published",
		width: 112,
		hidden: true,
		cell: publishedText,
	},
	{
		id: "packages",
		label: "Packages",
		sort: "package",
		width: 130,
		drop: 2,
		className: "font-mono text-xs",
		text: (r) => packageNames(r).join(", "),
		cell: packagesLabel,
	},
	{
		id: "hosts",
		label: "Hosts",
		sort: "hosts",
		width: 124,
		drop: 3,
		text: (r) => (r.hosts || []).map((h) => h.hostname).join(", "),
		cell: hostLabel,
	},
	{
		id: "fix",
		label: "Fix",
		sort: "fix",
		width: 162,
		cell: (r) => <StatusBadge status={r.status} />,
	},
];

const FilterChip = ({ label, onClear, clearLabel }) => (
	<span className="badge-primary gap-1 max-w-full">
		<span className="truncate">{label}</span>
		<button
			type="button"
			onClick={onClear}
			aria-label={clearLabel}
			className="ml-1 rounded hover:bg-primary-200 dark:hover:bg-primary-800"
		>
			<X className="h-3 w-3" />
		</button>
	</span>
);

const CveMobileCard = ({ row, action, onOpen }) => (
	<>
		<button
			type="button"
			onClick={() => onOpen(row.id)}
			className="w-full text-left"
		>
			<span className="flex items-center justify-between gap-2">
				<span className="font-mono text-base font-semibold text-primary-700 dark:text-primary-300">
					{row.id}
				</span>
				<SeverityBadge severity={row.severity} />
			</span>
			<span className="mt-2 flex flex-wrap gap-2">
				<KevBadge kev={row.kev} />
				<StatusBadge status={row.status} />
			</span>
			{row.summary && (
				<span className="mt-2 block text-sm text-secondary-600 dark:text-white/80">
					{firstSentence(row.summary)}
				</span>
			)}
		</button>
		<div className="mt-3 pt-3 border-t border-secondary-200 dark:border-secondary-600 flex items-center justify-between gap-3">
			<span className="min-w-0 text-xs text-secondary-600 dark:text-white/80 [overflow-wrap:anywhere]">
				CVSS {formatCvss(row.cvss)}, EPSS {formatEpss(row.epss)}
				<br />
				<span className="font-mono">{packagesLabel(row)}</span>,{" "}
				{hostLabel(row)}
				<EarlierText row={row} />
			</span>
			{action}
		</div>
	</>
);

const CvesTab = ({ onOpenCve, hostName, onPatchCve, patching }) => {
	const params = useListParams({ ascending: ASCENDING });
	const clientMode = useClientMode();
	const coverage = useVulnCoverage();
	const nothingChecked = useNothingChecked();
	const [search, setSearch] = useUrlSearch("search");
	const areaRef = useRef(null);
	const pageSize = useTableRows(areaRef);
	const choice = useColumnChoice("vuln-cves", COLUMNS);
	const query = { ...cveQueryParams(params), page_size: pageSize };

	const { data, error, refetch, isPlaceholderData } = useQuery({
		queryKey: vulnKeys.cves(query),
		queryFn: () => vulnAPI.getCves(query),
		placeholderData: keepPreviousData,
		enabled: Boolean(pageSize),
	});
	const rows = asItems(data).slice(0, pageSize || undefined);
	const total = data?.total ?? rows.length;
	const filtersActive = FILTERS.some((k) => params.get(k));

	usePanelSteps({
		openKey: params.get("cve"),
		keys: rows.map((r) => r.id),
		page: params.page,
		pages: Math.max(1, Math.ceil(total / (pageSize || 1))),
		onPage: params.setPage,
		onOpen: onOpenCve,
	});

	const filters = {
		severity: severityFilter(params, [
			"critical",
			"high",
			"medium",
			"low",
			"unknown",
		]),
		fix: listFilter(params, "status", FIX_FILTER_STATES, fixLabel),
	};
	const columns = choice.visible.map((c) =>
		filters[c.id] ? { ...c, filter: filters[c.id] } : c,
	);

	let state = null;
	if (error && !total) state = <ErrorPanel error={error} onRetry={refetch} />;
	else if (!data || (isPlaceholderData && total === 0))
		state = <LoadingBlock />;
	else if (total === 0)
		state = filtersActive ? (
			<EmptyState icon={Search} title="No CVEs match your filters">
				Try adjusting your search terms or filters.
			</EmptyState>
		) : (
			<EmptyState
				icon={nothingChecked ? ScanSearch : Bug}
				title={
					nothingChecked
						? "Not checked yet"
						: data.counts_incomplete
							? "No CVEs found so far"
							: "No open CVEs"
				}
				note={coverage}
			>
				{nothingChecked
					? null
					: data.counts_incomplete
						? LOWER_LIMIT_TEXT
						: "No installed package matches a known vulnerability."}
			</EmptyState>
		);

	const toggle = (key) =>
		params.set({ [key]: params.get(key) === "1" ? null : "1" });
	const host = params.get("host_id");
	const packageName = params.get("package");

	return (
		<>
			<div className="card flex-shrink-0 px-3 py-2.5 flex flex-col gap-2.5">
				<div className="flex flex-col sm:flex-row sm:flex-wrap gap-2 sm:items-center">
					<div className="flex sm:min-w-[20rem] flex-1">
						<SearchBox
							value={search}
							onChange={setSearch}
							placeholder="Search CVE, package or host"
							compact
						/>
					</div>
					<div className="grid grid-cols-2 gap-2 sm:contents">
						<SeveritySelect params={params} unknown />
						<FixSelect params={params} />
						{!clientMode && (
							<HostScopeSelect
								params={params}
								all="All hosts"
								className="sm:max-w-[10rem]"
							/>
						)}
						<div className="col-span-2 flex flex-wrap items-center gap-2">
							<FilterToggle
								on={params.get("exploit") === "1"}
								onClick={() => toggle("exploit")}
							>
								Exploit public
							</FilterToggle>
							<FilterToggle
								on={params.get("kev") === "1"}
								onClick={() => toggle("kev")}
							>
								Known exploited
							</FilterToggle>
							<FilterToggle
								on={params.get("exposed") === "1"}
								onClick={() => toggle("exposed")}
							>
								On an open port
							</FilterToggle>
							<ColumnsButton choice={choice} iconOnly />
							{host && (
								<FilterChip
									label={`Host: ${hostName || host}`}
									onClear={() => params.set({ host_id: null })}
									clearLabel="Clear host filter"
								/>
							)}
							{packageName && (
								<FilterChip
									label={`Package: ${packageName}`}
									onClear={() => params.set({ package: null })}
									clearLabel="Clear package filter"
								/>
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
				</div>
			</div>
			<div className="card min-h-0 flex-1 px-3 pt-3 pb-2 flex flex-col">
				<FitTable
					areaRef={areaRef}
					pageSize={pageSize}
					label="CVEs"
					columns={columns}
					dropsColumns={choice.isDefault}
					rows={rows}
					rowLabel={(r) => r.id}
					total={total}
					moreThan={data?.counts_incomplete ? LOWER_LIMIT_TEXT : undefined}
					page={params.page}
					onPage={params.setPage}
					one="CVE"
					many="CVEs"
					sort={params.sort}
					onSort={params.onSort}
					onOpen={(r) => onOpenCve(r.id)}
					openKey={params.get("cve")}
					busy={isPlaceholderData}
					actionWidth={84}
					rowAction={(r) =>
						onPatchCve && r.can_patch ? (
							<button
								type="button"
								onClick={() => onPatchCve(r.id)}
								disabled={patching || isPlaceholderData}
								aria-label={`Patch ${r.id}`}
								className={`btn-primary ${ROW_BUTTON}`}
							>
								Patch
							</button>
						) : (
							<button
								type="button"
								onClick={() => onOpenCve(r.id)}
								aria-haspopup="dialog"
								aria-label={`Details of ${r.id}`}
								className={`btn-outline ${ROW_BUTTON}`}
							>
								Details
							</button>
						)
					}
					renderCard={(r, { action }) => (
						<CveMobileCard row={r} action={action} onOpen={onOpenCve} />
					)}
				>
					{state}
				</FitTable>
			</div>
		</>
	);
};

export default CvesTab;

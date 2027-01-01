import { useQuery } from "@tanstack/react-query";
import { Package, ScanSearch, Search, Wrench } from "lucide-react";
import { useMemo, useRef, useState } from "react";
import FitTable, { useTableRows } from "../../components/ui/FitTable";
import LoadingBlock from "../../components/ui/LoadingBlock";
import { useColumnChoice } from "../../hooks/useColumnChoice";
import { fixLabel, packageFixState } from "./fixState";
import { LimitTip } from "./limitTips";
import {
	ClearFilters,
	ColumnsButton,
	FixSelect,
	listFilter,
	ROW_BUTTON,
	SeveritySelect,
	severityFilter,
	toggleKeys,
} from "./listControls";
import PackagePanel from "./PackagePanel";
import { usePanelSteps } from "./SidePanel";
import {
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
import {
	atLeast,
	LOWER_LIMIT_TEXT,
	packageLimitText,
	severityRank,
} from "./vulnUtils";

const SORTS = {
	name: (p) => p.name,
	severity: (p) => severityRank(p.max_severity),
	cves: (p) => Number(p.cves) || 0,
	critical: (p) => (Number(p.critical) || 0) * 1e6 + (Number(p.high) || 0),
	kev: (p) => Number(p.kev) || 0,
	hosts: (p) => Number(p.hosts) || 0,
	fix: (p) => p.fix,
};
const FILTERS = ["q", "severity", "status"];

const count = (n) => (Number(n) || 0).toLocaleString("en-GB");
const binariesOf = (p) => (p.binaries || []).filter(Boolean).join(", ");

const shownVersion = (p) => p.offered_fix_version || p.fix_version;

const PackageCount = ({ pkg, keys }) => (
	<span>
		{keys.map((k) => atLeast(pkg[k], pkg.counts_incomplete)).join(" / ")}
	</span>
);

const COLUMNS = [
	{
		id: "name",
		label: "Package",
		sort: "name",
		min: 180,
		text: (p) => p.name,
		opens: true,
		cell: (p) => <span className="font-mono">{p.name}</span>,
		after: (p) => (
			<>
				<EarlierMark row={p} />
				<LimitTip text={packageLimitText(p)} />
			</>
		),
	},
	{
		id: "binaries",
		label: "Binary packages",
		min: 160,
		hidden: true,
		className: "font-mono text-xs",
		text: binariesOf,
		cell: (p) => binariesOf(p) || "-",
	},
	{
		id: "severity",
		label: "Worst",
		sort: "severity",
		width: 110,
		cell: (p) => <SeverityBadge severity={p.max_severity} />,
	},
	{
		id: "cves",
		label: "CVEs",
		sort: "cves",
		width: 84,
		className: "tabular-nums",
		cell: (p) => <PackageCount pkg={p} keys={["cves"]} />,
	},
	{
		id: "critical",
		label: "Critical / high",
		sort: "critical",
		width: 128,
		drop: 2,
		className: "tabular-nums",
		cell: (p) => <PackageCount pkg={p} keys={["critical", "high"]} />,
	},
	{
		id: "kev",
		label: "Exploited",
		title: "CVEs known to be exploited",
		sort: "kev",
		width: 100,
		hidden: true,
		className: "tabular-nums",
		cell: (p) => <PackageCount pkg={p} keys={["kev"]} />,
	},
	{
		id: "hosts",
		label: "Hosts",
		sort: "hosts",
		width: 84,
		className: "tabular-nums",
		cell: (p) => count(p.hosts),
	},
	{
		id: "fixed_in",
		label: "Fixed in",
		width: 190,
		drop: 1,
		className: "font-mono text-xs",
		text: shownVersion,
		cell: (p) => shownVersion(p) || "-",
	},
	{
		id: "fix",
		label: "Fix",
		sort: "fix",
		width: 168,
		cell: (p) => <StatusBadge status={p.fix} />,
	},
];

const PackageMobileCard = ({ row, select, action, onOpen }) => (
	<>
		<div className="flex items-start gap-2">
			{select}
			<button
				type="button"
				onClick={() => onOpen(row.name)}
				className="min-w-0 flex-1 text-left"
			>
				<span className="block font-mono text-base font-semibold text-primary-700 dark:text-primary-300 [overflow-wrap:anywhere]">
					{row.name}
				</span>
				<span className="mt-2 flex flex-wrap gap-1.5">
					<SeverityBadge severity={row.max_severity} />
					<KevBadge kev={row.kev > 0} />
					<StatusBadge status={row.fix} />
				</span>
			</button>
		</div>
		<div className="mt-3 pt-3 border-t border-secondary-200 dark:border-secondary-600 flex items-center justify-between gap-3">
			<span className="min-w-0 text-sm text-secondary-600 dark:text-white/80 [overflow-wrap:anywhere]">
				<PackageCount pkg={row} keys={["cves"]} />{" "}
				{row.cves === 1 && !row.counts_incomplete ? "CVE" : "CVEs"},{" "}
				{count(row.hosts)} {row.hosts === 1 ? "host" : "hosts"}
				<LimitTip text={packageLimitText(row)} />
				{shownVersion(row) && (
					<span className="block font-mono text-xs">{shownVersion(row)}</span>
				)}
				<EarlierText row={row} />
			</span>
			{action}
		</div>
	</>
);

const PackagesTab = ({ todo, onViewCves, onViewCve }) => {
	const params = useListParams({ ascending: ["name"] });
	const [search, setSearch, urlSearch] = useUrlSearch("q");
	const [chosen, setChosen] = useState(() => new Set());
	const areaRef = useRef(null);
	const pageSize = useTableRows(areaRef);
	const coverage = useVulnCoverage();
	const nothingChecked = useNothingChecked();
	const incomplete = useCountsIncomplete();
	const choice = useColumnChoice("vuln-packages", COLUMNS);
	const { data, isLoading, error, refetch } = useQuery({
		queryKey: vulnKeys.packages,
		queryFn: vulnAPI.getPackages,
	});

	const rows = useMemo(
		() => (data || []).map((p) => ({ ...p, fix: packageFixState(p) })),
		[data],
	);
	const q = urlSearch.toLowerCase();
	const severity = params.get("severity");
	const status = params.get("status");
	const field = params.sort?.field;
	const order = params.sort?.order;
	const filtered = useMemo(() => {
		const has = (value, list) => !list || list.split(",").includes(value);
		const kept = rows.filter(
			(p) =>
				(!q || `${p.name} ${binariesOf(p)}`.toLowerCase().includes(q)) &&
				has(p.max_severity, severity) &&
				has(p.fix, status),
		);
		return SORTS[field] ? sortRows(kept, SORTS[field], order) : kept;
	}, [rows, q, severity, status, field, order]);

	const size = pageSize || 1;
	const shown = filtered.slice((params.page - 1) * size, params.page * size);
	const openRow = todo && rows.find((p) => p.name === params.get("package"));
	const open = (name) =>
		todo ? params.openPanel("package", name) : name && onViewCves(name);

	usePanelSteps({
		openKey: params.get("cve") ? null : openRow?.name,
		keys: shown.map((p) => p.name),
		page: params.page,
		pages: Math.max(1, Math.ceil(filtered.length / size)),
		onPage: params.setPage,
		onOpen: open,
	});

	const canPatch = (p) =>
		Boolean(todo?.canPatch) &&
		(p.can_patch ?? (p.fix === "fixable" && Number(p.fixable) > 0));
	const picked = filtered.filter((p) => chosen.has(p.name) && canPatch(p));
	const filtersActive = FILTERS.some((k) => params.get(k));
	const filters = {
		severity: severityFilter(params),
		fix: listFilter(
			params,
			"status",
			[...new Set(rows.map((p) => p.fix))],
			fixLabel,
		),
	};
	const columns = choice.visible.map((c) =>
		filters[c.id] ? { ...c, filter: filters[c.id] } : c,
	);

	let state = null;
	if (error && rows.length === 0)
		state = <ErrorPanel error={error} onRetry={refetch} />;
	else if (isLoading || !data) state = <LoadingBlock />;
	else if (rows.length === 0)
		state = (
			<EmptyState
				icon={nothingChecked ? ScanSearch : Package}
				title={
					nothingChecked
						? "Not checked yet"
						: incomplete
							? "No CVEs found so far"
							: "No vulnerable packages"
				}
				note={coverage}
			>
				{nothingChecked
					? null
					: incomplete
						? LOWER_LIMIT_TEXT
						: "No installed package matches a known vulnerability."}
			</EmptyState>
		);
	else if (filtered.length === 0)
		state = <EmptyState icon={Search} title="No packages match your filters" />;

	return (
		<>
			<div className="card flex-shrink-0 px-3 py-2.5 flex flex-col sm:flex-row sm:flex-wrap gap-2 sm:items-center">
				<div className="flex sm:min-w-[16rem] flex-1">
					<SearchBox
						value={search}
						onChange={setSearch}
						placeholder="Search packages"
						compact
					/>
				</div>
				<div className="grid grid-cols-2 sm:flex sm:items-center gap-2">
					<SeveritySelect params={params} />
					<FixSelect params={params} />
					<ColumnsButton choice={choice} />
					{todo?.canPatch && (
						<button
							type="button"
							onClick={() => todo.patchPackages(picked.map((p) => p.name))}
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
							params.set(Object.fromEntries(FILTERS.map((k) => [k, null])));
						}}
					/>
				</div>
			</div>
			<div className="card min-h-0 flex-1 px-3 pt-3 pb-2 flex flex-col">
				<FitTable
					areaRef={areaRef}
					pageSize={pageSize}
					label="Packages"
					columns={columns}
					dropsColumns={choice.isDefault}
					rows={shown}
					rowKey={(p) => p.name}
					rowLabel={(p) => p.name}
					total={filtered.length}
					page={params.page}
					onPage={params.setPage}
					one="package"
					many="packages"
					sort={params.sort}
					onSort={params.onSort}
					selection={
						todo?.canPatch
							? { keys: chosen, can: canPatch, set: toggleKeys(setChosen) }
							: undefined
					}
					onOpen={(p) => open(p.name)}
					openKey={openRow?.name}
					actionWidth={84}
					rowAction={(p) =>
						canPatch(p) ? (
							<button
								type="button"
								onClick={() => todo.patchPackages([p.name])}
								disabled={todo.patching}
								aria-label={`Patch ${p.name}`}
								className={`btn-primary ${ROW_BUTTON}`}
							>
								Patch
							</button>
						) : (
							<button
								type="button"
								onClick={() => open(p.name)}
								aria-label={`${todo ? "See why" : "CVEs"}: ${p.name}`}
								className={`btn-outline ${ROW_BUTTON}`}
							>
								{todo ? (p.fix === "fixable" ? "Details" : "See why") : "CVEs"}
							</button>
						)
					}
					renderCard={(p, parts) => (
						<PackageMobileCard row={p} {...parts} onOpen={open} />
					)}
				>
					{state}
				</FitTable>
			</div>
			{openRow && (
				<PackagePanel
					pkg={openRow}
					canPatch={canPatch(openRow)}
					patching={todo.patching}
					onClose={() => open(null)}
					onPatch={() => {
						open(null);
						todo.patchPackages([openRow.name]);
					}}
					onOpenCve={onViewCve}
					onViewCves={onViewCves}
				/>
			)}
		</>
	);
};

export default PackagesTab;

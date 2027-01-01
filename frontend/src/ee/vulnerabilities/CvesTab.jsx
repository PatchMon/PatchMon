import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Bug, Search, X } from "lucide-react";
import { useSearchParams } from "react-router-dom";
import LoadingBlock from "../../components/ui/LoadingBlock";
import TableShell from "../../components/ui/TableShell";
import {
	EmptyState,
	ErrorPanel,
	ExploitBadge,
	KevBadge,
	Pager,
	ROW_CLASS,
	SELECT_CLASS,
	SearchBox,
	SeverityBadge,
	StatusBadge,
	TABLE_CLASS,
	TBODY_CLASS,
	TD_CLASS,
	TH_CLASS,
	THEAD_CLASS,
	useUrlSearch,
} from "./shared";
import { useNothingChecked, useVulnCoverage } from "./useVulnCoverage";
import { asItems, vulnAPI, vulnKeys } from "./vulnApi";
import {
	firstSentence,
	formatCvss,
	formatEpss,
	SEVERITIES,
	SEVERITY_META,
	STATUS_META,
} from "./vulnUtils";

const PAGE_SIZE = 50;

export const FILTER_PARAMS = [
	"search",
	"severity",
	"status",
	"kev",
	"host_id",
	"page",
];

export const cveQueryParams = (sp) => {
	const status = sp.get("status") || undefined;
	return {
		search: sp.get("search") || undefined,
		severity: sp.get("severity") || undefined,
		status,
		fixable:
			status === "fixable" ? "true" : status === "no_fix" ? "false" : undefined,
		kev: sp.get("kev") === "1" ? "true" : undefined,
		host_id: sp.get("host_id") || undefined,
		page: Number(sp.get("page")) || 1,
		page_size: PAGE_SIZE,
	};
};

const hostLabel = (row) => {
	const hosts = row.hosts || [];
	const n = row.hosts_count ?? hosts.length;
	if (n === 1 && hosts[0]?.hostname) return hosts[0].hostname;
	return `${n} ${n === 1 ? "host" : "hosts"}`;
};

const packagesLabel = (row) => {
	const pk = (row.packages || []).map((p) =>
		typeof p === "string" ? p : p?.name,
	);
	if (pk.length <= 2) return pk.join(", ");
	return `${pk.slice(0, 2).join(", ")} +${pk.length - 2}`;
};

const CvesTab = ({ onOpenCve, hostName }) => {
	const [sp, setSp] = useSearchParams();
	const coverage = useVulnCoverage();
	const nothingChecked = useNothingChecked();
	const [search, setSearch] = useUrlSearch("search");
	const params = cveQueryParams(sp);

	const setParam = (key, value) =>
		setSp(
			(prev) => {
				const next = new URLSearchParams(prev);
				if (
					value === undefined ||
					value === null ||
					value === "" ||
					value === "all"
				) {
					next.delete(key);
				} else {
					next.set(key, String(value));
				}
				if (key !== "page") next.delete("page");
				return next;
			},
			{ replace: true },
		);

	const { data, isLoading, error, refetch, isFetching } = useQuery({
		queryKey: vulnKeys.cves(params),
		queryFn: () => vulnAPI.getCves(params),
		placeholderData: keepPreviousData,
	});
	const rows = asItems(data);
	const total = data?.total ?? rows.length;
	const filtersActive = FILTER_PARAMS.some((k) => k !== "page" && sp.get(k));

	const clearAll = () =>
		setSp(
			(prev) => {
				const next = new URLSearchParams(prev);
				for (const k of FILTER_PARAMS) next.delete(k);
				return next;
			},
			{ replace: true },
		);

	return (
		<div className="card p-4 sm:p-6 flex flex-col gap-4">
			<div className="flex flex-col lg:flex-row gap-3">
				<SearchBox
					value={search}
					onChange={setSearch}
					placeholder="Search CVE ID, package or summary"
				/>
				<div className="grid grid-cols-2 sm:flex gap-2">
					<select
						className={SELECT_CLASS}
						value={sp.get("severity") || "all"}
						onChange={(e) => setParam("severity", e.target.value)}
						aria-label="Severity"
					>
						<option value="all">All severities</option>
						{SEVERITIES.map((s) => (
							<option key={s} value={s}>
								{SEVERITY_META[s].label}
							</option>
						))}
						<option value="unknown">Unknown</option>
					</select>
					<select
						className={SELECT_CLASS}
						value={sp.get("status") || "all"}
						onChange={(e) => setParam("status", e.target.value)}
						aria-label="Fix status"
					>
						<option value="all">Any fix status</option>
						{Object.entries(STATUS_META)
							.filter(([k]) => k !== "resolved")
							.map(([k, m]) => (
								<option key={k} value={k}>
									{m.short ?? m.label}
								</option>
							))}
					</select>
					<button
						type="button"
						onClick={() => setParam("kev", sp.get("kev") === "1" ? null : "1")}
						aria-pressed={sp.get("kev") === "1"}
						className={`btn-outline min-h-[44px] sm:min-h-0 whitespace-nowrap col-span-2 sm:col-span-1 ${
							sp.get("kev") === "1"
								? "ring-2 ring-primary-500 bg-primary-50 dark:bg-primary-900/20"
								: ""
						}`}
					>
						Known exploited only
					</button>
				</div>
			</div>

			{(sp.get("host_id") || filtersActive) && (
				<div className="flex flex-wrap items-center gap-2 text-sm">
					{sp.get("host_id") && (
						<span className="badge-primary gap-1">
							Host: {hostName || sp.get("host_id")}
							<button
								type="button"
								onClick={() => setParam("host_id", null)}
								aria-label="Clear host filter"
								className="ml-1 rounded hover:bg-primary-200 dark:hover:bg-primary-800"
							>
								<X className="h-3 w-3" />
							</button>
						</span>
					)}
					{filtersActive && (
						<button
							type="button"
							onClick={clearAll}
							className="text-primary-600 dark:text-primary-400 hover:underline min-h-[44px] sm:min-h-0"
						>
							Clear all
						</button>
					)}
				</div>
			)}

			{isLoading ? (
				<LoadingBlock />
			) : error && !data ? (
				<ErrorPanel error={error} onRetry={refetch} />
			) : rows.length === 0 ? (
				filtersActive ? (
					<EmptyState icon={Search} title="No CVEs match your filters">
						Try adjusting your search terms or filters.
					</EmptyState>
				) : (
					<EmptyState
						icon={Bug}
						title={nothingChecked ? "Not checked yet" : "No open CVEs"}
						note={coverage}
					>
						{nothingChecked
							? null
							: "No installed package matches a known vulnerability."}
					</EmptyState>
				)
			) : (
				<div aria-busy={isFetching || undefined}>
					<TableShell className="hidden md:block">
						<table className={TABLE_CLASS}>
							<thead className={THEAD_CLASS}>
								<tr>
									<th className={TH_CLASS}>CVE and summary</th>
									<th className={TH_CLASS}>Severity</th>
									<th className={TH_CLASS}>CVSS</th>
									<th className={TH_CLASS}>EPSS</th>
									<th className={TH_CLASS}>Fix status</th>
									<th className={TH_CLASS}>Packages</th>
									<th className={TH_CLASS}>Hosts</th>
								</tr>
							</thead>
							<tbody className={TBODY_CLASS}>
								{rows.map((r) => (
									<tr key={r.id} className={ROW_CLASS}>
										<td className={`${TD_CLASS} min-w-[20rem] max-w-xl`}>
											<div className="flex flex-wrap items-center gap-2">
												<button
													type="button"
													onClick={() => onOpenCve(r.id)}
													className="font-mono text-primary-700 dark:text-primary-300 hover:underline whitespace-nowrap"
												>
													{r.id}
												</button>
												<KevBadge kev={r.kev} />
												<ExploitBadge exploit={r.has_exploit} />
											</div>
											{r.summary && (
												<p className="mt-1 text-xs text-secondary-600 dark:text-white/70">
													{firstSentence(r.summary)}
												</p>
											)}
										</td>
										<td className={TD_CLASS}>
											<SeverityBadge severity={r.severity} />
										</td>
										<td className={`${TD_CLASS} tabular-nums`}>
											{formatCvss(r.cvss)}
										</td>
										<td className={`${TD_CLASS} tabular-nums`}>
											{formatEpss(r.epss)}
										</td>
										<td className={`${TD_CLASS} whitespace-nowrap`}>
											<StatusBadge status={r.status} />
										</td>
										<td className={`${TD_CLASS} font-mono text-xs`}>
											{packagesLabel(r)}
										</td>
										<td className={`${TD_CLASS} whitespace-nowrap`}>
											{hostLabel(r)}
										</td>
									</tr>
								))}
							</tbody>
						</table>
					</TableShell>
					<ul className="md:hidden space-y-3" data-glass-table>
						{rows.map((r) => (
							<li key={r.id}>
								<button
									type="button"
									onClick={() => onOpenCve(r.id)}
									className="card w-full text-left p-4 space-y-2"
								>
									<div className="flex items-center justify-between gap-2">
										<span className="font-mono text-base font-semibold text-primary-700 dark:text-primary-300">
											{r.id}
										</span>
										<SeverityBadge severity={r.severity} />
									</div>
									<div className="flex flex-wrap gap-2">
										<KevBadge kev={r.kev} />
										<ExploitBadge exploit={r.has_exploit} />
										<StatusBadge status={r.status} />
									</div>
									{r.summary && (
										<p className="text-sm text-secondary-600 dark:text-white/80">
											{firstSentence(r.summary)}
										</p>
									)}
									<div className="pt-2 border-t border-secondary-200 dark:border-secondary-600 grid grid-cols-2 gap-1 text-xs text-secondary-600 dark:text-white/80">
										<span>CVSS {formatCvss(r.cvss)}</span>
										<span>EPSS {formatEpss(r.epss)}</span>
										<span className="font-mono">{packagesLabel(r)}</span>
										<span>{hostLabel(r)}</span>
									</div>
								</button>
							</li>
						))}
					</ul>
					<Pager
						page={params.page}
						pageSize={PAGE_SIZE}
						total={total}
						onPage={(p) => setParam("page", p)}
					/>
				</div>
			)}
		</div>
	);
};

export default CvesTab;

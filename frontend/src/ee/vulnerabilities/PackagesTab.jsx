import { useQuery } from "@tanstack/react-query";
import { Package, Search, Wrench } from "lucide-react";
import { useMemo } from "react";
import LoadingBlock from "../../components/ui/LoadingBlock";
import TableShell from "../../components/ui/TableShell";
import {
	EmptyState,
	ErrorPanel,
	ROW_CLASS,
	SearchBox,
	SeverityBadge,
	TABLE_CLASS,
	TBODY_CLASS,
	TD_CLASS,
	TH_CLASS,
	THEAD_CLASS,
	useUrlSearch,
} from "./shared";
import { SortTh, useSortable } from "./sortable";
import { useNothingChecked, useVulnCoverage } from "./useVulnCoverage";
import { vulnAPI, vulnKeys } from "./vulnApi";
import { severityRank } from "./vulnUtils";

const ACCESSORS = {
	name: (p) => p.name,
	cves: (p) => Number(p.cves) || 0,
	critical: (p) => (Number(p.critical) || 0) * 1000 + (Number(p.high) || 0),
	kev: (p) => Number(p.kev) || 0,
	hosts: (p) => Number(p.hosts) || 0,
	severity: (p) => severityRank(p.max_severity),
};

const versions = (p) =>
	(p.binaries || p.installed_versions || p.versions || [])
		.filter(Boolean)
		.join(", ");

const PatchButton = ({ pkg, onPatch }) => (
	<button
		type="button"
		onClick={() =>
			onPatch({
				packageNames: pkg.binaries?.length ? pkg.binaries : [pkg.name],
				presetHosts: [],
			})
		}
		className="btn-outline flex items-center gap-1.5 px-3 min-h-[44px] sm:min-h-[32px] text-sm whitespace-nowrap"
		aria-label={`Patch ${pkg.name}`}
	>
		<Wrench className="h-4 w-4" />
		Patch
	</button>
);

const PackagesTab = ({ canManage, onPatch, onViewCves }) => {
	const [search, setSearch, urlSearch] = useUrlSearch("q");
	const q = urlSearch.toLowerCase();
	const coverage = useVulnCoverage();
	const nothingChecked = useNothingChecked();
	const { data, isLoading, error, refetch } = useQuery({
		queryKey: vulnKeys.packages,
		queryFn: vulnAPI.getPackages,
	});
	const filtered = useMemo(
		() =>
			(data || []).filter(
				(p) => !q || String(p.name).toLowerCase().includes(q),
			),
		[data, q],
	);
	const sort = useSortable(filtered, ACCESSORS, "critical");

	if (isLoading) return <LoadingBlock />;
	if (error && !data) return <ErrorPanel error={error} onRetry={refetch} />;

	return (
		<div className="card p-4 sm:p-6 flex flex-col gap-4">
			<SearchBox
				value={search}
				onChange={setSearch}
				placeholder="Search packages"
			/>
			{(data || []).length === 0 ? (
				<EmptyState
					icon={Package}
					title={nothingChecked ? "Not checked yet" : "No vulnerable packages"}
					note={coverage}
				>
					{nothingChecked
						? null
						: "No installed package matches a known vulnerability."}
				</EmptyState>
			) : filtered.length === 0 ? (
				<EmptyState icon={Search} title="No packages match your search" />
			) : (
				<>
					<TableShell className="hidden md:block">
						<table className={TABLE_CLASS}>
							<thead className={THEAD_CLASS}>
								<tr>
									<SortTh label="Package" field="name" sort={sort} />
									<th className={TH_CLASS}>Binary packages</th>
									<SortTh label="Worst" field="severity" sort={sort} />
									<SortTh label="CVEs" field="cves" sort={sort} />
									<SortTh
										label="Critical / high"
										field="critical"
										sort={sort}
									/>
									<SortTh label="KEV" field="kev" sort={sort} />
									<SortTh label="Hosts" field="hosts" sort={sort} />
									<th className={TH_CLASS}>Fix</th>
									<th className={TH_CLASS}>
										<span className="sr-only">Actions</span>
									</th>
								</tr>
							</thead>
							<tbody className={TBODY_CLASS}>
								{sort.sorted.map((p) => (
									<tr
										key={`${p.ecosystem || ""}-${p.name}`}
										className={ROW_CLASS}
									>
										<td className={`${TD_CLASS} font-mono`}>
											<button
												type="button"
												onClick={() => onViewCves(p.name)}
												className="text-primary-700 dark:text-primary-300 hover:underline text-left"
											>
												{p.name}
											</button>
											{p.ecosystem && (
												<span className="ml-2 text-xs text-secondary-500 dark:text-white/60">
													{p.ecosystem}
												</span>
											)}
										</td>
										<td
											className={`${TD_CLASS} font-mono text-xs [overflow-wrap:anywhere] max-w-[14rem]`}
										>
											{versions(p) || "-"}
										</td>
										<td className={TD_CLASS}>
											<SeverityBadge severity={p.max_severity} />
										</td>
										<td className={`${TD_CLASS} tabular-nums font-semibold`}>
											{p.cves}
										</td>
										<td className={`${TD_CLASS} tabular-nums`}>
											<span className="text-danger-600 dark:text-danger-400">
												{p.critical || 0}
											</span>
											{" / "}
											<span className="text-orange-600 dark:text-orange-400">
												{p.high || 0}
											</span>
										</td>
										<td className={`${TD_CLASS} tabular-nums`}>
											{p.kev ? (
												<span className="font-semibold text-danger-700 dark:text-danger-300">
													{p.kev}
												</span>
											) : (
												0
											)}
										</td>
										<td className={`${TD_CLASS} tabular-nums`}>{p.hosts}</td>
										<td className={`${TD_CLASS} font-mono text-xs`}>
											{p.fix_version ? (
												<span className="badge-success">{p.fix_version}</span>
											) : (
												<span
													className={
														Number(p.no_fix) === 0 && Number(p.unconfirmed) > 0
															? "badge-secondary"
															: "badge-danger"
													}
												>
													{Number(p.no_fix) === 0 && Number(p.unconfirmed) > 0
														? "Awaiting distro fix"
														: "No fix yet"}
												</span>
											)}
										</td>
										<td className={`${TD_CLASS} text-right`}>
											{canManage && p.fix_version && (
												<PatchButton pkg={p} onPatch={onPatch} />
											)}
										</td>
									</tr>
								))}
							</tbody>
						</table>
					</TableShell>
					<ul className="md:hidden space-y-3" data-glass-table>
						{sort.sorted.map((p) => (
							<li
								key={`${p.ecosystem || ""}-${p.name}`}
								className="card p-4 space-y-3"
							>
								<div className="flex items-start justify-between gap-2">
									<button
										type="button"
										onClick={() => onViewCves(p.name)}
										className="font-mono text-base font-semibold text-primary-700 dark:text-primary-300 text-left [overflow-wrap:anywhere] min-h-[44px]"
									>
										{p.name}
									</button>
									<SeverityBadge severity={p.max_severity} />
								</div>
								<p className="text-sm text-secondary-500 dark:text-white/70 font-mono [overflow-wrap:anywhere]">
									{versions(p)}
								</p>
								<div className="grid grid-cols-3 gap-2 text-sm">
									<span>
										<strong className="tabular-nums">{p.cves}</strong> CVEs
									</span>
									<span>
										<strong className="tabular-nums">{p.hosts}</strong> hosts
									</span>
									<span>
										<strong className="tabular-nums">{p.kev || 0}</strong> KEV
									</span>
								</div>
								<div className="pt-2 border-t border-secondary-200 dark:border-secondary-600 flex items-center justify-between gap-2">
									{p.fix_version ? (
										<span className="badge-success font-mono">
											Fix: {p.fix_version}
										</span>
									) : (
										<span
											className={
												Number(p.no_fix) === 0 && Number(p.unconfirmed) > 0
													? "badge-secondary"
													: "badge-danger"
											}
										>
											{Number(p.no_fix) === 0 && Number(p.unconfirmed) > 0
												? "Awaiting distro fix"
												: "No fix yet"}
										</span>
									)}
									{canManage && p.fix_version && (
										<PatchButton pkg={p} onPatch={onPatch} />
									)}
								</div>
							</li>
						))}
					</ul>
				</>
			)}
		</div>
	);
};

export default PackagesTab;

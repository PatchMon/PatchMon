import {
	useInfiniteQuery,
	useMutation,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import {
	ArrowUpRight,
	Bug,
	CloudDownload,
	RefreshCw,
	Wrench,
	X,
} from "lucide-react";
import { useRef, useState } from "react";
import { Link } from "react-router-dom";
import LoadingBlock from "../../components/ui/LoadingBlock";
import ModalPortal from "../../components/ui/ModalPortal";
import TableShell from "../../components/ui/TableShell";
import { useDialogFocus } from "../../components/ui/useDialogFocus";
import { queryRetryDelay, shouldRetryQuery } from "../../utils/license";
import {
	ErrorPanel,
	ExploitBadge,
	KevBadge,
	RelativeTime,
	SeverityBadge,
	StatusBadge,
	TABLE_CLASS,
	TBODY_CLASS,
	TD_CLASS,
	TH_CLASS,
	THEAD_CLASS,
} from "./shared";
import { vulnAPI, vulnKeys } from "./vulnApi";
import { formatCvss, formatEpss, nvdUrl } from "./vulnUtils";

const epssTop = (p) => {
	const top = Math.max(0, (1 - Number(p)) * 100);
	return `${top < 1 ? top.toFixed(1) : Math.round(top)}%`;
};

const Fact = ({ label, children }) => (
	<div className="rounded-lg bg-secondary-50 dark:bg-white/5 px-3 py-2">
		<dt className="text-xs text-secondary-500 dark:text-white/70">{label}</dt>
		<dd className="mt-0.5 text-sm font-semibold text-secondary-900 dark:text-white">
			{children}
		</dd>
	</div>
);

const fullText = (full) =>
	full?.details ||
	full?.description ||
	full?.descriptions?.find?.((d) => d.lang === "en")?.value ||
	full?.summary ||
	"";

const fullReferences = (full, stored) => {
	const refs = [
		...(stored?.references || []),
		...(full?.references || []).map((r) =>
			typeof r === "string" ? r : r?.url,
		),
	].filter((u) => typeof u === "string" && /^https?:\/\//.test(u));
	return [...new Set(refs)].slice(0, 20);
};

const patchTarget = (affected) => {
	const fixable = affected.filter(
		(a) => a.status === "fixable" && a.can_patch !== false,
	);
	return {
		presetHosts: [
			...new Map(
				fixable
					.filter((a) => a.host_id)
					.map((a) => [
						a.host_id,
						{ id: a.host_id, hostname: a.hostname, friendly_name: a.hostname },
					]),
			).values(),
		],
		packageNames: [
			...new Set(fixable.filter((a) => a.package).map((a) => a.package)),
		],
	};
};

const CveDrawer = ({
	cveId,
	onClose,
	canManage,
	onPatch,
	showAdvisory = true,
}) => {
	const panelRef = useRef(null);
	const closeRef = useRef(null);
	const queryClient = useQueryClient();
	const [wantFull, setWantFull] = useState(false);
	useDialogFocus(panelRef, {
		isOpen: Boolean(cveId),
		onClose,
		initialFocusRef: closeRef,
	});

	const stored = useQuery({
		queryKey: vulnKeys.cve(cveId, false),
		queryFn: () => vulnAPI.getCve(cveId),
		enabled: Boolean(cveId),
	});
	const full = useQuery({
		queryKey: vulnKeys.cve(cveId, true),
		queryFn: async () => {
			const data = await vulnAPI.getCve(cveId, { full: true });
			queryClient.setQueryData(vulnKeys.cve(cveId, false), data);
			return data;
		},
		enabled: Boolean(cveId) && wantFull && !stored.data?.cve?.full,
		staleTime: Number.POSITIVE_INFINITY,
		retry: false,
	});

	const more = useInfiniteQuery({
		queryKey: vulnKeys.cveMore(cveId),
		queryFn: ({ pageParam }) => vulnAPI.getCve(cveId, { page: pageParam }),
		initialPageParam: 2,
		getNextPageParam: (last) =>
			last.page * last.page_size < last.total ? last.page + 1 : undefined,
		enabled: false,
		gcTime: 0,
	});
	const patch = useMutation({
		mutationFn: async ({ affected, total }) =>
			affected.length < total ? vulnAPI.getAllAffected(cveId) : affected,
		retry: shouldRetryQuery,
		retryDelay: queryRetryDelay,
	});

	if (!cveId) return null;

	const data = stored.data?.cve?.full ? stored.data : full.data || stored.data;
	const cve = data?.cve || data || {};
	const affected = [
		...(data?.affected || []),
		...(more.data?.pages || []).flatMap((p) => p.affected),
	];
	const total = data?.total ?? affected.length;
	const fullDoc = cve.full || null;
	const hasFull = Boolean(fullDoc);
	const description = (fullText(fullDoc) || cve.summary || "")
		.replace(/\n{3,}/g, "\n\n")
		.trim();
	const refs = fullReferences(fullDoc, cve);
	const nvd = nvdUrl(cveId);
	const fixedIn =
		cve.fixed_in ||
		(
			data?.fixed_versions || [
				...new Set(affected.map((a) => a.fixed_version).filter(Boolean)),
			]
		).join(", ") + (data?.fixed_versions_cut ? " and more" : "");
	const published = cve.published ? new Date(cve.published) : null;
	const patchHosts =
		data?.fixable_hosts ?? patchTarget(affected).presetHosts.length;

	return (
		<ModalPortal>
			<div className="fixed inset-0 z-[120] flex justify-end bg-black/50">
				<button
					type="button"
					className="fixed inset-0 cursor-default"
					aria-label="Close CVE details"
					tabIndex={-1}
					onClick={onClose}
				/>
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby="cve-drawer-title"
					className="relative z-10 h-full w-full sm:max-w-xl bg-white dark:bg-secondary-800 shadow-xl flex flex-col"
				>
					<div className="px-4 sm:px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex items-start justify-between gap-3 flex-shrink-0">
						<div className="min-w-0">
							<h2
								id="cve-drawer-title"
								className="text-lg font-medium text-secondary-900 dark:text-white font-mono flex items-center gap-2"
							>
								<Bug className="h-5 w-5 text-primary-600 flex-shrink-0" />
								{cveId}
							</h2>
							<div className="mt-2 flex flex-wrap items-center gap-2">
								<SeverityBadge severity={cve.severity} />
								<KevBadge kev={cve.kev} />
								<ExploitBadge exploit={cve.has_exploit} />
								{cve.kev_ransomware && (
									<span className="badge-danger">Used by ransomware</span>
								)}
								{cve.remote && (
									<span className="badge-warning">Remotely exploitable</span>
								)}
								{cve.status && <StatusBadge status={cve.status} />}
							</div>
						</div>
						<button
							ref={closeRef}
							type="button"
							onClick={onClose}
							aria-label="Close"
							className="p-2 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 min-h-[44px] min-w-[44px] flex items-center justify-center"
						>
							<X className="h-5 w-5" />
						</button>
					</div>

					<div className="flex-1 overflow-y-auto px-4 sm:px-6 py-4 space-y-5">
						{stored.isLoading ? (
							<LoadingBlock className="h-40" />
						) : stored.error && !stored.data ? (
							<ErrorPanel error={stored.error} onRetry={stored.refetch} />
						) : (
							<>
								<dl className="grid grid-cols-2 sm:grid-cols-4 gap-2">
									<Fact label="CVSS">
										<span title={cve.cvss_vector || undefined}>
											{formatCvss(cve.cvss)}
										</span>
									</Fact>
									<Fact label="EPSS">
										{formatEpss(cve.epss)}
										{cve.epss_percentile ? (
											<span className="block text-xs font-normal text-secondary-500 dark:text-white/60">
												top {epssTop(cve.epss_percentile)} of CVEs
											</span>
										) : null}
									</Fact>
									<Fact label="Published">
										{published && !Number.isNaN(published.getTime())
											? published.toLocaleDateString("en-GB", {
													day: "numeric",
													month: "short",
													year: "numeric",
												})
											: "-"}
									</Fact>
									<Fact label="Hosts">
										{data?.hosts ??
											new Set(affected.map((a) => a.host_id)).size}
									</Fact>
								</dl>

								<div className="rounded-lg bg-secondary-50 dark:bg-white/5 px-3 py-2">
									<p className="text-xs text-secondary-500 dark:text-white/70">
										Fixed in
									</p>
									<p className="mt-0.5 text-sm font-mono text-secondary-900 dark:text-white [overflow-wrap:anywhere]">
										{fixedIn || "No fix yet"}
									</p>
								</div>

								{description ? (
									<p className="text-sm text-secondary-700 dark:text-white/90 whitespace-pre-line">
										{description}
									</p>
								) : (
									!hasFull && (
										<p className="text-sm text-secondary-500 dark:text-white/70">
											No summary is stored for this CVE yet.
											{showAdvisory &&
												" Load the full advisory below to read it."}
										</p>
									)
								)}

								{canManage && onPatch && patchHosts > 0 && (
									<button
										type="button"
										onClick={() =>
											patch.mutate(
												{ affected, total },
												{ onSuccess: (rows) => onPatch(patchTarget(rows)) },
											)
										}
										disabled={patch.isPending}
										className="btn-primary flex items-center gap-2 min-h-[44px] sm:min-h-[36px] disabled:opacity-50 disabled:cursor-not-allowed"
									>
										<Wrench className="h-4 w-4" />
										Patch {patchHosts} {patchHosts === 1 ? "host" : "hosts"}
									</button>
								)}
								{patch.error && (
									<ErrorPanel
										error={patch.error}
										title="Could not load the affected hosts"
									/>
								)}

								<div>
									<h3 className="text-sm font-medium text-secondary-900 dark:text-white mb-2">
										Affected hosts
									</h3>
									{affected.length === 0 ? (
										<p className="text-sm text-secondary-500 dark:text-white/70">
											No hosts are affected any more.
										</p>
									) : (
										<>
											<TableShell unbounded className="hidden md:block">
												<table className={TABLE_CLASS}>
													<thead className={THEAD_CLASS}>
														<tr>
															<th className={TH_CLASS}>Host</th>
															<th className={TH_CLASS}>Package</th>
															<th className={TH_CLASS}>Installed</th>
															<th className={TH_CLASS}>Fixed</th>
															<th className={TH_CLASS}>Status</th>
														</tr>
													</thead>
													<tbody className={TBODY_CLASS}>
														{affected.map((a) => (
															<tr
																key={`${a.host_id}-${a.package}-${a.source || ""}-${a.installed_version || ""}`}
															>
																<td className={`${TD_CLASS} font-mono`}>
																	<Link
																		to={`/hosts/${a.host_id}?tab=vulnerabilities`}
																		className="hover:underline text-primary-700 dark:text-primary-300"
																	>
																		{a.hostname || a.host_id}
																	</Link>
																</td>
																<td className={`${TD_CLASS} font-mono`}>
																	{a.package}
																</td>
																<td className={`${TD_CLASS} font-mono text-xs`}>
																	{a.installed_version || "-"}
																</td>
																<td className={`${TD_CLASS} font-mono text-xs`}>
																	{a.fixed_version || "-"}
																</td>
																<td className={TD_CLASS}>
																	<StatusBadge status={a.status} />
																</td>
															</tr>
														))}
													</tbody>
												</table>
											</TableShell>
											<ul className="md:hidden space-y-2" data-glass-table>
												{affected.map((a) => (
													<li
														key={`${a.host_id}-${a.package}-${a.source || ""}-${a.installed_version || ""}`}
														className="rounded-lg border border-secondary-200 dark:border-secondary-600 p-3 space-y-1"
													>
														<div className="flex items-center justify-between gap-2">
															<Link
																to={`/hosts/${a.host_id}?tab=vulnerabilities`}
																className="font-mono text-sm font-medium text-primary-700 dark:text-primary-300 hover:underline min-h-[44px] flex items-center"
															>
																{a.hostname || a.host_id}
															</Link>
															<StatusBadge status={a.status} />
														</div>
														<p className="font-mono text-xs text-secondary-600 dark:text-white/80 break-all">
															{a.package} {a.installed_version}
															{a.fixed_version ? ` → ${a.fixed_version}` : ""}
														</p>
													</li>
												))}
											</ul>
											{affected.length < total && (
												<div className="mt-3 flex items-center justify-between gap-3">
													<p className="text-xs text-secondary-500 dark:text-white/70">
														{affected.length} of {total} shown
													</p>
													<button
														type="button"
														onClick={() => more.fetchNextPage()}
														disabled={more.isFetching}
														className="btn-outline min-h-[44px] sm:min-h-[36px] disabled:opacity-50 disabled:cursor-not-allowed"
													>
														Show more
													</button>
												</div>
											)}
											{more.error && (
												<div className="mt-3">
													<ErrorPanel
														error={more.error}
														onRetry={() => more.fetchNextPage()}
													/>
												</div>
											)}
										</>
									)}
								</div>

								{showAdvisory && (
									<div className="rounded-lg border border-secondary-200 dark:border-secondary-600 p-4">
										<div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
											<div>
												<h3 className="text-sm font-medium text-secondary-900 dark:text-white">
													Full advisory
												</h3>
												<p className="text-xs text-secondary-500 dark:text-white/70 mt-0.5">
													{hasFull ? (
														<>
															Stored{" "}
															<RelativeTime
																value={cve.full_fetched_at}
																fallback="earlier"
															/>
															. It is reused for every host, so it costs nothing
															to open again.
														</>
													) : canManage ? (
														"Loads the complete record once and stores it. This uses one lookup from your monthly allowance."
													) : (
														"Not loaded yet. Someone with the Manage hosts permission can load it."
													)}
												</p>
											</div>
											{!hasFull && canManage && (
												<button
													type="button"
													onClick={() => setWantFull(true)}
													disabled={full.isFetching}
													className="btn-outline flex items-center gap-2 min-h-[44px] sm:min-h-[36px] whitespace-nowrap disabled:opacity-50 disabled:cursor-not-allowed"
												>
													{full.isFetching ? (
														<RefreshCw className="h-4 w-4 animate-spin" />
													) : (
														<CloudDownload className="h-4 w-4" />
													)}
													Load full advisory
												</button>
											)}
										</div>
										{full.error && (
											<div className="mt-3">
												<ErrorPanel
													error={full.error}
													title="Could not load the full advisory"
												/>
											</div>
										)}
										{hasFull && (
											<details className="mt-3">
												<summary className="cursor-pointer text-sm text-primary-700 dark:text-primary-300 min-h-[44px] sm:min-h-0 flex items-center">
													Show raw record
												</summary>
												<pre className="mt-2 max-h-80 overflow-auto rounded-md bg-secondary-50 dark:bg-black/30 p-3 text-xs text-secondary-800 dark:text-white/90">
													{JSON.stringify(fullDoc, null, 2)}
												</pre>
											</details>
										)}
									</div>
								)}

								{(refs.length > 0 || nvd) && (
									<div>
										<h3 className="text-sm font-medium text-secondary-900 dark:text-white mb-2">
											References
										</h3>
										<ul className="space-y-1">
											{nvd && (
												<li>
													<a
														href={nvd}
														target="_blank"
														rel="noopener noreferrer"
														className="inline-flex items-center gap-1 text-sm text-primary-700 dark:text-primary-300 hover:underline"
													>
														NVD entry
														<ArrowUpRight className="h-3.5 w-3.5" />
													</a>
												</li>
											)}
											{refs.map((u) => (
												<li key={u}>
													<a
														href={u}
														target="_blank"
														rel="noopener noreferrer"
														className="text-sm text-primary-700 dark:text-primary-300 hover:underline [overflow-wrap:anywhere]"
													>
														{u}
													</a>
												</li>
											))}
										</ul>
									</div>
								)}
							</>
						)}
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

export default CveDrawer;

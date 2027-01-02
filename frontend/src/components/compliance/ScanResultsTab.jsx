import { keepPreviousData, useQuery } from "@tanstack/react-query";
import {
	ArrowDown,
	ArrowUp,
	ChevronLeft,
	ChevronRight,
	Filter,
	RefreshCw,
	Search,
	Shield,
	ShieldAlert,
	ShieldCheck,
	ShieldX,
} from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { useHasMacHosts, useHasWindowsHosts } from "../../hooks/useHasMacHosts";
import { complianceAPI } from "../../utils/complianceApi";
import {
	profileTypeBadgeClass,
	profileTypeLabel,
} from "../../utils/complianceProfiles";
import { failedToLoad } from "../../utils/loadErrors";
import LoadError from "../LoadError";
import TableShell from "../ui/TableShell";

const SEVERITY_COLORS = {
	critical: "bg-red-100 text-red-800 dark:bg-red-900/30 dark:text-red-300",
	high: "bg-orange-100 text-orange-800 dark:bg-orange-900/30 dark:text-orange-300",
	medium:
		"bg-yellow-100 text-yellow-800 dark:bg-yellow-900/30 dark:text-yellow-300",
	low: "bg-blue-100 text-blue-800 dark:bg-blue-900/30 dark:text-blue-300",
	unknown:
		"bg-secondary-100 text-secondary-600 dark:bg-secondary-700 dark:text-white",
};

const SEVERITY_ORDER = ["critical", "high", "medium", "low", "unknown"];

const ScanResultsTab = ({
	profileTypeFilter,
	scannedHosts,
	initialFilters,
}) => {
	const hasMacHosts = useHasMacHosts();
	const hasWindowsHosts = useHasWindowsHosts();
	const [search, setSearch] = useState("");
	const [severity_filter, set_severity_filter] = useState("");
	const [status_filter, set_status_filter] = useState("");
	const [host_filter, set_host_filter] = useState("");
	const [scan_type_filter, set_scan_type_filter] = useState("");
	const [page, setPage] = useState(0);
	const [sort_by, set_sort_by] = useState("status"); // failing + high severity first
	const [sort_asc, set_sort_asc] = useState(false); // false = worst first
	const limit = 50;

	// Apply initial filters passed from parent (e.g. host table links)
	const applied_filters_ref = useRef(null);
	useEffect(() => {
		if (initialFilters && initialFilters !== applied_filters_ref.current) {
			applied_filters_ref.current = initialFilters;
			set_severity_filter(initialFilters.severity || "");
			set_status_filter(initialFilters.status || "");
			set_host_filter(initialFilters.host_id || "");
			set_scan_type_filter(initialFilters.profile_type || "");
			setPage(0);
		}
	}, [initialFilters]);

	// Build sorted host list for dropdown (only hosts that have been scanned)
	const host_options = (scannedHosts || [])
		.filter((h) => h.last_scan_date != null)
		.sort((a, b) =>
			(a.friendly_name || a.hostname || "").localeCompare(
				b.friendly_name || b.hostname || "",
				undefined,
				{ sensitivity: "base" },
			),
		);

	const page_scan_type =
		profileTypeFilter && profileTypeFilter !== "all" ? profileTypeFilter : "";
	const effective_scan_type = page_scan_type || scan_type_filter;

	const rulesQuery = useQuery({
		queryKey: [
			"compliance-rules",
			search,
			severity_filter,
			status_filter,
			host_filter,
			effective_scan_type,
			sort_by,
			sort_asc,
			page,
		],
		queryFn: () =>
			complianceAPI.getRules({
				search: search || undefined,
				severity: severity_filter || undefined,
				status: status_filter || undefined,
				host_id: host_filter || undefined,
				profile_type: effective_scan_type || undefined,
				sort_by,
				sort_dir: sort_asc ? "asc" : "desc",
				limit,
				offset: page * limit,
			}),
		staleTime: 60 * 1000,
		refetchOnWindowFocus: false,
		placeholderData: keepPreviousData,
	});

	const { data, isLoading, isFetching } = rulesQuery;
	const sorted_rules = data?.rules || [];
	const total = data?.pagination?.total || 0;
	const total_pages = Math.ceil(total / limit);

	const handle_sort = (column) => {
		if (sort_by === column) {
			set_sort_asc((prev) => !prev);
		} else {
			set_sort_by(column);
			set_sort_asc(
				!(
					column === "status" ||
					column === "severity" ||
					column === "hosts_failed" ||
					column === "hosts_warned"
				),
			);
		}
		setPage(0);
	};

	const SortableTh = ({ column, label, className = "" }) => {
		const active = sort_by === column;
		return (
			// biome-ignore lint/a11y/useSemanticElements: th with button role is a valid pattern for sortable table headers
			<th
				role="button"
				tabIndex={0}
				onClick={() => handle_sort(column)}
				onKeyDown={(e) => {
					if (e.key === "Enter" || e.key === " ") {
						e.preventDefault();
						handle_sort(column);
					}
				}}
				className={`px-4 py-2 text-xs font-medium text-secondary-500 dark:text-white select-none cursor-pointer hover:bg-secondary-100 dark:hover:bg-secondary-600 ${className}`}
			>
				<span className="inline-flex items-center gap-1">
					{label}
					{active ? (
						sort_asc ? (
							<ArrowUp className="h-3.5 w-3.5 shrink-0" />
						) : (
							<ArrowDown className="h-3.5 w-3.5 shrink-0" />
						)
					) : null}
				</span>
			</th>
		);
	};

	const get_status_icon = (rule) => {
		if (rule.hosts_failed > 0) {
			return <ShieldX className="h-4 w-4 text-red-500" title="Has failures" />;
		}
		if (rule.hosts_warned > 0) {
			return (
				<ShieldAlert className="h-4 w-4 text-yellow-500" title="Has warnings" />
			);
		}
		if (rule.hosts_passed > 0) {
			return (
				<ShieldCheck className="h-4 w-4 text-green-500" title="All passing" />
			);
		}
		return <Shield className="h-4 w-4 text-secondary-400" title="No data" />;
	};

	return (
		<div className="space-y-4">
			{/* Filters */}
			<div className="card p-4">
				<div className="flex flex-wrap items-center gap-3">
					{/* Search */}
					<div className="relative flex-1 min-w-[200px]">
						<Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-secondary-400" />
						<input
							type="text"
							placeholder="Search rules by title, ID, or section..."
							value={search}
							onChange={(e) => {
								setSearch(e.target.value);
								setPage(0);
							}}
							className="w-full pl-10 pr-4 py-2 bg-secondary-50 dark:bg-secondary-700 border border-secondary-200 dark:border-secondary-600 rounded-lg text-sm text-secondary-900 dark:text-white placeholder-secondary-400 focus:outline-none focus:ring-2 focus:ring-primary-500"
						/>
					</div>

					{/* Severity Filter */}
					<div className="flex items-center gap-2">
						<Filter className="h-4 w-4 text-secondary-400" />
						<select
							value={severity_filter}
							onChange={(e) => {
								set_severity_filter(e.target.value);
								setPage(0);
							}}
							className="px-3 py-2 bg-secondary-50 dark:bg-secondary-700 border border-secondary-200 dark:border-secondary-600 rounded-lg text-sm text-secondary-900 dark:text-white focus:outline-none focus:ring-2 focus:ring-primary-500"
						>
							<option value="">All Severities</option>
							{SEVERITY_ORDER.map((s) => (
								<option key={s} value={s}>
									{s.charAt(0).toUpperCase() + s.slice(1)}
								</option>
							))}
						</select>
					</div>

					{/* Status Filter */}
					<select
						value={status_filter}
						onChange={(e) => {
							set_status_filter(e.target.value);
							setPage(0);
						}}
						className="px-3 py-2 bg-secondary-50 dark:bg-secondary-700 border border-secondary-200 dark:border-secondary-600 rounded-lg text-sm text-secondary-900 dark:text-white focus:outline-none focus:ring-2 focus:ring-primary-500"
					>
						<option value="">All Statuses</option>
						<option value="fail">Failing</option>
						<option value="warn">Warnings</option>
						<option value="pass">Passing</option>
					</select>

					{/* Host Filter */}
					{host_options.length > 0 && (
						<select
							value={host_filter}
							onChange={(e) => {
								set_host_filter(e.target.value);
								setPage(0);
							}}
							className="px-3 py-2 bg-secondary-50 dark:bg-secondary-700 border border-secondary-200 dark:border-secondary-600 rounded-lg text-sm text-secondary-900 dark:text-white focus:outline-none focus:ring-2 focus:ring-primary-500 max-w-[220px] truncate"
						>
							<option value="">All Hosts</option>
							{host_options.map((h) => (
								<option key={h.host_id} value={h.host_id}>
									{h.friendly_name || h.hostname || h.host_id}
								</option>
							))}
						</select>
					)}

					{/* Scan Type Filter */}
					{!page_scan_type && (
						<select
							value={scan_type_filter}
							onChange={(e) => {
								set_scan_type_filter(e.target.value);
								setPage(0);
							}}
							className="px-3 py-2 bg-secondary-50 dark:bg-secondary-700 border border-secondary-200 dark:border-secondary-600 rounded-lg text-sm text-secondary-900 dark:text-white focus:outline-none focus:ring-2 focus:ring-primary-500"
						>
							<option value="">All Scan Types</option>
							<option value="openscap">OpenSCAP</option>
							<option value="docker-bench">Docker Bench</option>
							{hasMacHosts && <option value="mscp">mSCP (macOS)</option>}
							{hasWindowsHosts && (
								<option value="windows-baseline">Windows baseline</option>
							)}
						</select>
					)}

					{isFetching && !isLoading && (
						<RefreshCw className="h-4 w-4 text-secondary-400 animate-spin" />
					)}
				</div>
			</div>

			{/* Results Table */}
			{isLoading ? (
				<div className="flex items-center justify-center py-12">
					<RefreshCw className="h-6 w-6 animate-spin text-secondary-400" />
				</div>
			) : failedToLoad(rulesQuery) ? (
				<LoadError query={rulesQuery} what="the rules" />
			) : sorted_rules.length === 0 ? (
				<div className="card p-8 text-center">
					<Shield className="h-8 w-8 text-secondary-400 mx-auto mb-3" />
					<p className="text-secondary-500 dark:text-white">
						{search || severity_filter || status_filter
							? "No rules match your filters"
							: "No compliance rules found. Run a scan to populate rules."}
					</p>
				</div>
			) : (
				<div className="card overflow-hidden">
					{/* Top pagination */}
					{total_pages > 1 && (
						<div className="flex items-center justify-between px-4 py-2 border-b border-secondary-200 dark:border-secondary-700 bg-secondary-50 dark:bg-secondary-800">
							<p className="text-sm text-secondary-500 dark:text-white">
								Showing {page * limit + 1}–{Math.min((page + 1) * limit, total)}{" "}
								of {total} rules
							</p>
							<div className="flex items-center gap-2">
								<button
									type="button"
									onClick={() => setPage((p) => Math.max(0, p - 1))}
									disabled={page === 0}
									className="p-1.5 rounded-lg bg-secondary-100 dark:bg-secondary-700 text-secondary-600 dark:text-white hover:bg-secondary-200 dark:hover:bg-secondary-600 disabled:opacity-50 disabled:cursor-not-allowed"
								>
									<ChevronLeft className="h-4 w-4" />
								</button>
								<span className="text-sm text-secondary-500 dark:text-white">
									Page {page + 1} of {total_pages}
								</span>
								<button
									type="button"
									onClick={() =>
										setPage((p) => Math.min(total_pages - 1, p + 1))
									}
									disabled={page >= total_pages - 1}
									className="p-1.5 rounded-lg bg-secondary-100 dark:bg-secondary-700 text-secondary-600 dark:text-white hover:bg-secondary-200 dark:hover:bg-secondary-600 disabled:opacity-50 disabled:cursor-not-allowed"
								>
									<ChevronRight className="h-4 w-4" />
								</button>
							</div>
						</div>
					)}
					<TableShell>
						<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
							<thead className="bg-secondary-50 dark:bg-secondary-700">
								<tr>
									<SortableTh
										column="status"
										label="Status"
										className="text-left w-12"
									/>
									<SortableTh
										column="title"
										label="Rule"
										className="text-left"
									/>
									<SortableTh
										column="severity"
										label="Severity"
										className="text-left w-24"
									/>
									<SortableTh
										column="profile_type"
										label="Profile"
										className="text-left w-20"
									/>
									<SortableTh
										column="hosts_passed"
										label="Pass"
										className="text-center w-16 text-green-600 dark:text-green-400"
									/>
									<SortableTh
										column="hosts_failed"
										label="Fail"
										className="text-center w-16 text-red-600 dark:text-red-400"
									/>
									<SortableTh
										column="hosts_warned"
										label="Warn"
										className="text-center w-16 text-yellow-600 dark:text-yellow-400"
									/>
									<SortableTh
										column="total_hosts"
										label="Hosts"
										className="text-center w-16"
									/>
								</tr>
							</thead>
							<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-700 text-sm">
								{sorted_rules.map((rule) => (
									<tr
										key={rule.id}
										className="hover:bg-secondary-50 dark:hover:bg-secondary-700/50 transition-colors"
									>
										<td className="px-4 py-2 whitespace-nowrap">
											{get_status_icon(rule)}
										</td>
										<td className="px-4 py-2">
											<Link
												to={`/compliance/rules/${rule.id}`}
												className="text-secondary-900 dark:text-white hover:text-primary-600 dark:hover:text-primary-400 hover:underline font-medium"
											>
												{rule.title}
											</Link>
										</td>
										<td className="px-4 py-2 whitespace-nowrap">
											<span
												className={`inline-flex items-center px-2 py-0.5 rounded text-xs font-medium ${
													SEVERITY_COLORS[rule.severity || "unknown"] ||
													"bg-secondary-100 text-secondary-600 dark:bg-secondary-700 dark:text-white"
												}`}
											>
												{(rule.severity || "unknown").charAt(0).toUpperCase() +
													(rule.severity || "unknown").slice(1)}
											</span>
										</td>
										<td className="px-4 py-2 whitespace-nowrap">
											<span
												className={`inline-flex items-center px-2 py-0.5 rounded text-xs font-medium ${profileTypeBadgeClass(
													rule.profile_type,
												)}`}
											>
												{rule.profile_type === "docker-bench"
													? "Docker"
													: profileTypeLabel(rule.profile_type)}
											</span>
										</td>
										<td className="px-4 py-2 text-center whitespace-nowrap">
											{rule.hosts_passed > 0 ? (
												<span className="font-medium text-green-600 dark:text-green-400">
													{rule.hosts_passed}
												</span>
											) : (
												<span className="text-secondary-400"> -</span>
											)}
										</td>
										<td className="px-4 py-2 text-center whitespace-nowrap">
											{rule.hosts_failed > 0 ? (
												<span className="font-medium text-red-600 dark:text-red-400">
													{rule.hosts_failed}
												</span>
											) : (
												<span className="text-secondary-400"> -</span>
											)}
										</td>
										<td className="px-4 py-2 text-center whitespace-nowrap">
											{rule.hosts_warned > 0 ? (
												<span className="font-medium text-yellow-600 dark:text-yellow-400">
													{rule.hosts_warned}
												</span>
											) : (
												<span className="text-secondary-400"> -</span>
											)}
										</td>
										<td className="px-4 py-2 text-center whitespace-nowrap text-secondary-500 dark:text-white">
											{rule.total_hosts}
										</td>
									</tr>
								))}
							</tbody>
						</table>
					</TableShell>

					{/* Pagination - always visible when results exist */}
					<div className="flex items-center justify-between px-4 py-3 border-t border-secondary-200 dark:border-secondary-700">
						<p className="text-sm text-secondary-500 dark:text-white">
							{total > 0
								? `Showing ${page * limit + 1}–${Math.min((page + 1) * limit, total)} of ${total} rules`
								: "No rules"}
						</p>
						{total_pages > 1 && (
							<div className="flex items-center gap-2">
								<button
									type="button"
									onClick={() => setPage((p) => Math.max(0, p - 1))}
									disabled={page === 0}
									className="p-1.5 rounded-lg bg-secondary-100 dark:bg-secondary-700 text-secondary-600 dark:text-white hover:bg-secondary-200 dark:hover:bg-secondary-600 disabled:opacity-50 disabled:cursor-not-allowed"
								>
									<ChevronLeft className="h-4 w-4" />
								</button>
								<span className="text-sm text-secondary-500 dark:text-white">
									Page {page + 1} of {total_pages}
								</span>
								<button
									type="button"
									onClick={() =>
										setPage((p) => Math.min(total_pages - 1, p + 1))
									}
									disabled={page >= total_pages - 1}
									className="p-1.5 rounded-lg bg-secondary-100 dark:bg-secondary-700 text-secondary-600 dark:text-white hover:bg-secondary-200 dark:hover:bg-secondary-600 disabled:opacity-50 disabled:cursor-not-allowed"
								>
									<ChevronRight className="h-4 w-4" />
								</button>
							</div>
						)}
					</div>
				</div>
			)}
		</div>
	);
};

export default ScanResultsTab;

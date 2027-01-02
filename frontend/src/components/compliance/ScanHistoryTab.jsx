import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { format, formatDistanceToNow } from "date-fns";
import {
	Ban,
	CheckCircle,
	ChevronLeft,
	ChevronRight,
	Clock,
	RefreshCw,
	Search,
	Shield,
	XCircle,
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
import RunApiCredential from "../patching/RunApiCredential";
import TableShell from "../ui/TableShell";

const STATUS_CONFIG = {
	completed: {
		icon: CheckCircle,
		label: "Completed",
		colour: "text-green-600 dark:text-green-400",
		bg: "bg-green-100 dark:bg-green-900/30",
	},
	failed: {
		icon: XCircle,
		label: "Failed",
		colour: "text-red-600 dark:text-red-400",
		bg: "bg-red-100 dark:bg-red-900/30",
	},
	cancelled: {
		icon: Ban,
		label: "Cancelled",
		colour: "text-secondary-500 dark:text-white",
		bg: "bg-secondary-100 dark:bg-secondary-700",
	},
	running: {
		icon: RefreshCw,
		label: "Running",
		colour: "text-blue-600 dark:text-blue-400",
		bg: "bg-blue-100 dark:bg-blue-900/30",
	},
};

const format_duration = (ms) => {
	if (ms == null) return " -";
	if (ms < 1000) return `${ms}ms`;
	const seconds = ms / 1000;
	if (seconds < 60) return `${seconds.toFixed(1)}s`;
	const minutes = Math.floor(seconds / 60);
	const remaining = Math.round(seconds % 60);
	return `${minutes}m ${remaining}s`;
};

const ScanHistoryTab = ({ scanned_hosts }) => {
	const hasMacHosts = useHasMacHosts();
	const hasWindowsHosts = useHasWindowsHosts();
	const [page, set_page] = useState(0);
	const [status_filter, set_status_filter] = useState("");
	const [type_filter, set_type_filter] = useState("");
	const [host_filter, set_host_filter] = useState("");
	const [search, set_search] = useState("");
	const [debounced_search, set_debounced_search] = useState("");
	const search_debounce_ref = useRef(null);
	const limit = 25;

	useEffect(() => {
		if (search_debounce_ref.current) clearTimeout(search_debounce_ref.current);
		search_debounce_ref.current = setTimeout(() => {
			set_debounced_search(search.trim());
			set_page(0);
		}, 400);
		return () => {
			if (search_debounce_ref.current)
				clearTimeout(search_debounce_ref.current);
		};
	}, [search]);

	const historyQuery = useQuery({
		queryKey: [
			"compliance-scan-history",
			page,
			status_filter,
			type_filter,
			host_filter,
			debounced_search,
		],
		queryFn: () => {
			const params = { limit, offset: page * limit };
			if (status_filter) params.status = status_filter;
			if (type_filter) params.profile_type = type_filter;
			if (host_filter) params.host_id = host_filter;
			if (debounced_search) params.search = debounced_search;
			return complianceAPI.getScanHistory(params);
		},
		staleTime: 30 * 1000,
		placeholderData: keepPreviousData,
	});
	const { data, isLoading } = historyQuery;

	const scans = data?.scans || [];
	const { total = 0, total_pages = 1 } = data?.pagination || {};

	const host_options = scanned_hosts || [];

	return (
		<div className="space-y-4">
			{/* Filters */}
			<div className="card p-4">
				<div className="flex flex-wrap items-center gap-3">
					<div className="relative flex-1 min-w-[200px] max-w-sm">
						<Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-secondary-400 dark:text-white" />
						<input
							type="text"
							placeholder="Search host or profile..."
							value={search}
							onChange={(e) => set_search(e.target.value)}
							className="w-full pl-9 pr-3 py-2 bg-secondary-50 dark:bg-secondary-700 border border-secondary-200 dark:border-secondary-600 rounded-lg text-sm text-secondary-900 dark:text-white focus:outline-none focus:ring-2 focus:ring-primary-500"
						/>
					</div>

					<select
						value={status_filter}
						onChange={(e) => {
							set_status_filter(e.target.value);
							set_page(0);
						}}
						className="px-3 py-2 bg-secondary-50 dark:bg-secondary-700 border border-secondary-200 dark:border-secondary-600 rounded-lg text-sm text-secondary-900 dark:text-white focus:outline-none focus:ring-2 focus:ring-primary-500"
					>
						<option value="">All Statuses</option>
						<option value="completed">Completed</option>
						<option value="failed">Failed</option>
						<option value="running">Running</option>
						<option value="cancelled">Cancelled</option>
					</select>

					<select
						value={type_filter}
						onChange={(e) => {
							set_type_filter(e.target.value);
							set_page(0);
						}}
						className="px-3 py-2 bg-secondary-50 dark:bg-secondary-700 border border-secondary-200 dark:border-secondary-600 rounded-lg text-sm text-secondary-900 dark:text-white focus:outline-none focus:ring-2 focus:ring-primary-500"
					>
						<option value="">All Types</option>
						<option value="openscap">OpenSCAP</option>
						<option value="docker-bench">Docker Bench</option>
						{hasMacHosts && <option value="mscp">mSCP (macOS)</option>}
						{hasWindowsHosts && (
							<option value="windows-baseline">Windows baseline</option>
						)}
					</select>

					{host_options.length > 0 && (
						<select
							value={host_filter}
							onChange={(e) => {
								set_host_filter(e.target.value);
								set_page(0);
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

					{(status_filter || type_filter || host_filter || search) && (
						<button
							type="button"
							onClick={() => {
								set_status_filter("");
								set_type_filter("");
								set_host_filter("");
								set_search("");
								set_page(0);
							}}
							className="text-xs text-primary-600 hover:text-primary-800 dark:text-primary-400 dark:hover:text-primary-300"
						>
							Clear filters
						</button>
					)}

					<div className="ml-auto flex items-center gap-3">
						{total > 0 && (
							<span className="text-sm text-secondary-500 dark:text-white whitespace-nowrap">
								{total} scan{total !== 1 ? "s" : ""} found
							</span>
						)}
						{total_pages > 1 && (
							<Pagination
								page={page}
								total_pages={total_pages}
								set_page={set_page}
							/>
						)}
					</div>
				</div>
			</div>

			{/* Table */}
			<div className="card overflow-hidden">
				{isLoading ? (
					<div className="flex items-center justify-center py-16">
						<RefreshCw className="h-6 w-6 animate-spin text-secondary-400 dark:text-white" />
					</div>
				) : failedToLoad(historyQuery) ? (
					<div className="p-4">
						<LoadError query={historyQuery} what="the scan history" />
					</div>
				) : scans.length === 0 ? (
					<div className="text-center py-16 text-secondary-400 dark:text-white">
						<Shield className="h-10 w-10 mx-auto mb-3" />
						<p className="font-medium text-secondary-700 dark:text-white">
							No scan history found
						</p>
						<p className="text-sm mt-1">
							{debounced_search
								? "No scans match your search."
								: "Completed and failed scans will appear here."}
						</p>
					</div>
				) : (
					<TableShell>
						<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
							<thead className="bg-secondary-50 dark:bg-secondary-700">
								<tr>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
										Host
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
										Profile
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
										Status
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
										Outcome
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
										Duration
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
										Rules
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
										Started
									</th>
								</tr>
							</thead>
							<tbody className="divide-y divide-secondary-200 dark:divide-secondary-700">
								{scans.map((scan) => {
									const cfg =
										STATUS_CONFIG[scan.status] || STATUS_CONFIG.completed;
									const StatusIcon = cfg.icon;
									const score_pct =
										scan.score != null ? `${Math.round(scan.score)}%` : " -";

									return (
										<tr
											key={scan.id}
											className="hover:bg-secondary-50 dark:hover:bg-secondary-700/50 transition-colors"
										>
											<td className="px-3 sm:px-4 py-2 whitespace-nowrap">
												<Link
													to={`/compliance/hosts/${scan.host_id}`}
													className="text-sm font-medium text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 hover:underline"
												>
													{scan.host_name}
												</Link>
											</td>

											<td className="px-3 sm:px-4 py-2 whitespace-nowrap">
												<div className="flex items-center gap-2">
													<span
														className={`inline-flex items-center gap-1 px-2 py-0.5 rounded text-xs font-medium ${profileTypeBadgeClass(
															scan.profile_type,
														)}`}
													>
														{profileTypeLabel(scan.profile_type, "")}
													</span>
													<span className="text-sm text-secondary-500 dark:text-white truncate max-w-[180px]">
														{scan.profile_name}
													</span>
												</div>
											</td>

											<td className="px-3 sm:px-4 py-2 whitespace-nowrap">
												<span
													className={`inline-flex items-center gap-1.5 text-sm font-medium ${cfg.colour}`}
												>
													<StatusIcon
														className={`h-4 w-4 ${scan.status === "running" ? "animate-spin" : ""}`}
													/>
													{cfg.label}
												</span>
											</td>

											<td className="px-3 sm:px-4 py-2 whitespace-nowrap">
												{scan.status === "completed" ? (
													<div className="flex items-center gap-3 text-sm">
														<span className="text-green-600 dark:text-green-400 font-medium">
															{scan.passed} pass
														</span>
														{scan.failed > 0 && (
															<span className="text-red-600 dark:text-red-400 font-medium">
																{scan.failed} fail
															</span>
														)}
														{scan.warnings > 0 && (
															<span className="text-yellow-600 dark:text-yellow-400 font-medium">
																{scan.warnings} warn
															</span>
														)}
														<span className="text-secondary-400 dark:text-white">
															{score_pct}
														</span>
													</div>
												) : scan.status === "failed" ? (
													<span
														className="text-sm text-red-500 dark:text-red-400 max-w-[200px] truncate block"
														title={scan.error_message || ""}
													>
														{scan.error_message || "Scan failed"}
													</span>
												) : scan.status === "cancelled" ? (
													<span
														className="text-sm text-secondary-500 dark:text-white max-w-[280px] truncate block"
														title={scan.error_message || ""}
													>
														{scan.error_message || "Scan cancelled"}
													</span>
												) : (
													<span className="text-sm text-secondary-400 dark:text-white">
														In progress…
													</span>
												)}
											</td>

											<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm text-secondary-500 dark:text-white">
												<div className="flex items-center gap-1.5">
													<Clock className="h-3.5 w-3.5" />
													{scan.status === "running"
														? formatDistanceToNow(new Date(scan.started_at), {
																addSuffix: false,
															})
														: format_duration(scan.duration_ms)}
												</div>
											</td>

											<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm text-secondary-500 dark:text-white">
												{scan.results_stored} / {scan.total_rules}
											</td>

											<td
												className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm text-secondary-500 dark:text-white"
												title={
													scan.started_at
														? format(
																new Date(scan.started_at),
																"dd MMM yyyy HH:mm",
															)
														: ""
												}
											>
												{scan.started_at
													? formatDistanceToNow(new Date(scan.started_at), {
															addSuffix: true,
														})
													: " -"}
												<RunApiCredential
													run={scan}
													className="max-w-[16rem]"
												/>
											</td>
										</tr>
									);
								})}
							</tbody>
						</table>
					</TableShell>
				)}
			</div>

			{/* Bottom pagination */}
			{total_pages > 1 && (
				<div className="flex justify-center">
					<Pagination
						page={page}
						total_pages={total_pages}
						set_page={set_page}
					/>
				</div>
			)}
		</div>
	);
};

const Pagination = ({ page, total_pages, set_page }) => (
	<div className="flex items-center gap-2">
		<button
			type="button"
			disabled={page === 0}
			onClick={() => set_page(page - 1)}
			className="p-1.5 rounded-lg border border-secondary-200 dark:border-secondary-600 disabled:opacity-40 hover:bg-secondary-100 dark:hover:bg-secondary-700 transition-colors"
		>
			<ChevronLeft className="h-4 w-4" />
		</button>
		<span className="text-sm text-secondary-600 dark:text-white tabular-nums">
			{page + 1} / {total_pages}
		</span>
		<button
			type="button"
			disabled={page + 1 >= total_pages}
			onClick={() => set_page(page + 1)}
			className="p-1.5 rounded-lg border border-secondary-200 dark:border-secondary-600 disabled:opacity-40 hover:bg-secondary-100 dark:hover:bg-secondary-700 transition-colors"
		>
			<ChevronRight className="h-4 w-4" />
		</button>
	</div>
);

export default ScanHistoryTab;

import {
	keepPreviousData,
	useMutation,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import {
	AlertTriangle,
	ArrowDown,
	ArrowUp,
	ArrowUpDown,
	Check,
	CheckSquare,
	ChevronLeft,
	ChevronRight,
	Columns,
	Database,
	Filter,
	GripVertical,
	Lock,
	RefreshCw,
	Server,
	Shield,
	ShieldCheck,
	Square,
	Trash2,
	Unlink,
	Unlock,
	X,
} from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import CountUp from "../components/glass/CountUp";
import LoadError from "../components/LoadError";
import CollapsibleSearch from "../components/layout/CollapsibleSearch";
import PageHeader, { HeaderIconButton } from "../components/layout/PageHeader";
import PageStats from "../components/layout/PageStats";
import ModalPortal from "../components/ui/ModalPortal";
import StatPill from "../components/ui/StatPill";
import TableShell from "../components/ui/TableShell";
import { useDialogFocus } from "../components/ui/useDialogFocus";
import { usePageRefresh } from "../hooks/usePageRefresh";
import { dashboardAPI, repositoryAPI } from "../utils/api";
import { failedToLoad } from "../utils/loadErrors";
import { getOSIcon } from "../utils/osIcons.jsx";
import { getRepoOsInfo } from "../utils/repoOsIcon";

// The summary cards read from their own query, so refreshing the table alone
// left the counts above it unchanged.
const REPOSITORIES_REFRESH_KEYS = [["repositories"], ["repository-stats"]];

const REPOSITORIES_PAGE_SIZE_OPTIONS = [25, 50, 100, 200];
const REPOSITORIES_DEFAULT_PAGE_SIZE = 50;
const REPOSITORIES_PAGE_SIZE_STORAGE_KEY = "repositories-page-size";

// Mirrors the backend sort whitelist in store/repositories.go (repoListSortKey).
const SORTABLE_COLUMN_IDS = new Set([
	"name",
	"url",
	"distribution",
	"security",
	"status",
	"hostCount",
]);

const RepoOsIcon = ({ repo, className }) => {
	const { osType, label } = getRepoOsInfo(repo);
	const Icon = getOSIcon(osType);
	return (
		<span
			role="img"
			aria-label={label}
			title={label}
			data-testid="repo-os-icon"
			className="inline-flex flex-shrink-0"
		>
			<Icon className={className} aria-hidden="true" />
		</span>
	);
};

const Repositories = () => {
	const queryClient = useQueryClient();
	const navigate = useNavigate();
	const [searchParams, setSearchParams] = useSearchParams();
	const searchParam = searchParams.get("search");
	const [searchTerm, setSearchTerm] = useState(() => searchParam || "");
	const [filterType, setFilterType] = useState("all"); // all, secure, insecure
	const [filterStatus, setFilterStatus] = useState("all"); // all, active, inactive
	const [hostFilter, setHostFilter] = useState("");
	const filterStale = searchParams.get("stale") === "true";
	const updateUrlParams = (mutate) => {
		setSearchParams(
			(prev) => {
				const next = new URLSearchParams(prev);
				mutate(next);
				return next;
			},
			{ replace: true },
		);
	};
	const setFilterStale = (value) =>
		updateUrlParams((next) => {
			if (value) next.set("stale", "true");
			else next.delete("stale");
		});
	const [showFilters, setShowFilters] = useState(false);
	const filtersRef = useRef(null);
	const filtersButtonRef = useRef(null);
	const filtersPanelRef = useRef(null);
	const staleToggleId = useId();
	const typeFilterId = useId();
	const statusFilterId = useId();

	const closeFilters = () => {
		setShowFilters(false);
		filtersButtonRef.current?.focus();
	};

	useEffect(() => {
		if (!showFilters) return undefined;
		filtersPanelRef.current?.querySelector("select, button")?.focus();
		const onPointer = (e) => {
			if (filtersRef.current && !filtersRef.current.contains(e.target)) {
				setShowFilters(false);
				if (
					!e.target.closest?.("a, button, input, select, textarea, [tabindex]")
				) {
					setTimeout(() => filtersButtonRef.current?.focus(), 0);
				}
			}
		};
		const onKey = (e) => {
			if (e.key === "Escape") {
				e.preventDefault();
				setShowFilters(false);
				filtersButtonRef.current?.focus();
			}
		};
		document.addEventListener("mousedown", onPointer);
		document.addEventListener("keydown", onKey);
		return () => {
			document.removeEventListener("mousedown", onPointer);
			document.removeEventListener("keydown", onKey);
		};
	}, [showFilters]);
	const [sortField, setSortField] = useState("name");
	const [sortDirection, setSortDirection] = useState("asc");
	const [showColumnSettings, setShowColumnSettings] = useState(false);
	const [deleteModalData, setDeleteModalData] = useState(null);
	const [currentPage, setCurrentPage] = useState(1);
	const [pageSize, setPageSize] = useState(() => {
		const saved = localStorage.getItem(REPOSITORIES_PAGE_SIZE_STORAGE_KEY);
		const parsed = Number.parseInt(saved, 10);
		return REPOSITORIES_PAGE_SIZE_OPTIONS.includes(parsed)
			? parsed
			: REPOSITORIES_DEFAULT_PAGE_SIZE;
	});

	useEffect(() => {
		if (searchParam !== null) setSearchTerm(searchParam);
	}, [searchParam]);

	// Debounce search for backend
	const [debouncedSearch, setDebouncedSearch] = useState(() =>
		(searchParam || "").trim(),
	);
	const searchDebounceRef = useRef(null);
	useEffect(() => {
		if (searchDebounceRef.current) clearTimeout(searchDebounceRef.current);
		searchDebounceRef.current = setTimeout(() => {
			setDebouncedSearch(searchTerm?.trim() || "");
		}, 400);
		return () => {
			if (searchDebounceRef.current) clearTimeout(searchDebounceRef.current);
		};
	}, [searchTerm]);

	// Handle host filter from URL parameter
	useEffect(() => {
		const hostParam = searchParams.get("host");
		if (hostParam) {
			setHostFilter(hostParam);
		}
	}, [searchParams]);

	// Column configuration
	const [columnConfig, setColumnConfig] = useState(() => {
		const defaultConfig = [
			{ id: "name", label: "Repository", visible: true, order: 0 },
			{ id: "url", label: "URL", visible: true, order: 1 },
			{ id: "distribution", label: "Distribution", visible: true, order: 2 },
			{ id: "security", label: "Security", visible: true, order: 3 },
			{ id: "status", label: "Status", visible: true, order: 4 },
			{ id: "hostCount", label: "Hosts", visible: true, order: 5 },
			{ id: "actions", label: "Actions", visible: true, order: 6 },
		];

		const saved = localStorage.getItem("repositories-column-config");
		if (saved) {
			try {
				return JSON.parse(saved);
			} catch (e) {
				console.error("Failed to parse saved column config:", e);
			}
		}
		return defaultConfig;
	});

	const updateColumnConfig = (newConfig) => {
		setColumnConfig(newConfig);
		localStorage.setItem(
			"repositories-column-config",
			JSON.stringify(newConfig),
		);
	};

	// Build backend filter params
	const repoQueryParams = useMemo(() => {
		const params = {
			limit: pageSize,
			offset: (currentPage - 1) * pageSize,
			sort: sortField,
			order: sortDirection,
		};
		if (hostFilter && hostFilter !== "all") params.host = hostFilter;
		if (debouncedSearch) params.search = debouncedSearch;
		if (filterStatus && filterStatus !== "all") params.status = filterStatus;
		if (filterType && filterType !== "all") params.type = filterType;
		if (filterStale) params.stale = true;
		return params;
	}, [
		filterStale,
		hostFilter,
		debouncedSearch,
		filterStatus,
		filterType,
		pageSize,
		currentPage,
		sortField,
		sortDirection,
	]);

	// Fetch repositories
	const repositoriesQuery = useQuery({
		queryKey: ["repositories", repoQueryParams],
		queryFn: () => repositoryAPI.list(repoQueryParams).then((res) => res.data),
		placeholderData: keepPreviousData,
	});

	const { data: repositoriesResponse, isLoading } = repositoriesQuery;

	const { refresh: refreshRepositories, isRefreshing } = usePageRefresh(
		REPOSITORIES_REFRESH_KEYS,
	);
	const repositories = repositoriesResponse?.items || [];
	const totalRepositories = repositoriesResponse?.total || 0;
	const totalPages = Math.max(1, Math.ceil(totalRepositories / pageSize));
	const pageStart =
		totalRepositories === 0 ? 0 : (repositoriesResponse?.offset || 0) + 1;
	const pageEnd = Math.min(
		(repositoriesResponse?.offset || 0) + repositories.length,
		totalRepositories,
	);

	// Fetch repository statistics
	const statsQuery = useQuery({
		queryKey: ["repository-stats"],
		queryFn: () => repositoryAPI.getStats().then((res) => res.data),
	});

	const stats = statsQuery.data;
	const noFigure = failedToLoad(statsQuery) ? "-" : 0;

	// Fetch host information when filtering by host. The fetch is
	// filter-independent, so the key must be too: keying it on `hostFilter`
	// re-pulled 5000 rows for every distinct filter value.
	const { data: hosts } = useQuery({
		queryKey: ["hostOptions"],
		queryFn: () =>
			dashboardAPI.getHostOptions({ limit: 5000 }).then((res) => res.data),
		staleTime: 5 * 60 * 1000,
		enabled: !!hostFilter,
	});

	// Get the filtered host information
	const filteredHost = hosts?.find((host) => host.id === hostFilter);

	// Delete repository mutation
	const deleteRepositoryMutation = useMutation({
		mutationFn: (repositoryId) => repositoryAPI.delete(repositoryId),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["repositories"] });
			queryClient.invalidateQueries({ queryKey: ["repository-stats"] });
		},
	});

	// Get visible columns in order
	const visibleColumns = columnConfig
		.filter((col) => col.visible)
		.sort((a, b) => a.order - b.order);

	// Sorting functions
	const handleSort = (field) => {
		if (sortField === field) {
			setSortDirection(sortDirection === "asc" ? "desc" : "asc");
		} else {
			setSortField(field);
			setSortDirection("asc");
		}
	};

	const getSortIcon = (field) => {
		if (sortField !== field) return <ArrowUpDown className="h-4 w-4" />;
		return sortDirection === "asc" ? (
			<ArrowUp className="h-4 w-4" />
		) : (
			<ArrowDown className="h-4 w-4" />
		);
	};

	// Column management functions
	const toggleColumnVisibility = (columnId) => {
		const newConfig = columnConfig.map((col) =>
			col.id === columnId ? { ...col, visible: !col.visible } : col,
		);
		updateColumnConfig(newConfig);
	};

	const reorderColumns = (fromIndex, toIndex) => {
		const newConfig = [...columnConfig];
		const [movedColumn] = newConfig.splice(fromIndex, 1);
		newConfig.splice(toIndex, 0, movedColumn);

		// Update order values
		const updatedConfig = newConfig.map((col, index) => ({
			...col,
			order: index,
		}));
		updateColumnConfig(updatedConfig);
	};

	const resetColumns = () => {
		const defaultConfig = [
			{ id: "name", label: "Repository", visible: true, order: 0 },
			{ id: "url", label: "URL", visible: true, order: 1 },
			{ id: "distribution", label: "Distribution", visible: true, order: 2 },
			{ id: "security", label: "Security", visible: true, order: 3 },
			{ id: "status", label: "Status", visible: true, order: 4 },
			{ id: "hostCount", label: "Hosts", visible: true, order: 5 },
			{ id: "actions", label: "Actions", visible: true, order: 6 },
		];
		updateColumnConfig(defaultConfig);
	};

	const handleDeleteRepository = (repo, e) => {
		e.preventDefault();
		e.stopPropagation();

		setDeleteModalData({
			id: repo.id,
			name: repo.name,
			hostCount: repo.hostCount || 0,
		});
	};

	const handleRowClick = (repo) => {
		navigate(`/repositories/${repo.id}`);
	};

	const confirmDelete = () => {
		if (deleteModalData) {
			deleteRepositoryMutation.mutate(deleteModalData.id);
			setDeleteModalData(null);
		}
	};

	const cancelDelete = () => {
		setDeleteModalData(null);
	};

	const deletePanelRef = useRef(null);
	const deleteCancelRef = useRef(null);
	useDialogFocus(deletePanelRef, {
		isOpen: Boolean(deleteModalData),
		onClose: () => {
			if (!deleteRepositoryMutation.isPending) cancelDelete();
		},
		initialFocusRef: deleteCancelRef,
	});

	// Repositories are filtered, sorted, and paginated by the backend.
	const filteredAndSortedRepositories = useMemo(() => {
		return repositories || [];
	}, [repositories]);

	// biome-ignore lint/correctness/useExhaustiveDependencies: Reset to the first page when filters, sorting, or page size change.
	useEffect(() => {
		setCurrentPage(1);
	}, [
		debouncedSearch,
		filterType,
		filterStatus,
		filterStale,
		hostFilter,
		pageSize,
		sortField,
		sortDirection,
	]);

	// Clamp the page once totals are known. Deleting the last rows on the final
	// page otherwise leaves "Page 5 of 3" over an empty table until the next
	// filter change.
	useEffect(() => {
		if (!repositoriesResponse) return;
		if (currentPage <= totalPages) return;
		setCurrentPage(totalPages);
	}, [repositoriesResponse, currentPage, totalPages]);

	const handlePageSizeChange = (nextPageSize) => {
		setPageSize(nextPageSize);
		localStorage.setItem(
			REPOSITORIES_PAGE_SIZE_STORAGE_KEY,
			String(nextPageSize),
		);
	};

	if (isLoading) {
		return (
			<div className="flex items-center justify-center h-64">
				<div className="animate-spin rounded-full h-8 w-8 border-b-2 border-primary-600"></div>
			</div>
		);
	}

	if (failedToLoad(repositoriesQuery)) {
		return <LoadError query={repositoriesQuery} what="the repositories" />;
	}

	const clearHostFilter = () => {
		setHostFilter("");
		updateUrlParams((next) => next.delete("host"));
	};

	const resetFilters = () => {
		setFilterType("all");
		setFilterStatus("all");
		setHostFilter("");
		updateUrlParams((next) => {
			next.delete("host");
			next.delete("stale");
		});
	};

	const activeFilterChips = [
		hostFilter &&
			hostFilter !== "all" && {
				key: "host",
				label: filteredHost?.friendly_name
					? `Host: ${filteredHost.friendly_name}`
					: "Host",
				clear: clearHostFilter,
			},
		filterType !== "all" && {
			key: "type",
			label:
				filterType === "secure"
					? "Security: HTTPS only"
					: "Security: HTTP only",
			clear: () => setFilterType("all"),
		},
		filterStatus !== "all" && {
			key: "status",
			label: filterStatus === "active" ? "Status: Active" : "Status: Inactive",
			clear: () => setFilterStatus("all"),
		},
		filterStale && {
			key: "stale",
			label: "Stale (no hosts)",
			clear: () => setFilterStale(false),
		},
	].filter(Boolean);

	const noFiltersApplied = activeFilterChips.length === 0 && !debouncedSearch;
	const onlyStaleApplied =
		filterStale && activeFilterChips.length === 1 && !debouncedSearch;

	const selectClass =
		"w-full border border-secondary-300 dark:border-secondary-600 rounded-lg px-3 py-2 focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white min-h-[44px] sm:min-h-0";
	const labelClass =
		"block text-sm font-medium text-secondary-700 dark:text-secondary-200 mb-1";

	const filtersPanel = (
		<>
			<div className="space-y-3">
				<div>
					<label htmlFor={typeFilterId} className={labelClass}>
						Security
					</label>
					<select
						id={typeFilterId}
						value={filterType}
						onChange={(e) => setFilterType(e.target.value)}
						className={selectClass}
					>
						<option value="all">All Security Types</option>
						<option value="secure">HTTPS Only</option>
						<option value="insecure">HTTP Only</option>
					</select>
				</div>
				<div>
					<label htmlFor={statusFilterId} className={labelClass}>
						Status
					</label>
					<select
						id={statusFilterId}
						value={filterStatus}
						onChange={(e) => setFilterStatus(e.target.value)}
						className={selectClass}
					>
						<option value="all">All Statuses</option>
						<option value="active">Active Only</option>
						<option value="inactive">Inactive Only</option>
					</select>
				</div>
				<button
					id={staleToggleId}
					type="button"
					role="switch"
					aria-checked={filterStale}
					onClick={() => setFilterStale(!filterStale)}
					className="flex w-full items-center justify-between gap-3 text-left min-h-[44px] sm:min-h-0"
				>
					<span className={`${labelClass} mb-0`}>Stale (no hosts)</span>
					{filterStale ? (
						<CheckSquare className="h-5 w-5 text-primary-600 dark:text-primary-400" />
					) : (
						<Square className="h-5 w-5 text-secondary-400 dark:text-secondary-300" />
					)}
				</button>
			</div>
			<div className="flex items-center justify-between gap-2 pt-1">
				<button
					type="button"
					onClick={resetFilters}
					className="btn-outline min-h-[44px] sm:min-h-0"
				>
					Clear filters
				</button>
				<button
					type="button"
					onClick={closeFilters}
					className="btn-primary min-h-[44px] sm:min-h-0"
				>
					Done
				</button>
			</div>
		</>
	);

	const repositoriesToolbar = (
		<div className="flex w-full min-w-0 flex-wrap md:flex-nowrap items-center gap-2">
			<CollapsibleSearch
				value={searchTerm}
				onChange={setSearchTerm}
				placeholder="Search repositories..."
				label="Search repositories"
			/>
			<div className="flex flex-shrink-0 items-center gap-2">
				<div ref={filtersRef} className="relative">
					<button
						ref={filtersButtonRef}
						type="button"
						onClick={() => setShowFilters(!showFilters)}
						aria-label={
							activeFilterChips.length > 0
								? `Filters (${activeFilterChips.length} active)`
								: "Filters"
						}
						aria-expanded={showFilters}
						aria-haspopup="dialog"
						className={`btn-outline flex items-center gap-1.5 sm:gap-2 px-2 xl:px-4 min-h-[44px] md:min-h-0 md:h-[38px] text-xs sm:text-sm ${showFilters ? "bg-primary-50 border-primary-300" : ""}`}
					>
						<Filter className="h-4 w-4 flex-shrink-0" />
						<span className="hidden xl:inline">Filters</span>
						{activeFilterChips.length > 0 && (
							<span className="inline-flex items-center justify-center min-w-[1.25rem] h-5 px-1 rounded-md bg-primary-600 text-white text-xs font-semibold">
								{activeFilterChips.length}
							</span>
						)}
					</button>
					{showFilters && (
						<div
							ref={filtersPanelRef}
							role="dialog"
							aria-label="Repository filters"
							className="absolute left-0 sm:left-auto sm:right-0 top-full mt-2 z-30 w-[min(20rem,calc(100vw-2rem))] rounded-xl border border-secondary-200 dark:border-secondary-600 bg-white dark:bg-secondary-800 shadow-xl p-4 space-y-3"
						>
							{filtersPanel}
						</div>
					)}
				</div>
				<button
					type="button"
					onClick={() => setShowColumnSettings(true)}
					aria-label="Columns"
					className="btn-outline flex items-center gap-1.5 sm:gap-2 px-2 xl:px-4 min-h-[44px] md:min-h-0 md:h-[38px] text-xs sm:text-sm"
				>
					<Columns className="h-4 w-4 flex-shrink-0" />
					<span className="hidden xl:inline">Columns</span>
				</button>
			</div>
		</div>
	);

	return (
		<div className="min-h-[calc(100vh-var(--app-main-inset))] flex flex-col">
			{/* Delete Confirmation Modal */}
			{deleteModalData && (
				<ModalPortal>
					<div className="fixed inset-0 bg-black/50 flex items-center justify-center z-[120]">
						<button
							type="button"
							onClick={cancelDelete}
							className="fixed inset-0 cursor-default"
							aria-label="Close modal"
							disabled={deleteRepositoryMutation.isPending}
						/>
						<div
							ref={deletePanelRef}
							role="dialog"
							aria-modal="true"
							aria-labelledby="delete-repository-title"
							className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-md w-full mx-4 relative z-10"
						>
							<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600">
								<div className="flex items-center justify-between gap-3">
									<div className="flex items-center gap-3 min-w-0">
										<div className="w-10 h-10 bg-danger-100 dark:bg-danger-900 rounded-full flex items-center justify-center flex-shrink-0">
											<AlertTriangle className="h-5 w-5 text-danger-600 dark:text-danger-400" />
										</div>
										<div className="min-w-0">
											<h3
												id="delete-repository-title"
												className="text-lg font-medium text-secondary-900 dark:text-white"
											>
												Delete Repository
											</h3>
											<p className="text-sm text-secondary-600 dark:text-white">
												This action cannot be undone
											</p>
										</div>
									</div>
									<button
										type="button"
										onClick={cancelDelete}
										className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 disabled:opacity-50 disabled:cursor-not-allowed flex-shrink-0"
										aria-label="Close"
										disabled={deleteRepositoryMutation.isPending}
									>
										<X className="h-5 w-5" />
									</button>
								</div>
							</div>
							<div className="px-6 py-4">
								<p className="text-secondary-700 dark:text-white">
									Are you sure you want to delete{" "}
									<span className="font-semibold">
										"{deleteModalData.name}"
									</span>
									?
								</p>
								{deleteModalData.hostCount > 0 && (
									<div className="mt-3 p-3 bg-danger-50 dark:bg-danger-900 border border-danger-200 dark:border-danger-700 rounded-md">
										<p className="text-sm text-danger-800 dark:text-danger-200">
											<strong>Warning:</strong> This repository is currently
											assigned to {deleteModalData.hostCount} host
											{deleteModalData.hostCount !== 1 ? "s" : ""}.
										</p>
									</div>
								)}
							</div>
							<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex justify-end gap-3">
								<button
									ref={deleteCancelRef}
									type="button"
									onClick={cancelDelete}
									className="btn-outline"
									disabled={deleteRepositoryMutation.isPending}
								>
									Cancel
								</button>
								<button
									type="button"
									onClick={confirmDelete}
									className="btn-danger disabled:opacity-50 disabled:cursor-not-allowed"
									disabled={deleteRepositoryMutation.isPending}
								>
									{deleteRepositoryMutation.isPending
										? "Deleting..."
										: "Delete Repository"}
								</button>
							</div>
						</div>
					</div>
				</ModalPortal>
			)}

			<PageHeader
				toolbar={repositoriesToolbar}
				actions={
					<HeaderIconButton
						icon={RefreshCw}
						label="Refresh repositories data"
						onClick={() => refreshRepositories()}
						disabled={isRefreshing}
						spinning={isRefreshing}
					/>
				}
			/>

			<PageStats count={5}>
				<StatPill
					icon={Database}
					iconClass="text-primary-600"
					label="Total Repositories"
					short="Total"
					value={<CountUp value={stats?.totalRepositories || noFigure} />}
					onClick={() => {
						setFilterType("all");
						setFilterStatus("all");
						setFilterStale(false);
						setSearchTerm("");
					}}
					title="Click to clear all repository filters"
				/>
				<StatPill
					icon={Server}
					iconClass="text-success-600"
					label="Active Repositories"
					short="Active"
					value={<CountUp value={stats?.activeRepositories || noFigure} />}
					onClick={() => {
						setFilterStatus("active");
						setFilterStale(false);
						setFilterType("all");
						setSearchTerm("");
					}}
					title="Click to filter active repositories only"
				/>
				<StatPill
					icon={Shield}
					iconClass="text-warning-600"
					label="Secure (HTTPS)"
					short="HTTPS"
					value={<CountUp value={stats?.secureRepositories || noFigure} />}
					onClick={() => {
						setFilterType("secure");
						setFilterStale(false);
						setFilterStatus("all");
						setSearchTerm("");
					}}
					title="Click to filter HTTPS repositories only"
				/>
				<StatPill
					icon={Unlink}
					iconClass="text-secondary-500"
					label="Stale Repositories"
					short="Stale"
					value={<CountUp value={stats?.staleRepositories || noFigure} />}
					onClick={() => {
						setFilterStale(true);
						setFilterType("all");
						setFilterStatus("all");
						setSearchTerm("");
					}}
					title="Repositories assigned to no hosts"
				/>
				<StatPill
					icon={ShieldCheck}
					iconClass="text-danger-600"
					label="Security Score"
					short="Score"
					value={
						<CountUp
							value={
								failedToLoad(statsQuery)
									? "-"
									: `${stats?.securityPercentage || 0}%`
							}
						/>
					}
				/>
			</PageStats>

			{/* Repositories List */}
			<div className="card flex-1 flex flex-col md:overflow-hidden min-h-0">
				<div className="px-4 py-4 sm:p-4 flex-1 flex flex-col md:overflow-hidden min-h-0">
					{activeFilterChips.length > 0 && (
						<div className="mb-4 flex flex-wrap items-center gap-2">
							{activeFilterChips.map((chip) => (
								<button
									key={chip.key}
									type="button"
									data-filter-chip={chip.key}
									onClick={chip.clear}
									aria-label={`Remove filter ${chip.label}`}
									className="relative inline-flex items-center gap-1 h-7 px-2 rounded-md text-xs font-medium bg-primary-50 text-primary-700 hover:bg-primary-100 dark:bg-primary-900/30 dark:text-primary-200 dark:hover:bg-primary-900/50 transition-colors before:absolute before:inset-x-0 before:-inset-y-2 before:content-[''] sm:before:hidden"
								>
									{chip.label}
									<X className="h-3.5 w-3.5" />
								</button>
							))}
							<button
								type="button"
								onClick={resetFilters}
								className="text-xs font-medium text-secondary-600 hover:text-secondary-900 dark:text-secondary-300 dark:hover:text-white min-h-[44px] sm:min-h-0 px-1"
							>
								Clear all
							</button>
						</div>
					)}

					<div className="flex-1 overflow-hidden">
						{filteredAndSortedRepositories.length === 0 ? (
							<div className="text-center py-8">
								<Database className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
								<p className="text-secondary-500 dark:text-white">
									{noFiltersApplied
										? "No repositories found"
										: onlyStaleApplied
											? "No stale repositories. Every repository is assigned to at least one host."
											: "No repositories match your filters"}
								</p>
								{noFiltersApplied && (
									<p className="text-sm text-secondary-400 dark:text-white mt-2">
										No repositories have been reported by your hosts yet
									</p>
								)}
							</div>
						) : (
							<>
								{/* Mobile Card Layout */}
								<div className="md:hidden space-y-3 overflow-y-auto h-full pb-4">
									{filteredAndSortedRepositories.map((repo) => {
										const isSecure =
											repo.isSecure !== undefined
												? repo.isSecure
												: repo.url.startsWith("https://");
										return (
											// biome-ignore lint/a11y/useSemanticElements: Complex card layout requires div
											<div
												key={repo.id}
												role="button"
												tabIndex={0}
												onClick={() => handleRowClick(repo)}
												onKeyDown={(e) => {
													if (e.key === "Enter" || e.key === " ") {
														e.preventDefault();
														handleRowClick(repo);
													}
												}}
												className="card p-4 space-y-3 cursor-pointer hover:shadow-card-hover dark:hover:shadow-card-hover-dark transition-shadow w-full"
											>
												{/* Header with name and status */}
												<div className="flex items-start justify-between gap-3">
													<div className="flex items-center gap-2 flex-1 min-w-0">
														<RepoOsIcon repo={repo} className="h-5 w-5" />
														<div className="flex-1 min-w-0">
															<h3 className="text-base font-semibold text-secondary-900 dark:text-white truncate">
																{repo.name}
															</h3>
															{visibleColumns.some(
																(col) => col.id === "distribution",
															) && (
																<p className="text-sm text-secondary-500 dark:text-white mt-0.5">
																	{repo.distribution}
																</p>
															)}
														</div>
													</div>
													{visibleColumns.some(
														(col) => col.id === "status",
													) && (
														<span
															className={`flex-shrink-0 ${
																repo.is_active
																	? "badge-success"
																	: "badge-danger"
															}`}
														>
															{repo.is_active ? "Active" : "Inactive"}
														</span>
													)}
												</div>

												{/* URL */}
												{visibleColumns.some((col) => col.id === "url") && (
													<div>
														<p className="text-xs text-secondary-500 dark:text-white mb-1">
															URL
														</p>
														<p
															className="text-sm text-secondary-900 dark:text-white font-mono truncate"
															title={repo.url}
														>
															{repo.url}
														</p>
													</div>
												)}

												{/* Security and Hosts */}
												<div className="flex flex-wrap items-center gap-3 pt-2 border-t border-secondary-200 dark:border-secondary-600">
													{visibleColumns.some(
														(col) => col.id === "security",
													) && (
														<div className="flex items-center gap-1">
															{isSecure ? (
																<>
																	<Lock className="h-4 w-4 text-green-600" />
																	<span className="text-sm text-green-600 font-medium">
																		Secure
																	</span>
																</>
															) : (
																<>
																	<Unlock className="h-4 w-4 text-orange-600" />
																	<span className="text-sm text-orange-600 font-medium">
																		Insecure
																	</span>
																</>
															)}
														</div>
													)}
													{visibleColumns.some(
														(col) => col.id === "hostCount",
													) && (
														<div className="flex items-center gap-1">
															<span className="text-sm text-secondary-700 dark:text-white">
																{repo.hostCount} Host
																{repo.hostCount !== 1 ? "s" : ""}
															</span>
														</div>
													)}
												</div>

												{/* Actions */}
												{visibleColumns.some((col) => col.id === "actions") && (
													<div className="flex items-center justify-end pt-2 border-t border-secondary-200 dark:border-secondary-600">
														<button
															type="button"
															onClick={(e) => {
																e.stopPropagation();
																handleDeleteRepository(repo, e);
															}}
															className="text-orange-600 hover:text-red-900 dark:text-orange-600 dark:hover:text-red-400 flex items-center gap-1"
															disabled={deleteRepositoryMutation.isPending}
															title="Delete repository"
														>
															<Trash2 className="h-4 w-4" />
															<span className="text-sm">Delete</span>
														</button>
													</div>
												)}
											</div>
										);
									})}
								</div>

								{/* Desktop Table Layout */}
								<TableShell className="hidden md:block h-full">
									<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
										<thead className="bg-secondary-50 dark:bg-secondary-700 sticky top-0 z-10">
											<tr>
												{visibleColumns.map((column) => (
													<th
														key={column.id}
														className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white"
													>
														{SORTABLE_COLUMN_IDS.has(column.id) ? (
															<button
																type="button"
																onClick={() => handleSort(column.id)}
																className="th-sort"
															>
																{column.label}
																{getSortIcon(column.id)}
															</button>
														) : (
															<span className="flex items-center justify-start">
																{column.label}
															</span>
														)}
													</th>
												))}
											</tr>
										</thead>
										<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
											{filteredAndSortedRepositories.map((repo) => (
												<tr
													key={repo.id}
													className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors cursor-pointer"
													onClick={() => handleRowClick(repo)}
												>
													{visibleColumns.map((column) => (
														<td
															key={column.id}
															className="px-4 py-2 whitespace-nowrap text-left"
														>
															{renderCellContent(column, repo)}
														</td>
													))}
												</tr>
											))}
										</tbody>
									</table>
								</TableShell>
							</>
						)}
					</div>
				</div>
				{totalRepositories > 0 && (
					<div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-3 px-4 py-3 border-t border-secondary-200 dark:border-secondary-600">
						<div className="flex flex-col sm:flex-row sm:items-center gap-3 sm:gap-4">
							<div className="flex items-center gap-2">
								<span className="text-sm text-secondary-700 dark:text-white">
									Rows per page:
								</span>
								<select
									value={pageSize}
									onChange={(e) =>
										handlePageSizeChange(Number.parseInt(e.target.value, 10))
									}
									className="text-sm border border-secondary-300 dark:border-secondary-600 rounded px-2 py-1 bg-white dark:bg-secondary-700 text-secondary-900 dark:text-white min-h-[36px]"
								>
									{REPOSITORIES_PAGE_SIZE_OPTIONS.map((size) => (
										<option key={size} value={size}>
											{size}
										</option>
									))}
								</select>
							</div>
							<span className="text-sm text-secondary-700 dark:text-white">
								{pageStart}-{pageEnd} of {totalRepositories}
							</span>
						</div>
						<div className="flex items-center gap-2">
							<button
								type="button"
								onClick={() => setCurrentPage((page) => Math.max(page - 1, 1))}
								disabled={currentPage <= 1}
								className="p-2 rounded border border-secondary-300 dark:border-secondary-600 hover:bg-secondary-100 dark:hover:bg-secondary-600 disabled:opacity-50 disabled:cursor-not-allowed"
								aria-label="Previous repositories page"
							>
								<ChevronLeft className="h-4 w-4" />
							</button>
							<span className="text-sm text-secondary-700 dark:text-white">
								Page {currentPage} of {totalPages}
							</span>
							<button
								type="button"
								onClick={() =>
									setCurrentPage((page) => Math.min(page + 1, totalPages))
								}
								disabled={currentPage >= totalPages}
								className="p-2 rounded border border-secondary-300 dark:border-secondary-600 hover:bg-secondary-100 dark:hover:bg-secondary-600 disabled:opacity-50 disabled:cursor-not-allowed"
								aria-label="Next repositories page"
							>
								<ChevronRight className="h-4 w-4" />
							</button>
						</div>
					</div>
				)}
			</div>

			{/* Column Settings Modal */}
			{showColumnSettings && (
				<ColumnSettingsModal
					columnConfig={columnConfig}
					onClose={() => setShowColumnSettings(false)}
					onToggleVisibility={toggleColumnVisibility}
					onReorder={reorderColumns}
					onReset={resetColumns}
				/>
			)}
		</div>
	);

	// Render cell content based on column type
	function renderCellContent(column, repo) {
		switch (column.id) {
			case "name":
				return (
					<div className="flex items-center">
						<span className="mr-3 inline-flex">
							<RepoOsIcon repo={repo} className="h-5 w-5" />
						</span>
						<div>
							<div className="text-sm font-medium text-secondary-900 dark:text-white">
								{repo.name}
							</div>
						</div>
					</div>
				);
			case "url":
				return (
					<div
						className="text-sm text-secondary-900 dark:text-white max-w-xs truncate"
						title={repo.url}
					>
						{repo.url}
					</div>
				);
			case "distribution":
				return (
					<div className="text-sm text-secondary-900 dark:text-white">
						{repo.distribution}
					</div>
				);
			case "security": {
				const isSecure =
					repo.isSecure !== undefined
						? repo.isSecure
						: repo.url.startsWith("https://");
				return (
					<div className="flex items-center justify-start">
						{isSecure ? (
							<div className="flex items-center gap-1 text-green-600">
								<Lock className="h-4 w-4" />
								<span className="text-sm">Secure</span>
							</div>
						) : (
							<div className="flex items-center gap-1 text-orange-600">
								<Unlock className="h-4 w-4" />
								<span className="text-sm">Insecure</span>
							</div>
						)}
					</div>
				);
			}
			case "status":
				return (
					<span className={repo.is_active ? "badge-success" : "badge-danger"}>
						{repo.is_active ? "Active" : "Inactive"}
					</span>
				);
			case "hostCount":
				return (
					<div className="flex items-center justify-start gap-1 text-sm text-secondary-900 dark:text-white">
						<span data-testid="repo-host-count">
							{repo.hostCount}
							<span className="sr-only">
								{repo.hostCount === 1 ? " host" : " hosts"}
							</span>
						</span>
					</div>
				);
			case "actions":
				return (
					<div className="flex items-center justify-start">
						<button
							type="button"
							onClick={(e) => handleDeleteRepository(repo, e)}
							className="text-orange-600 hover:text-red-900 dark:text-orange-600 dark:hover:text-red-400 flex items-center gap-1"
							disabled={deleteRepositoryMutation.isPending}
							title="Delete repository"
						>
							<Trash2 className="h-4 w-4" />
						</button>
					</div>
				);
			default:
				return null;
		}
	}
};

// Column Settings Modal Component
const ColumnSettingsModal = ({
	columnConfig,
	onClose,
	onToggleVisibility,
	onReorder,
	onReset,
}) => {
	const [draggedIndex, setDraggedIndex] = useState(null);
	const panelRef = useRef(null);
	useDialogFocus(panelRef, { isOpen: true, onClose });

	const handleDragStart = (e, index) => {
		setDraggedIndex(index);
		e.dataTransfer.effectAllowed = "move";
	};

	const handleDragOver = (e) => {
		e.preventDefault();
		e.dataTransfer.dropEffect = "move";
	};

	const handleDrop = (e, dropIndex) => {
		e.preventDefault();
		if (draggedIndex !== null && draggedIndex !== dropIndex) {
			onReorder(draggedIndex, dropIndex);
		}
		setDraggedIndex(null);
	};

	const handleDragEnd = () => {
		setDraggedIndex(null);
	};

	const modal = (
		<div className="fixed inset-0 bg-black bg-opacity-50 flex items-center justify-center z-[120]">
			<div
				ref={panelRef}
				role="dialog"
				aria-modal="true"
				aria-labelledby="repositories-column-settings-title"
				className="bg-white dark:bg-secondary-800 rounded-lg p-6 w-full max-w-md"
			>
				<div className="flex justify-between items-center mb-4">
					<h3
						id="repositories-column-settings-title"
						className="text-lg font-medium text-secondary-900 dark:text-white"
					>
						Column Settings
					</h3>
					<button
						type="button"
						onClick={onClose}
						aria-label="Close"
						className="text-secondary-400 hover:text-secondary-600 dark:text-white dark:hover:text-secondary-300"
					>
						<X className="h-5 w-5" />
					</button>
				</div>

				<div className="space-y-3">
					{columnConfig.map((column, index) => (
						// biome-ignore lint/a11y/useSemanticElements: Draggable element requires div
						<div
							key={column.id}
							role="button"
							tabIndex={0}
							draggable
							onDragStart={(e) => handleDragStart(e, index)}
							onDragOver={handleDragOver}
							onDrop={(e) => handleDrop(e, index)}
							onDragEnd={handleDragEnd}
							className="flex items-center justify-between p-3 bg-secondary-50 dark:bg-secondary-700 rounded-lg cursor-move hover:bg-secondary-100 dark:hover:bg-secondary-600 transition-colors w-full"
						>
							<div className="flex items-center gap-3">
								<GripVertical className="h-4 w-4 text-secondary-400" />
								<span className="text-sm font-medium text-secondary-900 dark:text-white">
									{column.label}
								</span>
							</div>
							<button
								type="button"
								onClick={(e) => {
									e.stopPropagation();
									onToggleVisibility(column.id);
								}}
								className={`w-4 h-4 rounded border-2 flex items-center justify-center ${
									column.visible
										? "bg-primary-600 border-primary-600"
										: "bg-white dark:bg-secondary-800 border-secondary-300 dark:border-secondary-600"
								}`}
							>
								{column.visible && <Check className="h-3 w-3 text-white" />}
							</button>
						</div>
					))}
				</div>

				<div className="flex justify-between mt-6">
					<button type="button" onClick={onReset} className="btn-outline">
						Reset to Default
					</button>
					<button type="button" onClick={onClose} className="btn-primary">
						Done
					</button>
				</div>
			</div>
		</div>
	);

	return <ModalPortal>{modal}</ModalPortal>;
};

export default Repositories;

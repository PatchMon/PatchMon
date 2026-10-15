import {
	keepPreviousData,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import {
	AlertTriangle,
	ArrowDown,
	ArrowUp,
	ArrowUpDown,
	CheckSquare,
	ChevronLeft,
	ChevronRight,
	Columns,
	Eye as EyeIcon,
	EyeOff as EyeOffIcon,
	GripVertical,
	Info,
	Package,
	RefreshCw,
	Search,
	Server,
	Shield,
	Square,
	Wrench,
	X,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import {
	BrewStatusBadges,
	DeprecatedOnMacsHint,
	HomepageLink,
	MacPackageSourceBadge,
	MacPackageSourceIcon,
	PossibleAppStoreUpdate,
} from "../components/macos/MacPackageSourceBadge";
import { MAC_PACKAGE_SOURCE_SEGMENTS } from "../components/macos/macSourceSegments";
import PatchWizard from "../components/PatchWizard";
import ModalPortal from "../components/ui/ModalPortal";
import { useAuth } from "../contexts/AuthContext";
import { useToast } from "../contexts/ToastContext";
import { useHasMacHosts } from "../hooks/useHasMacHosts";
import { usePageRefresh } from "../hooks/usePageRefresh";
import { dashboardAPI, packagesAPI } from "../utils/api";
import {
	APP_STORE_PATCH_NOTE,
	firstMacHostRow,
	isMacOSHost,
	MAC_PACKAGE_SOURCE_LABELS,
	MACOS_PATCH_ALL_TITLE,
	macRowSource,
	packageCategoryLabel,
	possibleAppStoreUpdate,
} from "../utils/macosAgent";
import {
	isPendingRestart,
	RESTART_REQUIRED_BADGE,
	windowsBadges,
	windowsPatchInfo,
	windowsSourceLabel,
} from "../utils/windowsPatching";

// The table, the stat cards and the host filter are three separate queries.
const PACKAGES_REFRESH_KEYS = [
	["packages"],
	["dashboardStats"],
	["packagesHostStats"],
	["packageCategories"],
];

const PACKAGES_PAGE_SIZE_OPTIONS = [25, 50, 100, 200];

// Mirrors the server-side sort whitelist (packageListSortKey /
// packagesListSortColumn). Columns outside this set render without a sort
// control because the backend would silently fall back to name.
const PACKAGES_SORTABLE_COLUMNS = new Set([
	"name",
	"category",
	"packageHosts",
	"status",
	"latestVersion",
]);

function formatRepoName(name) {
	if (!name) return "\u2014";
	if (name.startsWith("deb-src-")) return name.slice(8);
	if (name.startsWith("deb-")) return name.slice(4);
	return name;
}

const PACKAGE_COLUMN_WIDTH = {
	category: "w-40",
	packageHosts: "w-28",
	status: "w-56",
	latestVersion: "w-40",
	sourceRepos: "w-48",
};

const WindowsPackageTags = ({ info }) => {
	const source = windowsSourceLabel(info);
	const badges = windowsBadges(info).filter((b) => b.key !== "not-patchable");
	if (!source && badges.length === 0) return null;
	return (
		<div className="flex flex-wrap items-center gap-1 mt-1">
			{source && (
				<span
					className={
						info.patchable || info.reason === "not_pending"
							? "text-xs text-secondary-500 dark:text-secondary-300"
							: "badge-secondary"
					}
					title={info.reasonText || undefined}
				>
					{source}
				</span>
			)}
			{badges.map((b) => (
				<span key={b.key} className={b.className} title={b.title}>
					{b.label}
				</span>
			))}
		</div>
	);
};

const FilterToggle = ({ active, onClick, label, title }) => (
	<button
		type="button"
		onClick={onClick}
		aria-pressed={active}
		title={title}
		className={`btn-outline flex items-center gap-2 px-3 py-2 min-h-[44px] md:min-h-0 text-sm ${
			active ? "bg-primary-50 border-primary-300 dark:bg-primary-900/30" : ""
		}`}
	>
		{active ? (
			<CheckSquare className="h-4 w-4 text-primary-600" />
		) : (
			<Square className="h-4 w-4 text-secondary-400" />
		)}
		{label}
	</button>
);

const Packages = () => {
	const navigate = useNavigate();
	const queryClient = useQueryClient();
	const toast = useToast();
	const { canManageHosts } = useAuth();
	const [searchTerm, setSearchTerm] = useState("");
	const [categoryFilter, setCategoryFilter] = useState("all");
	const [updateStatusFilter, setUpdateStatusFilter] = useState("all-packages");
	const [hostFilter, setHostFilter] = useState("all");
	const [sortField, setSortField] = useState("status");
	const [sortDirection, setSortDirection] = useState("asc");
	const [showColumnSettings, setShowColumnSettings] = useState(false);
	const [descriptionModal, setDescriptionModal] = useState(null); // { packageName, description }
	const [showPatchConfirmModal, setShowPatchConfirmModal] = useState(false);
	const [showPatchPackageMultiHostModal, setShowPatchPackageMultiHostModal] =
		useState(false);
	const [selectedPackages, setSelectedPackages] = useState([]); // package names (pkg.name)
	const [selectedPackageMeta, setSelectedPackageMeta] = useState({});
	const [currentPage, setCurrentPage] = useState(1);
	const [pageSize, setPageSize] = useState(() => {
		const saved = localStorage.getItem("packages-page-size");
		if (saved) {
			const parsedSize = parseInt(saved, 10);
			// Validate that the saved page size is one of the allowed values
			if (PACKAGES_PAGE_SIZE_OPTIONS.includes(parsedSize)) {
				return parsedSize;
			}
		}
		return 25; // Default fallback
	});
	const [searchParams, setSearchParams] = useSearchParams();

	// Debounce search for backend (avoid refetch on every keystroke)
	const [debouncedSearch, setDebouncedSearch] = useState("");
	const searchDebounceRef = useRef(null);
	useEffect(() => {
		if (searchDebounceRef.current) clearTimeout(searchDebounceRef.current);
		searchDebounceRef.current = setTimeout(() => {
			setDebouncedSearch(searchTerm.trim());
		}, 400);
		return () => {
			if (searchDebounceRef.current) clearTimeout(searchDebounceRef.current);
		};
	}, [searchTerm]);

	// The URL is the source of truth for these two filters. Each effect depends
	// on its own param so writing one cannot reset the other.
	const hostParam = searchParams.get("host");
	const filterParam = searchParams.get("filter");
	const categoryParam = searchParams.get("category");
	const deprecatedOnly = searchParams.get("deprecated") === "1";
	const requestedOnly = searchParams.get("requested") === "1";
	const hasMacHosts = useHasMacHosts();

	const setBooleanParam = (key, value) => {
		const next = new URLSearchParams(searchParams);
		if (value) {
			next.set(key, "1");
		} else {
			next.delete(key);
		}
		setSearchParams(next, { replace: true });
	};

	useEffect(() => {
		setCategoryFilter(categoryParam || "all");
	}, [categoryParam]);

	const selectCategoryFilter = (value) => {
		const next = new URLSearchParams(searchParams);
		if (value && value !== "all") {
			next.set("category", value);
		} else {
			next.delete("category");
		}
		setSearchParams(next, { replace: true });
	};

	useEffect(() => {
		setHostFilter(hostParam || "all");
	}, [hostParam]);

	// Column configuration
	const [columnConfig, setColumnConfig] = useState(() => {
		const defaultConfig = [
			{ id: "name", label: "Package", visible: true, order: 0 },
			{ id: "category", label: "Category", visible: true, order: 1 },
			{ id: "packageHosts", label: "Installed On", visible: true, order: 2 },
			{ id: "status", label: "Status", visible: true, order: 3 },
			{ id: "latestVersion", label: "Latest Version", visible: true, order: 4 },
			{ id: "sourceRepos", label: "Source Repos", visible: true, order: 5 },
		];

		const saved = localStorage.getItem("packages-column-config");
		if (saved) {
			try {
				const savedConfig = JSON.parse(saved);
				// Merge with defaults to handle new columns
				return defaultConfig.map((defaultCol) => {
					const savedCol = savedConfig.find((col) => col.id === defaultCol.id);
					return savedCol ? { ...defaultCol, ...savedCol } : defaultCol;
				});
			} catch (_e) {
				localStorage.removeItem("packages-column-config");
			}
		}
		return defaultConfig;
	});

	const columnLabel = (column) =>
		column.id === "category"
			? hasMacHosts
				? "Source"
				: "Category"
			: column.label;

	// Update column configuration
	const updateColumnConfig = (newConfig) => {
		setColumnConfig(newConfig);
		localStorage.setItem("packages-column-config", JSON.stringify(newConfig));
	};

	// Handle hosts click (view hosts where package is installed)
	const handlePackageHostsClick = async (pkg) => {
		if (hostFilter && hostFilter !== "all") {
			const params = new URLSearchParams();
			params.set("selected", hostFilter);
			params.set("filter", "selected");
			navigate(`/hosts?${params.toString()}`);
			return;
		}
		try {
			const totalHosts = pkg.packageHostsCount || pkg.stats?.totalInstalls || 0;
			// If many hosts: package detail has paginated list. URL length limits ~2k chars.
			const maxIdsForUrl = 50; // ~50 UUIDs fits in URL
			if (totalHosts > maxIdsForUrl) {
				navigate(`/packages/${encodeURIComponent(pkg.id)}`);
				return;
			}
			const response = await packagesAPI.getHosts(pkg.id, {
				limit: Math.max(totalHosts || 1, 1),
			});
			const hosts = response.data?.hosts || [];
			const hostIds = hosts
				.map((host) => host.hostId || host.host_id)
				.filter(Boolean);

			if (hostIds.length === 0) {
				navigate("/hosts");
				return;
			}

			const params = new URLSearchParams();
			params.set("selected", hostIds.join(","));
			params.set("filter", "selected");
			navigate(`/hosts?${params.toString()}`);
		} catch (error) {
			console.error("Error fetching package hosts:", error);
			navigate("/hosts");
		}
	};

	useEffect(() => {
		if (filterParam === "outdated") {
			setUpdateStatusFilter("needs-updates");
		} else if (
			filterParam === "security" ||
			filterParam === "security-updates"
		) {
			setUpdateStatusFilter("security-updates");
		} else if (filterParam === "regular") {
			setUpdateStatusFilter("regular-updates");
		} else {
			// No filter in URL (fresh visit to /packages) - show all packages
			setUpdateStatusFilter("all-packages");
		}
	}, [filterParam]);

	const {
		data: packagesResponse,
		isLoading,
		error,
		refetch,
	} = useQuery({
		queryKey: [
			"packages",
			hostFilter,
			updateStatusFilter,
			categoryFilter,
			deprecatedOnly,
			requestedOnly,
			debouncedSearch,
			currentPage,
			pageSize,
			sortField,
			sortDirection,
		],
		queryFn: () => {
			const params = {
				page: currentPage,
				limit: pageSize,
				sort: sortField,
				order: sortDirection,
			};
			if (hostFilter && hostFilter !== "all") {
				params.host = hostFilter;
			}
			if (categoryFilter && categoryFilter !== "all") {
				params.category = categoryFilter;
			}
			if (deprecatedOnly) {
				params.deprecated = "true";
			}
			if (requestedOnly && hostFilter && hostFilter !== "all") {
				params.requested_only = "true";
			}
			if (debouncedSearch) {
				params.search = debouncedSearch;
			}
			// Pass update status filter to backend to pre-filter packages
			if (updateStatusFilter === "needs-updates") {
				params.needsUpdate = "true";
			} else if (updateStatusFilter === "security-updates") {
				params.isSecurityUpdate = "true";
			} else if (updateStatusFilter === "regular-updates") {
				params.needsUpdate = "true";
				params.isSecurityUpdate = "false";
			}
			return packagesAPI.getAll(params).then((res) => res.data);
		},
		placeholderData: keepPreviousData,
		staleTime: 5 * 60 * 1000, // Data stays fresh for 5 minutes
	});

	// Extract packages from the response and normalise the data structure
	const packages = useMemo(() => {
		if (!packagesResponse?.packages) return [];

		return packagesResponse.packages.map((pkg) => ({
			...pkg,
			// Normalise field names to match the frontend expectations
			packageHostsCount: pkg.packageHostsCount || pkg.stats?.totalInstalls || 0,
			latestVersion: pkg.latest_version || pkg.latestVersion || "N/A",
			isUpdatable: (pkg.stats?.updatesNeeded || 0) > 0,
			isSecurityUpdate: (pkg.stats?.securityUpdates || 0) > 0,
			// Ensure we have hosts array (for packages, this contains all hosts where the package is installed)
			packageHosts: pkg.packageHosts || [],
		}));
	}, [packagesResponse]);
	const packagePagination = packagesResponse?.pagination || {};
	const totalPackages = packagePagination.total || 0;
	const totalPages = Math.max(1, packagePagination.pages || 1);
	const startIndex = totalPackages === 0 ? 0 : (currentPage - 1) * pageSize;
	const endIndex = Math.min(startIndex + packages.length, totalPackages);

	// Fetch dashboard stats for card counts (consistent with homepage)
	const { data: dashboardStats } = useQuery({
		queryKey: ["dashboardStats"],
		queryFn: () => dashboardAPI.getStats().then((res) => res.data),
	});

	const { data: categories = [] } = useQuery({
		queryKey: ["packageCategories"],
		queryFn: () => packagesAPI.getCategories().then((res) => res.data),
		staleTime: 5 * 60 * 1000,
	});

	const { refresh: handleRefresh, isRefreshing } = usePageRefresh(
		PACKAGES_REFRESH_KEYS,
	);

	// Post-submit UX for the Patch all wizard. The wizard now owns the server
	// call; this handler only routes the user to the right place afterwards.
	const handlePatchAllSuccess = (_mode, info) => {
		setShowPatchConfirmModal(false);
		queryClient.invalidateQueries({ queryKey: ["patching-dashboard"] });
		queryClient.invalidateQueries({ queryKey: ["patching-runs"] });
		const runs = info?.runs || [];
		const immediate = runs.filter((r) => r.immediate);
		if (!info?.deferred && immediate.length === 1) {
			navigate(`/patching/runs/${immediate[0].runId}`);
			return;
		}
		toast.success("Patch all queued. View progress in Patching.");
	};

	const rememberMeta = (pkgs) => {
		if (!isWindowsHostFilter) return;
		setSelectedPackageMeta((prev) => {
			const next = { ...prev };
			for (const p of pkgs) {
				const info = windowsInfoFor(p);
				next[p.name] = {
					source: info.source,
					featureUpgrade: info.featureUpgrade,
				};
			}
			return next;
		});
	};

	const handleSelectPackage = (pkg) => {
		if (!isPackageSelectable(pkg)) return;
		const packageName = pkg.name;
		if (!selectedPackages.includes(packageName)) rememberMeta([pkg]);
		setSelectedPackages((prev) =>
			prev.includes(packageName)
				? prev.filter((n) => n !== packageName)
				: [...prev, packageName],
		);
	};

	const handleSelectAllOnPage = () => {
		const selectable = paginatedPackages.filter(isPackageSelectable);
		rememberMeta(selectable);
		const namesOnPage = selectable.map((p) => p.name);
		const allSelected = namesOnPage.every((n) => selectedPackages.includes(n));
		if (allSelected) {
			setSelectedPackages((prev) =>
				prev.filter((n) => !namesOnPage.includes(n)),
			);
		} else {
			setSelectedPackages((prev) => {
				const added = new Set(prev);
				for (const n of namesOnPage) added.add(n);
				return [...added];
			});
		}
	};

	// Lightweight host options for the host filter and patch wizard labels.
	const { data: hosts } = useQuery({
		queryKey: ["hostOptions", "packages"],
		queryFn: () =>
			dashboardAPI.getHostOptions({ limit: 5000 }).then((res) => res.data),
		staleTime: 5 * 60 * 1000, // Data stays fresh for 5 minutes
		refetchOnWindowFocus: false, // Don't refetch when window regains focus
	});

	const patchModalHostName =
		hosts?.find((h) => h.id === hostFilter)?.friendly_name ||
		hosts?.find((h) => h.id === hostFilter)?.hostname;

	// Whether the page is scoped to a single host. Drives both the heading and
	// which figures the summary cards are allowed to show: mixing one host's
	// table with fleet-wide cards is what made the numbers unreadable.
	const isHostScoped = Boolean(hostFilter && hostFilter !== "all");

	// Host-scoped card figures. The fleet numbers come from a periodic
	// system_statistics snapshot and are never host-aware, so a single host
	// needs its own live counts.
	const { data: scopedHost } = useQuery({
		queryKey: ["packagesHostStats", hostFilter],
		queryFn: () =>
			dashboardAPI
				.getHostDetail(hostFilter, { limit: 1 })
				.then((res) => res.data),
		enabled: isHostScoped,
		staleTime: 60 * 1000,
	});

	const selectHostFilter = (value) => {
		const next = new URLSearchParams(searchParams);
		if (value && value !== "all") {
			next.set("host", value);
		} else {
			next.delete("host");
		}
		setSearchParams(next, { replace: true });
	};

	const clearHostFilter = () => {
		setHostFilter("all");
		setUpdateStatusFilter("all-packages");
		const next = new URLSearchParams(searchParams);
		next.delete("host");
		next.delete("filter");
		next.delete("category");
		next.delete("requested");
		setSearchParams(next, { replace: true });
	};

	const isWindowsHostFilter =
		hostFilter &&
		hostFilter !== "all" &&
		(hosts?.find((h) => h.id === hostFilter)?.os_type || "")
			.toLowerCase()
			.includes("windows");

	const isMacOSHostFilter =
		hostFilter &&
		hostFilter !== "all" &&
		isMacOSHost(hosts?.find((h) => h.id === hostFilter));

	const windowsInfoFor = (pkg) =>
		windowsPatchInfo(
			pkg.packageHosts?.find((h) => h.hostId === hostFilter) || {
				needsUpdate: (pkg.stats?.updatesNeeded || 0) > 0,
			},
		);

	const hostScopedRow = (pkg) =>
		hostFilter && hostFilter !== "all"
			? pkg.packageHosts?.find((h) => h.hostId === hostFilter)
			: undefined;

	const macRowFor = (pkg) =>
		hostFilter && hostFilter !== "all"
			? hostScopedRow(pkg)
			: firstMacHostRow(pkg.packageHosts);

	const possibleUpdateRowFor = (pkg) =>
		hostFilter && hostFilter !== "all"
			? pkg.packageHosts?.find((h) => h.hostId === hostFilter)
			: pkg.packageHosts?.find((h) => possibleAppStoreUpdate(pkg, h));

	const isPackageSelectable = (pkg) =>
		!isWindowsHostFilter || windowsInfoFor(pkg).patchable;

	// Packages are filtered, sorted, and paginated by the backend.
	const filteredAndSortedPackages = useMemo(() => {
		return packages || [];
	}, [packages]);
	const paginatedPackages = filteredAndSortedPackages;
	const selectedIncludesAppStore = paginatedPackages.some(
		(p) =>
			selectedPackages.includes(p.name) &&
			macRowSource(p, macRowFor(p)) === "app-store",
	);
	const selectableOnPage = paginatedPackages.filter(isPackageSelectable);
	const allSelectableOnPageSelected =
		selectableOnPage.length > 0 &&
		selectableOnPage.every((p) => selectedPackages.includes(p.name));

	// Reset to first page when filters or page size change
	// biome-ignore lint/correctness/useExhaustiveDependencies: We want this effect to run when filter values or page size change to reset pagination
	useEffect(() => {
		setCurrentPage(1);
	}, [
		debouncedSearch,
		categoryFilter,
		updateStatusFilter,
		hostFilter,
		pageSize,
		sortField,
		sortDirection,
	]);

	// Clamp the page once totals are known. Deleting the last rows on the final
	// page otherwise leaves "Page 5 of 3" over an empty table until the next
	// filter change.
	useEffect(() => {
		if (!packagesResponse) return;
		if (currentPage <= totalPages) return;
		setCurrentPage(totalPages);
	}, [packagesResponse, currentPage, totalPages]);

	// Function to handle page size change and save to localStorage
	const handlePageSizeChange = (newPageSize) => {
		setPageSize(newPageSize);
		localStorage.setItem("packages-page-size", newPageSize.toString());
	};

	// Get visible columns in order
	const visibleColumns = columnConfig
		.filter((col) => col.visible)
		.sort((a, b) => a.order - b.order);

	// Sorting functions
	const handleSort = (field) => {
		if (!PACKAGES_SORTABLE_COLUMNS.has(field)) return;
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
			{ id: "name", label: "Package", visible: true, order: 0 },
			{ id: "category", label: "Category", visible: true, order: 1 },
			{ id: "packageHosts", label: "Installed On", visible: true, order: 2 },
			{ id: "status", label: "Status", visible: true, order: 3 },
			{ id: "latestVersion", label: "Latest Version", visible: true, order: 4 },
			{ id: "sourceRepos", label: "Source Repos", visible: true, order: 5 },
		];
		updateColumnConfig(defaultConfig);
	};

	// Helper function to render table cell content
	const renderCellContent = (column, pkg) => {
		switch (column.id) {
			case "name":
				return (
					<div className="flex items-center text-left w-full">
						<button
							type="button"
							onClick={() => navigate(`/packages/${pkg.id}`)}
							className="flex items-center text-left hover:bg-secondary-100 dark:hover:bg-secondary-700 rounded p-2 -m-2 transition-colors group flex-1 min-w-0"
						>
							<Package className="h-5 w-5 text-secondary-400 mr-3 flex-shrink-0" />
							<div className="flex-1 min-w-0">
								<div
									className="text-sm font-medium text-secondary-900 dark:text-white group-hover:text-primary-600 dark:group-hover:text-primary-400 line-clamp-2 [overflow-wrap:anywhere]"
									title={pkg.name}
								>
									{pkg.name}
								</div>
								<div className="mt-0.5 flex flex-wrap items-center gap-1 empty:hidden">
									<BrewStatusBadges pkg={pkg} hostRow={hostScopedRow(pkg)} />
									{!hostScopedRow(pkg) && <DeprecatedOnMacsHint pkg={pkg} />}
								</div>
								{macRowSource(pkg, macRowFor(pkg)) && pkg.description && (
									<div
										className="mt-0.5 text-xs text-secondary-500 dark:text-secondary-300 line-clamp-1"
										title={pkg.description}
									>
										{pkg.description}
									</div>
								)}
								{isWindowsHostFilter && (
									<WindowsPackageTags info={windowsInfoFor(pkg)} />
								)}
							</div>
						</button>
						<HomepageLink pkg={pkg} hostRow={hostScopedRow(pkg)} compact />
						{pkg.description && (
							<button
								type="button"
								onClick={(e) => {
									e.stopPropagation();
									setDescriptionModal({
										packageName: pkg.name,
										description: pkg.description,
									});
								}}
								className="ml-1 flex-shrink-0 p-1 hover:bg-secondary-100 dark:hover:bg-secondary-700 rounded transition-colors"
								title="View description"
							>
								<Info className="h-4 w-4 text-secondary-400 hover:text-secondary-600 dark:hover:text-secondary-300" />
							</button>
						)}
					</div>
				);
			case "category": {
				const macRow = macRowFor(pkg);
				const source = macRowSource(pkg, macRow);
				if (source) {
					return (
						<span className="inline-flex items-center gap-2 text-sm text-secondary-900 dark:text-white">
							<MacPackageSourceIcon
								pkg={pkg}
								hostRow={macRow}
								className="h-4 w-4"
							/>
							{MAC_PACKAGE_SOURCE_LABELS[source]}
						</span>
					);
				}
				return (
					<span className="text-sm text-secondary-900 dark:text-white">
						{pkg.category ? packageCategoryLabel(pkg.category) : "-"}
					</span>
				);
			}
			case "packageHosts": {
				// Show total number of hosts where this package is installed
				const installedHostsCount =
					pkg.packageHostsCount ||
					pkg.stats?.totalInstalls ||
					pkg.packageHosts?.length ||
					0;
				// For packages that need updates, show how many need updates
				const hostsNeedingUpdates = pkg.stats?.updatesNeeded || 0;

				const displayText =
					hostsNeedingUpdates > 0 && hostsNeedingUpdates < installedHostsCount
						? `${hostsNeedingUpdates}/${installedHostsCount} hosts`
						: `${installedHostsCount} host${installedHostsCount !== 1 ? "s" : ""}`;

				const titleText =
					hostsNeedingUpdates > 0 && hostsNeedingUpdates < installedHostsCount
						? `${hostsNeedingUpdates} of ${installedHostsCount} hosts need updates`
						: `Installed on ${installedHostsCount} host${installedHostsCount !== 1 ? "s" : ""}`;

				return (
					<button
						type="button"
						onClick={() => handlePackageHostsClick(pkg)}
						className="text-left hover:bg-secondary-100 dark:hover:bg-secondary-700 rounded p-1 -m-1 transition-colors group"
						title={titleText}
					>
						<div className="text-sm text-secondary-900 dark:text-white group-hover:text-primary-600 dark:group-hover:text-primary-400">
							{displayText}
						</div>
					</button>
				);
			}
			case "status": {
				// Check if this package needs updates
				const needsUpdates = (pkg.stats?.updatesNeeded || 0) > 0;

				if (!needsUpdates) {
					return pkg.packageHosts?.some(isPendingRestart) ? (
						<span
							className={RESTART_REQUIRED_BADGE.className}
							title={RESTART_REQUIRED_BADGE.title}
						>
							{RESTART_REQUIRED_BADGE.label}
						</span>
					) : (
						<div className="flex flex-col gap-1">
							<span className="badge-success w-fit">Up to Date</span>
							<PossibleAppStoreUpdate
								pkg={pkg}
								hostRow={possibleUpdateRowFor(pkg)}
							/>
						</div>
					);
				}

				return (pkg.stats?.securityUpdates || 0) > 0 ? (
					<span className="badge-danger">
						<Shield className="h-3 w-3" />
						Security Update Available
					</span>
				) : (
					<span className="badge-warning">Update Available</span>
				);
			}
			case "latestVersion":
				return (
					<div
						className="text-sm text-secondary-900 dark:text-white max-w-[10rem] mx-auto truncate"
						title={pkg.latestVersion || "N/A"}
					>
						{pkg.latestVersion || "N/A"}
					</div>
				);
			case "sourceRepos": {
				const repos = pkg.sourceRepos || [];
				if (repos.length === 0)
					return (
						<span className="text-xs text-secondary-400 dark:text-secondary-500">
							&mdash;
						</span>
					);
				return (
					<div className="flex flex-wrap gap-1">
						{repos.slice(0, 3).map((repo) => (
							<span
								key={repo.repoId}
								className="badge-secondary text-xs"
								title={repo.repoUrl || repo.repoName}
							>
								{formatRepoName(repo.repoName)}
							</span>
						))}
						{repos.length > 3 && (
							<span className="text-xs text-secondary-400 dark:text-secondary-500">
								+{repos.length - 3}
							</span>
						)}
					</div>
				);
			}
			default:
				return null;
		}
	};

	// Card figures follow the heading: every number on screen describes the same
	// scope. Host-scoped values are live per-host counts; fleet values come from
	// the dashboard's system_statistics snapshot.
	//
	// Note these deliberately ignore the update-status filter. The cards are the
	// fixed summary you navigate with, the table is the filtered view; making the
	// summary move as you click through it is how "12" and "19" ended up side by
	// side meaning different things.
	const totalPackagesCount = isHostScoped
		? (scopedHost?.stats?.total_packages ?? 0)
		: totalPackages;

	// Backend aggregate across the whole filtered set, not just this page. Only
	// meaningful fleet-wide: on one host every package is installed exactly once,
	// so the card would just restate Packages.
	const totalInstallationsCount = packagesResponse?.totalInstalls ?? 0;

	const outdatedPackagesCount = isHostScoped
		? (scopedHost?.stats?.outdated_packages ?? 0)
		: (dashboardStats?.cards?.totalOutdatedPackages ?? 0);

	const securityUpdatesCount = isHostScoped
		? (scopedHost?.stats?.security_updates ?? 0)
		: (dashboardStats?.cards?.securityUpdates ?? 0);

	if (isLoading) {
		return (
			<div className="flex items-center justify-center h-64">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	}

	if (error) {
		return (
			<div className="space-y-6">
				<div className="bg-danger-50 border border-danger-200 rounded-md p-4">
					<div className="flex">
						<AlertTriangle className="h-5 w-5 text-danger-400" />
						<div className="ml-3">
							<h3 className="text-sm font-medium text-danger-800">
								Error loading packages
							</h3>
							<p className="text-sm text-danger-700 mt-1">
								{error.message || "Failed to load packages"}
							</p>
							<button
								type="button"
								onClick={() => refetch()}
								className="mt-2 btn-danger text-xs"
							>
								Try again
							</button>
						</div>
					</div>
				</div>
			</div>
		);
	}

	return (
		<div className="min-h-0 flex flex-col md:h-[calc(100vh-var(--app-main-inset))] md:overflow-hidden">
			{/* Page Header */}
			<div className="flex items-center justify-between mb-6">
				<div>
					<div className="flex flex-wrap items-center gap-2 sm:gap-3">
						<h1 className="text-2xl font-semibold text-secondary-900 dark:text-white">
							{isHostScoped
								? `Packages for ${patchModalHostName || "this"} Host`
								: "Packages on all Hosts"}
						</h1>
						{isHostScoped && (
							<button
								type="button"
								onClick={clearHostFilter}
								className="btn-outline flex items-center gap-1.5 px-3 py-1.5 min-h-[44px] sm:min-h-0 text-xs sm:text-sm"
								title="Show packages across every host"
							>
								<X className="h-3.5 w-3.5" />
								Clear filter
							</button>
						)}
					</div>
					<p className="text-sm text-secondary-600 dark:text-white mt-1">
						{isHostScoped
							? "Every figure below counts this host only"
							: "Manage package updates and security patches"}
					</p>
				</div>
				<div className="flex items-center gap-3">
					{selectedPackages.length > 0 && canManageHosts() && (
						<button
							type="button"
							onClick={() => setShowPatchPackageMultiHostModal(true)}
							className="btn-primary flex items-center gap-2"
							title={
								hostFilter && hostFilter !== "all"
									? `Patch ${selectedPackages.length} selected package(s) on ${
											patchModalHostName || "this host"
										}`
									: `Patch ${selectedPackages.length} selected package(s) on chosen hosts`
							}
						>
							<Wrench className="h-4 w-4" />
							Patch selected ({selectedPackages.length})
						</button>
					)}
					{hostFilter && hostFilter !== "all" && canManageHosts() && (
						<button
							type="button"
							onClick={() => setShowPatchConfirmModal(true)}
							className="btn-primary flex items-center gap-2"
							title={
								isWindowsHostFilter
									? "Install pending Windows updates and winget app upgrades on this host"
									: isMacOSHostFilter
										? MACOS_PATCH_ALL_TITLE
										: "Run system package updates on this host"
							}
						>
							<Wrench className="h-4 w-4" />
							Patch all
						</button>
					)}
					<button
						type="button"
						onClick={() => handleRefresh()}
						disabled={isRefreshing}
						className="btn-outline flex items-center gap-2"
						title="Refresh packages and statistics data"
					>
						<RefreshCw
							className={`h-4 w-4 ${isRefreshing ? "animate-spin" : ""}`}
						/>
						{isRefreshing ? "Refreshing..." : "Refresh"}
					</button>
				</div>
			</div>

			{/* Summary Stats. Host-scoped drops Installations (one host installs
			    each package once, so it duplicates Packages) and Outdated Hosts
			    (a single host is not a fleet figure). */}
			<div
				className={`grid grid-cols-2 gap-3 sm:gap-4 mb-6 ${
					isHostScoped ? "sm:grid-cols-3" : "sm:grid-cols-4 lg:grid-cols-5"
				}`}
			>
				<button
					type="button"
					onClick={() => {
						setUpdateStatusFilter("all-packages");
						setSearchTerm("");
						const next = new URLSearchParams(searchParams);
						next.delete("filter");
						next.delete("category");
						setSearchParams(next, { replace: true });
					}}
					className="card p-4 cursor-pointer hover:shadow-card-hover dark:hover:shadow-card-hover-dark transition-shadow duration-200 text-left w-full min-h-[44px]"
					title={
						isHostScoped
							? "Click to show all of this host's packages"
							: "Click to show all packages"
					}
				>
					<div className="flex items-center">
						<Package className="h-5 w-5 text-primary-600 mr-2" />
						<div>
							<p className="text-sm text-secondary-500 dark:text-white">
								Packages
							</p>
							<p className="text-xl font-semibold text-secondary-900 dark:text-white">
								{totalPackagesCount}
							</p>
						</div>
					</div>
				</button>

				{!isHostScoped && (
					<div className="card p-4">
						<div className="flex items-center">
							<Package className="h-5 w-5 text-blue-600 mr-2" />
							<div>
								<p className="text-sm text-secondary-500 dark:text-white">
									Installations
								</p>
								<p className="text-xl font-semibold text-secondary-900 dark:text-white">
									{totalInstallationsCount}
								</p>
							</div>
						</div>
					</div>
				)}

				<button
					type="button"
					onClick={() => {
						setUpdateStatusFilter("needs-updates");
						selectCategoryFilter("all");
						setSearchTerm("");
					}}
					className="card p-4 cursor-pointer hover:shadow-card-hover dark:hover:shadow-card-hover-dark transition-shadow duration-200 text-left w-full"
					title={
						isHostScoped
							? "Click to filter this host's packages that need updates"
							: "Click to filter packages that need updates"
					}
				>
					<div className="flex items-center">
						<Package className="h-5 w-5 text-warning-600 mr-2" />
						<div>
							<p className="text-sm text-secondary-500 dark:text-white">
								Outdated Packages
							</p>
							<p className="text-xl font-semibold text-secondary-900 dark:text-white">
								{outdatedPackagesCount}
							</p>
						</div>
					</div>
				</button>

				<button
					type="button"
					onClick={() => {
						setUpdateStatusFilter("security-updates");
						selectCategoryFilter("all");
						setSearchTerm("");
					}}
					className="card p-4 cursor-pointer hover:shadow-card-hover dark:hover:shadow-card-hover-dark transition-shadow duration-200 text-left w-full"
					title={
						isHostScoped
							? "Click to filter this host's packages with security updates"
							: "Click to filter packages with security updates"
					}
				>
					<div className="flex items-center">
						<Shield className="h-5 w-5 text-danger-600 mr-2" />
						<div>
							<p className="text-sm text-secondary-500 dark:text-white">
								Security Packages
							</p>
							<p className="text-xl font-semibold text-secondary-900 dark:text-white">
								{securityUpdatesCount}
							</p>
						</div>
					</div>
				</button>

				{!isHostScoped && (
					<button
						type="button"
						onClick={() => navigate("/hosts?filter=needsUpdates")}
						className="card p-4 cursor-pointer hover:shadow-card-hover dark:hover:shadow-card-hover-dark transition-shadow duration-200 text-left w-full"
						title="Click to view hosts that need updates"
					>
						<div className="flex items-center">
							<Server className="h-5 w-5 text-warning-600 mr-2" />
							<div>
								<p className="text-sm text-secondary-500 dark:text-white">
									Outdated Hosts
								</p>
								<p className="text-xl font-semibold text-secondary-900 dark:text-white">
									{dashboardStats?.cards?.hostsNeedingUpdates ?? 0}
								</p>
							</div>
						</div>
					</button>
				)}
			</div>

			{/* Packages List */}
			<div className="card flex-1 flex flex-col md:overflow-hidden min-h-0">
				<div className="px-4 py-4 sm:p-4 flex-1 flex flex-col md:overflow-hidden min-h-0">
					<div className="flex items-center justify-between mb-4">
						{selectedPackages.length > 0 && (
							<div className="flex items-center gap-2">
								<span className="text-sm text-secondary-600 dark:text-white/80">
									{selectedPackages.length} package
									{selectedPackages.length !== 1 ? "s" : ""} selected
								</span>
								<button
									type="button"
									onClick={() => setSelectedPackages([])}
									className="text-sm text-secondary-500 dark:text-white/70 hover:text-secondary-700 dark:hover:text-white/90"
								>
									Clear selection
								</button>
							</div>
						)}
					</div>

					{/* Table Controls */}
					<div className="mb-4 space-y-4">
						{isMacOSHostFilter && (
							<fieldset>
								<legend className="text-xs font-medium text-secondary-500 dark:text-white uppercase tracking-wider mb-2">
									Source
								</legend>
								<div className="grid grid-cols-2 sm:inline-flex sm:flex-wrap gap-2">
									{MAC_PACKAGE_SOURCE_SEGMENTS.map((segment) => {
										const active = categoryFilter === segment.value;
										const Icon = segment.icon;
										return (
											<button
												key={segment.value}
												type="button"
												onClick={() => selectCategoryFilter(segment.value)}
												aria-pressed={active}
												className={`flex items-center justify-center gap-2 px-4 py-2 min-h-[44px] md:min-h-0 rounded-md border text-sm font-medium transition-colors ${
													active
														? "bg-primary-600 border-primary-600 text-white"
														: "bg-white dark:bg-secondary-800 border-secondary-300 dark:border-secondary-600 text-secondary-700 dark:text-white hover:bg-secondary-50 dark:hover:bg-secondary-700"
												}`}
											>
												{Icon && (
													<Icon className="h-4 w-4" aria-hidden="true" />
												)}
												{segment.label}
											</button>
										);
									})}
								</div>
							</fieldset>
						)}
						<div className="flex flex-col sm:flex-row gap-4">
							{/* Search */}
							<div className="flex flex-1">
								<div className="relative w-full">
									<Search className="absolute left-3 top-1/2 transform -translate-y-1/2 h-4 w-4 text-secondary-400 dark:text-white" />
									<input
										type="text"
										placeholder="Search packages..."
										value={searchTerm}
										onChange={(e) => setSearchTerm(e.target.value)}
										className="w-full pl-10 pr-4 py-2 border border-secondary-300 dark:border-secondary-600 rounded-md focus:ring-2 focus:ring-primary-500 focus:border-transparent bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white placeholder-secondary-500 dark:placeholder-secondary-400"
									/>
								</div>
							</div>

							{/* Category Filter */}
							{!isMacOSHostFilter && (
								<div className="sm:w-48">
									<select
										value={categoryFilter}
										onChange={(e) => selectCategoryFilter(e.target.value)}
										aria-label="Category"
										className="w-full px-3 py-2 border border-secondary-300 dark:border-secondary-600 rounded-md focus:ring-2 focus:ring-primary-500 focus:border-transparent bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white"
									>
										<option value="all">All Categories</option>
										{categories.map((category) => (
											<option key={category} value={category}>
												{packageCategoryLabel(category)}
											</option>
										))}
									</select>
								</div>
							)}

							{/* Update Status Filter */}
							<div className="sm:w-48">
								<select
									value={updateStatusFilter}
									onChange={(e) => setUpdateStatusFilter(e.target.value)}
									className="w-full px-3 py-2 border border-secondary-300 dark:border-secondary-600 rounded-md focus:ring-2 focus:ring-primary-500 focus:border-transparent bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white"
								>
									<option value="all-packages">All Packages</option>
									<option value="needs-updates">
										Packages Needing Updates
									</option>
									<option value="security-updates">
										Security Updates Only
									</option>
									<option value="regular-updates">Regular Updates Only</option>
								</select>
							</div>

							{/* Host Filter */}
							<div className="sm:w-48">
								<select
									value={hostFilter}
									onChange={(e) => selectHostFilter(e.target.value)}
									className="w-full px-3 py-2 border border-secondary-300 dark:border-secondary-600 rounded-md focus:ring-2 focus:ring-primary-500 focus:border-transparent bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white"
								>
									<option value="all">All Hosts</option>
									{hosts?.map((host) => (
										<option key={host.id} value={host.id}>
											{host.friendly_name}
										</option>
									))}
								</select>
							</div>

							{/* Columns Button */}
							<div className="hidden md:flex items-center">
								<button
									type="button"
									onClick={() => setShowColumnSettings(true)}
									className="flex items-center gap-2 px-3 py-2 text-sm text-secondary-700 dark:text-white bg-white dark:bg-secondary-700 border border-secondary-300 dark:border-secondary-600 rounded-md hover:bg-secondary-50 dark:hover:bg-secondary-600 transition-colors"
								>
									<Columns className="h-4 w-4" />
									Columns
								</button>
							</div>
						</div>
						{(hasMacHosts || isMacOSHostFilter) && (
							<div className="flex flex-wrap gap-2">
								{hasMacHosts && (
									<FilterToggle
										active={deprecatedOnly}
										onClick={() =>
											setBooleanParam("deprecated", !deprecatedOnly)
										}
										label="Deprecated only"
										title="Deprecated packages across the fleet"
									/>
								)}
								{isMacOSHostFilter && (
									<FilterToggle
										active={requestedOnly}
										onClick={() => setBooleanParam("requested", !requestedOnly)}
										label="Requested only"
										title="Hide Homebrew dependencies that were not installed on request"
									/>
								)}
							</div>
						)}
					</div>

					<div className="flex-1 md:overflow-hidden">
						{filteredAndSortedPackages.length === 0 ? (
							<div className="text-center py-8">
								<Package className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
								<p className="text-secondary-500 dark:text-white">
									{packages?.length === 0
										? "No packages found"
										: "No packages match your filters"}
								</p>
								{packages?.length === 0 && (
									<p className="text-sm text-secondary-400 dark:text-white mt-2">
										Packages will appear here once hosts start reporting their
										installed packages
									</p>
								)}
							</div>
						) : (
							<>
								{/* Mobile Card Layout */}
								<div className="md:hidden space-y-3 pb-4">
									{paginatedPackages.map((pkg) => {
										const isSelected = selectedPackages.includes(pkg.name);
										return (
											<div
												key={pkg.id}
												className={`card p-4 space-y-3 ${
													isSelected
														? "ring-2 ring-primary-500 bg-primary-50/50 dark:bg-primary-900/10"
														: ""
												}`}
											>
												{/* Package Name */}
												<div className="flex items-center gap-2">
													<button
														type="button"
														onClick={() => handleSelectPackage(pkg)}
														disabled={!isPackageSelectable(pkg)}
														title={
															isPackageSelectable(pkg)
																? undefined
																: windowsInfoFor(pkg).reasonText ||
																	"Not patchable"
														}
														className="flex-shrink-0 min-w-[44px] min-h-[44px] flex items-center justify-center disabled:opacity-40 disabled:cursor-not-allowed"
													>
														{isSelected ? (
															<CheckSquare className="h-5 w-5 text-primary-600" />
														) : (
															<Square className="h-5 w-5 text-secondary-400" />
														)}
													</button>
													<button
														type="button"
														onClick={() => navigate(`/packages/${pkg.id}`)}
														className="text-left flex-1 min-w-0"
													>
														<div className="flex items-center gap-3">
															{macRowSource(pkg, macRowFor(pkg)) ? (
																<MacPackageSourceIcon
																	pkg={pkg}
																	hostRow={macRowFor(pkg)}
																	className="h-5 w-5"
																/>
															) : (
																<Package className="h-5 w-5 text-secondary-400 flex-shrink-0" />
															)}
															<div className="text-base font-semibold text-secondary-900 dark:text-white hover:text-primary-600 dark:hover:text-primary-400 min-w-0">
																<span
																	className="line-clamp-2 [overflow-wrap:anywhere]"
																	title={pkg.name}
																>
																	{pkg.name}
																</span>
																{macRowSource(pkg, macRowFor(pkg)) && (
																	<span className="flex items-center gap-1.5 text-xs font-normal text-secondary-500 dark:text-secondary-300">
																		Source:
																		<MacPackageSourceBadge
																			pkg={pkg}
																			hostRow={macRowFor(pkg)}
																		/>
																	</span>
																)}
																<span className="flex flex-wrap items-center gap-1 empty:hidden">
																	<BrewStatusBadges
																		pkg={pkg}
																		hostRow={hostScopedRow(pkg)}
																	/>
																	{!hostScopedRow(pkg) && (
																		<DeprecatedOnMacsHint pkg={pkg} />
																	)}
																</span>
																{isWindowsHostFilter && (
																	<WindowsPackageTags
																		info={windowsInfoFor(pkg)}
																	/>
																)}
															</div>
														</div>
													</button>
													<HomepageLink
														pkg={pkg}
														hostRow={hostScopedRow(pkg)}
														compact
													/>
													{pkg.description && (
														<button
															type="button"
															onClick={(e) => {
																e.stopPropagation();
																setDescriptionModal({
																	packageName: pkg.name,
																	description: pkg.description,
																});
															}}
															className="flex-shrink-0 p-1 hover:bg-secondary-100 dark:hover:bg-secondary-700 rounded transition-colors"
															title="View description"
														>
															<Info className="h-4 w-4 text-secondary-400 hover:text-secondary-600 dark:hover:text-secondary-300" />
														</button>
													)}
												</div>

												{/* Status and Hosts on same line */}
												<div className="flex items-center justify-between gap-2">
													<div className="flex items-center gap-1.5">
														{(() => {
															const needsUpdates =
																(pkg.stats?.updatesNeeded || 0) > 0;
															if (!needsUpdates) {
																return pkg.packageHosts?.some(
																	isPendingRestart,
																) ? (
																	<span
																		className={`${RESTART_REQUIRED_BADGE.className} text-xs`}
																		title={RESTART_REQUIRED_BADGE.title}
																	>
																		{RESTART_REQUIRED_BADGE.label}
																	</span>
																) : (
																	<span className="inline-flex flex-col gap-1">
																		<span className="badge-success text-xs w-fit">
																			Up to Date
																		</span>
																		<PossibleAppStoreUpdate
																			pkg={pkg}
																			hostRow={possibleUpdateRowFor(pkg)}
																		/>
																	</span>
																);
															}
															return pkg.isSecurityUpdate ? (
																<span className="badge-danger text-xs flex items-center gap-1">
																	<Shield className="h-3 w-3" />
																	Security
																</span>
															) : (
																<span className="badge-warning text-xs">
																	Update
																</span>
															);
														})()}
													</div>
													<button
														type="button"
														onClick={() => handlePackageHostsClick(pkg)}
														className="text-sm hover:bg-secondary-100 dark:hover:bg-secondary-700 rounded px-2 py-1 -mx-2 transition-colors"
													>
														<span className="text-secondary-500 dark:text-white">
															On:&nbsp;
														</span>
														<span className="text-secondary-900 dark:text-white font-semibold">
															{(() => {
																const installedHostsCount =
																	pkg.packageHostsCount ||
																	pkg.stats?.totalInstalls ||
																	pkg.packageHosts?.length ||
																	0;
																const hostsNeedingUpdates =
																	pkg.stats?.updatesNeeded || 0;
																return hostsNeedingUpdates > 0 &&
																	hostsNeedingUpdates < installedHostsCount
																	? `${hostsNeedingUpdates}/${installedHostsCount}`
																	: installedHostsCount;
															})()}
														</span>
														<span className="text-secondary-500 dark:text-white">
															{(() => {
																const installedHostsCount =
																	pkg.packageHostsCount ||
																	pkg.stats?.totalInstalls ||
																	pkg.packageHosts?.length ||
																	0;
																return ` host${installedHostsCount !== 1 ? "s" : ""}`;
															})()}
														</span>
													</button>
												</div>

												{/* Version Info */}
												<div className="pt-2 border-t border-secondary-200 dark:border-secondary-600">
													<div className="text-sm">
														<span className="text-secondary-500 dark:text-white">
															Latest:&nbsp;
														</span>
														<span className="text-secondary-900 dark:text-white font-mono text-sm">
															{pkg.latestVersion || "N/A"}
														</span>
													</div>
												</div>

												{/* Source Repos */}
												{pkg.sourceRepos?.length > 0 && (
													<div className="flex items-center gap-2 flex-wrap">
														<span className="text-xs text-secondary-500 dark:text-white">
															Repos:
														</span>
														{pkg.sourceRepos.slice(0, 3).map((repo) => (
															<span
																key={repo.repoId}
																className="badge-secondary text-xs"
																title={repo.repoUrl || repo.repoName}
															>
																{formatRepoName(repo.repoName)}
															</span>
														))}
														{pkg.sourceRepos.length > 3 && (
															<span className="text-xs text-secondary-400 dark:text-secondary-500">
																+{pkg.sourceRepos.length - 3}
															</span>
														)}
													</div>
												)}
											</div>
										);
									})}
								</div>

								{/* Desktop Table Layout */}
								<div className="hidden md:block h-full overflow-auto">
									<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
										<thead className="bg-secondary-50 dark:bg-secondary-700 sticky top-0 z-10">
											<tr>
												<th className="w-12 px-2 py-2">
													<button
														type="button"
														onClick={handleSelectAllOnPage}
														className="flex items-center justify-center w-full"
														disabled={selectableOnPage.length === 0}
														title={
															allSelectableOnPageSelected
																? "Deselect all on page"
																: "Select all on page"
														}
													>
														{allSelectableOnPageSelected ? (
															<CheckSquare className="h-5 w-5 text-primary-600" />
														) : (
															<Square className="h-5 w-5 text-secondary-400" />
														)}
													</button>
												</th>
												{visibleColumns.map((column) => (
													<th
														key={column.id}
														className={`px-4 py-2 text-center text-xs font-medium text-secondary-500 dark:text-white uppercase tracking-wider whitespace-nowrap ${
															PACKAGE_COLUMN_WIDTH[column.id] || ""
														}`}
													>
														{PACKAGES_SORTABLE_COLUMNS.has(column.id) ? (
															<button
																type="button"
																onClick={() => handleSort(column.id)}
																className="flex items-center gap-1 hover:text-secondary-700 dark:hover:text-secondary-200 transition-colors"
															>
																{columnLabel(column)}
																{getSortIcon(column.id)}
															</button>
														) : (
															<span className="flex items-center gap-1">
																{columnLabel(column)}
															</span>
														)}
													</th>
												))}
											</tr>
										</thead>
										<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
											{paginatedPackages.map((pkg) => {
												const isSelected = selectedPackages.includes(pkg.name);
												return (
													<tr
														key={pkg.id}
														className={`hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors ${
															isSelected
																? "ring-1 ring-inset ring-primary-500 bg-primary-50/50 dark:bg-primary-900/10"
																: ""
														}`}
													>
														<td className="w-12 px-2 py-2">
															<button
																type="button"
																onClick={() => handleSelectPackage(pkg)}
																disabled={!isPackageSelectable(pkg)}
																title={
																	isPackageSelectable(pkg)
																		? undefined
																		: windowsInfoFor(pkg).reasonText ||
																			"Not patchable"
																}
																className="flex items-center justify-center w-full p-1 disabled:opacity-40 disabled:cursor-not-allowed"
															>
																{isSelected ? (
																	<CheckSquare className="h-5 w-5 text-primary-600" />
																) : (
																	<Square className="h-5 w-5 text-secondary-400" />
																)}
															</button>
														</td>
														{visibleColumns.map((column) => (
															<td
																key={column.id}
																className={`px-4 py-2 text-center ${
																	column.id === "name"
																		? "min-w-[16rem]"
																		: `whitespace-nowrap ${PACKAGE_COLUMN_WIDTH[column.id] || ""}`
																}`}
															>
																{renderCellContent(column, pkg)}
															</td>
														))}
													</tr>
												);
											})}
										</tbody>
									</table>
								</div>
							</>
						)}
					</div>

					{/* Pagination Controls */}
					{filteredAndSortedPackages.length > 0 && (
						<div className="flex items-center justify-between px-6 py-3 bg-white dark:bg-secondary-800 border-t border-secondary-200 dark:border-secondary-600">
							<div className="flex items-center gap-4">
								<div className="flex items-center gap-2">
									<span className="text-sm text-secondary-700 dark:text-white">
										Rows per page:
									</span>
									<select
										value={pageSize}
										onChange={(e) =>
											handlePageSizeChange(Number(e.target.value))
										}
										className="text-sm border border-secondary-300 dark:border-secondary-600 rounded px-2 py-1 bg-white dark:bg-secondary-700 text-secondary-900 dark:text-white"
									>
										<option value={25}>25</option>
										<option value={50}>50</option>
										<option value={100}>100</option>
										<option value={200}>200</option>
									</select>
								</div>
								<span className="text-sm text-secondary-700 dark:text-white">
									{startIndex + 1}-{endIndex} of {totalPackages}
								</span>
							</div>
							<div className="flex items-center gap-2">
								<button
									type="button"
									onClick={() => setCurrentPage(currentPage - 1)}
									disabled={currentPage === 1}
									className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-600 disabled:opacity-50 disabled:cursor-not-allowed"
								>
									<ChevronLeft className="h-4 w-4" />
								</button>
								<span className="text-sm text-secondary-700 dark:text-white">
									Page {currentPage} of {totalPages}
								</span>
								<button
									type="button"
									onClick={() => setCurrentPage(currentPage + 1)}
									disabled={currentPage === totalPages}
									className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-600 disabled:opacity-50 disabled:cursor-not-allowed"
								>
									<ChevronRight className="h-4 w-4" />
								</button>
							</div>
						</div>
					)}
				</div>
			</div>

			{/* Column Settings Modal */}
			{showColumnSettings && (
				<ColumnSettingsModal
					columnConfig={columnConfig.map((column) => ({
						...column,
						label: columnLabel(column),
					}))}
					onClose={() => setShowColumnSettings(false)}
					onToggleVisibility={toggleColumnVisibility}
					onReorder={reorderColumns}
					onReset={resetColumns}
				/>
			)}

			{/* Description Modal */}
			{descriptionModal && (
				<ModalPortal>
					<div className="fixed inset-0 bg-black bg-opacity-50 flex items-center justify-center z-[120]">
						<button
							type="button"
							onClick={() => setDescriptionModal(null)}
							className="fixed inset-0 cursor-default"
							aria-label="Close modal"
						/>
						<div className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-lg w-full mx-4 relative z-10">
							<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600">
								<div className="flex items-center justify-between">
									<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
										{descriptionModal.packageName}
									</h3>
									<button
										type="button"
										onClick={() => setDescriptionModal(null)}
										className="text-secondary-400 hover:text-secondary-600 dark:text-white dark:hover:text-secondary-300"
									>
										<X className="h-5 w-5" />
									</button>
								</div>
							</div>
							<div className="px-6 py-4">
								<p className="text-sm text-secondary-700 dark:text-white whitespace-pre-wrap">
									{descriptionModal.description}
								</p>
							</div>
							<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex justify-end">
								<button
									type="button"
									onClick={() => setDescriptionModal(null)}
									className="px-4 py-2 text-sm font-medium text-white bg-primary-600 rounded-md hover:bg-primary-700"
								>
									Close
								</button>
							</div>
						</div>
					</div>
				</ModalPortal>
			)}

			{/* Flow 3: Patch selected packages across chosen hosts.
			    When the packages list is filtered to a single host, we inherit
			    that filter: the wizard is locked to that one host so the user
			    isn't offered every other host that happens to have the same
			    package installed. Without a host filter we keep the original
			    multi-host discovery behavior. */}
			{showPatchPackageMultiHostModal && (
				<PatchWizard
					isOpen={showPatchPackageMultiHostModal}
					onClose={() => setShowPatchPackageMultiHostModal(false)}
					mode="trigger"
					patchType="patch_package"
					packageNames={selectedPackages}
					notice={selectedIncludesAppStore ? APP_STORE_PATCH_NOTE : undefined}
					{...(hostFilter && hostFilter !== "all"
						? {
								lockHosts: true,
								presetHosts: [
									{
										id: hostFilter,
										friendly_name: hosts?.find((h) => h.id === hostFilter)
											?.friendly_name,
										hostname: hosts?.find((h) => h.id === hostFilter)?.hostname,
										os_type: hosts?.find((h) => h.id === hostFilter)?.os_type,
									},
								],
								packageMeta: selectedPackageMeta,
							}
						: {})}
					onSuccess={(mode, info) => {
						setSelectedPackages([]);
						setShowPatchPackageMultiHostModal(false);
						queryClient.invalidateQueries({ queryKey: ["patching-dashboard"] });
						queryClient.invalidateQueries({ queryKey: ["patching-runs"] });
						const runs = info?.runs || [];
						if (mode === "approval") {
							toast.success(
								runs.length === 1
									? "Submitted 1 run for approval"
									: `Submitted ${runs.length} runs for approval`,
							);
							if (!info?.deferred) navigate("/patching?tab=runs");
							return;
						}
						if (info?.deferred) return;
						const immediate = runs.filter((r) => r.immediate);
						if (mode === "patch" && immediate.length === 1) {
							navigate(`/patching/runs/${immediate[0].runId}`);
						} else {
							navigate("/patching?tab=runs");
						}
					}}
				/>
			)}

			{/* Flow 2: Patch all on the currently filtered host */}
			{showPatchConfirmModal && hostFilter && hostFilter !== "all" && (
				<PatchWizard
					isOpen={showPatchConfirmModal}
					onClose={() => setShowPatchConfirmModal(false)}
					mode="trigger"
					patchType="patch_all"
					lockHosts
					notice={isMacOSHostFilter ? APP_STORE_PATCH_NOTE : undefined}
					presetHosts={[
						{
							id: hostFilter,
							friendly_name: patchModalHostName,
							os_type: hosts?.find((h) => h.id === hostFilter)?.os_type,
						},
					]}
					onSuccess={handlePatchAllSuccess}
				/>
			)}
		</div>
	);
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
			<div className="bg-white dark:bg-secondary-800 rounded-lg p-6 w-full max-w-md">
				<div className="flex justify-between items-center mb-4">
					<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
						Customize Columns
					</h3>
					<button
						type="button"
						onClick={onClose}
						className="text-secondary-400 hover:text-secondary-600 dark:text-white dark:hover:text-secondary-300"
					>
						<X className="h-5 w-5" />
					</button>
				</div>

				<div className="space-y-2">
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
							className={`flex items-center justify-between p-3 border rounded-lg cursor-move w-full ${
								draggedIndex === index
									? "opacity-50"
									: "hover:bg-secondary-50 dark:hover:bg-secondary-700"
							} border-secondary-200 dark:border-secondary-600`}
						>
							<div className="flex items-center gap-3">
								<GripVertical className="h-4 w-4 text-secondary-400 dark:text-white" />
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
								className={`p-1 rounded ${
									column.visible
										? "text-primary-600 hover:text-primary-700"
										: "text-secondary-400 hover:text-secondary-600"
								}`}
							>
								{column.visible ? (
									<EyeIcon className="h-4 w-4" />
								) : (
									<EyeOffIcon className="h-4 w-4" />
								)}
							</button>
						</div>
					))}
				</div>

				<div className="flex justify-between mt-6">
					<button
						type="button"
						onClick={onReset}
						className="px-4 py-2 text-sm font-medium text-secondary-700 dark:text-secondary-200 bg-white dark:bg-secondary-700 border border-secondary-300 dark:border-secondary-600 rounded-md hover:bg-secondary-50 dark:hover:bg-secondary-600"
					>
						Reset to Default
					</button>
					<button
						type="button"
						onClick={onClose}
						className="px-4 py-2 text-sm font-medium text-white bg-primary-600 rounded-md hover:bg-primary-700"
					>
						Done
					</button>
				</div>
			</div>
		</div>
	);

	return <ModalPortal>{modal}</ModalPortal>;
};

export default Packages;

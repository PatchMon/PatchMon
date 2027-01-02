import {
	keepPreviousData,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import {
	ArrowDown,
	ArrowUp,
	ArrowUpDown,
	CheckSquare,
	ChevronLeft,
	ChevronRight,
	Columns,
	Eye as EyeIcon,
	EyeOff as EyeOffIcon,
	Filter,
	GripVertical,
	Info,
	Package,
	RefreshCw,
	Server,
	Shield,
	Square,
	Wrench,
	X,
} from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import BulkActionBar from "../components/BulkActionBar";
import CountUp from "../components/glass/CountUp";
import LoadError from "../components/LoadError";
import CollapsibleSearch from "../components/layout/CollapsibleSearch";
import PageHeader, { HeaderIconButton } from "../components/layout/PageHeader";
import PageStats from "../components/layout/PageStats";
import PatchWizard from "../components/PatchWizard";
import PatchAllLeftOut from "../components/patching/PatchAllLeftOut";
import MobileSelectAll from "../components/ui/MobileSelectAll";
import ModalPortal from "../components/ui/ModalPortal";
import StatPill from "../components/ui/StatPill";
import TableShell from "../components/ui/TableShell";
import Toggle from "../components/ui/Toggle";
import Tooltip from "../components/ui/Tooltip";
import { useDialogFocus } from "../components/ui/useDialogFocus";
import { useAuth } from "../contexts/AuthContext";
import { useToast } from "../contexts/ToastContext";
import {
	BrewStatusBadges,
	DeprecatedOnMacsHint,
	HomepageLink,
	MacPackageSourceBadge,
	PossibleAppStoreUpdate,
} from "../ee/macos/MacPackageSourceBadge";
import {
	APP_STORE_PATCH_NOTE,
	MACOS_PATCH_ALL_TITLE,
	macRowSource,
	onlyMacHostRow,
	possibleAppStoreUpdate,
} from "../ee/macos/macosAgent";
import { MAC_PACKAGE_SOURCE_SEGMENTS } from "../ee/macos/macSourceSegments";
import { useClientMode } from "../ee/msp/useClientMode";
import { useHasMacHosts } from "../hooks/useHasMacHosts";
import { usePageRefresh } from "../hooks/usePageRefresh";
import { useRangeSelect } from "../hooks/useRangeSelect";
import { dashboardAPI, packagesAPI } from "../utils/api";
import { fetchHostPackages } from "../utils/hostPackages";
import { isMacOSHost } from "../utils/hostPlatform";
import { failedToLoad } from "../utils/loadErrors";
import { packageCategoryLabel } from "../utils/packageCategory";
import { patchAllHint } from "../utils/patchAllLeftOut";
import { patchRunsToast } from "../utils/patchingApi";
import {
	isPacmanHost,
	PACMAN_SELECTED_PATCH_UNSUPPORTED,
} from "../utils/patchSupport";
import { securityUpdatesCoverage } from "../utils/securityCoverage";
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
	"packageHosts",
	"status",
	"latestVersion",
]);

function formatRepoName(name) {
	if (!name) return "-";
	if (name.startsWith("deb-src-")) return name.slice(8);
	if (name.startsWith("deb-")) return name.slice(4);
	return name;
}

const PACKAGE_COLUMN_WIDTH = {
	name: "w-[26rem]",
	packageHosts: "w-32",
	status: "w-56",
	latestVersion: "w-40",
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

const Packages = () => {
	const navigate = useNavigate();
	const queryClient = useQueryClient();
	const toast = useToast();
	const { canManagePatching, canViewDashboard, canViewHosts } = useAuth();
	const clientMode = useClientMode();
	const dashboardClosed = clientMode && !canViewDashboard();
	const hostsClosed = clientMode && !canViewHosts();
	const [searchParams, setSearchParams] = useSearchParams();
	const searchParam = searchParams.get("search");
	const [searchTerm, setSearchTerm] = useState(() => searchParam || "");
	const [categoryFilter, setCategoryFilter] = useState("all");
	const [updateStatusFilter, setUpdateStatusFilter] = useState("all-packages");
	const [hostFilter, setHostFilter] = useState("all");
	const [sortField, setSortField] = useState("status");
	const [sortDirection, setSortDirection] = useState("asc");
	const [showColumnSettings, setShowColumnSettings] = useState(false);
	const [descriptionModal, setDescriptionModal] = useState(null); // { packageName, description }
	const descriptionPanelRef = useRef(null);
	useDialogFocus(descriptionPanelRef, {
		isOpen: Boolean(descriptionModal),
		onClose: () => setDescriptionModal(null),
	});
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
	useEffect(() => {
		if (searchParam !== null) setSearchTerm(searchParam);
	}, [searchParam]);

	// Debounce search for backend (avoid refetch on every keystroke)
	const [debouncedSearch, setDebouncedSearch] = useState(() =>
		(searchParam || "").trim(),
	);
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
	const hasMacHosts = useHasMacHosts(!hostsClosed);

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
			{ id: "packageHosts", label: "Installed On", visible: true, order: 1 },
			{ id: "status", label: "Status", visible: true, order: 2 },
			{ id: "latestVersion", label: "Latest Version", visible: true, order: 3 },
			{ id: "sourceRepos", label: "Source Repos", visible: true, order: 4 },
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

	// Update column configuration
	const updateColumnConfig = (newConfig) => {
		setColumnConfig(newConfig);
		localStorage.setItem("packages-column-config", JSON.stringify(newConfig));
	};

	// Handle hosts click (view hosts where package is installed)
	const handlePackageHostsClick = async (pkg) => {
		if (hostsClosed) {
			navigate(`/packages/${encodeURIComponent(pkg.id)}`);
			return;
		}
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

	const packagesQuery = useQuery({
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

	const { data: packagesResponse, isLoading } = packagesQuery;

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
	const statsQuery = useQuery({
		queryKey: ["dashboardStats"],
		queryFn: () => dashboardAPI.getStats().then((res) => res.data),
		enabled: !dashboardClosed,
	});

	const { data: dashboardStats } = statsQuery;
	const statsFailed = failedToLoad(statsQuery);

	const categoriesQuery = useQuery({
		queryKey: ["packageCategories"],
		queryFn: () => packagesAPI.getCategories().then((res) => res.data),
		staleTime: 5 * 60 * 1000,
	});

	const { data: categories = [] } = categoriesQuery;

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
		const t = patchRunsToast(runs);
		toast[t.type](t.message);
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

	const selectParam = searchParams.get("select");
	// biome-ignore lint/correctness/useExhaustiveDependencies: the link's own host and reason decide what is selected.
	useEffect(() => {
		if (!selectParam || !hostParam) return undefined;
		let left = false;
		fetchHostPackages(hostParam, { needsUpdate: "true" })
			.then((pkgs) => {
				if (left) return;
				const chosen = pkgs
					.map((p) => [
						p.name,
						windowsPatchInfo(
							p.packageHosts?.find((h) => h.hostId === hostParam),
						),
					])
					.filter(
						([, info]) =>
							info.patchable && info.patchAllLeftOut === selectParam,
					);
				setSelectedPackages(chosen.map(([name]) => name));
				setSelectedPackageMeta(
					Object.fromEntries(
						chosen.map(([name, { source, featureUpgrade }]) => [
							name,
							{ source, featureUpgrade },
						]),
					),
				);
				setSearchParams(
					(prev) => {
						const next = new URLSearchParams(prev);
						next.delete("select");
						return next;
					},
					{ replace: true },
				);
			})
			.catch(() => {
				if (!left) toast.error("The updates could not be selected.");
			});
		return () => {
			left = true;
		};
	}, [selectParam, hostParam]);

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
	const hostOptionsQuery = useQuery({
		queryKey: ["hostOptions", "packages"],
		queryFn: () =>
			dashboardAPI.getHostOptions({ limit: 5000 }).then((res) => res.data),
		enabled: !hostsClosed,
		staleTime: 5 * 60 * 1000, // Data stays fresh for 5 minutes
		refetchOnWindowFocus: false, // Don't refetch when window regains focus
	});

	const { data: hosts } = hostOptionsQuery;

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
	const scopedHostQuery = useQuery({
		queryKey: ["packagesHostStats", hostFilter],
		queryFn: () =>
			dashboardAPI
				.getHostDetail(hostFilter, { limit: 1 })
				.then((res) => res.data),
		enabled: isHostScoped && !hostsClosed,
		staleTime: 60 * 1000,
	});

	const { data: scopedHost } = scopedHostQuery;
	const patchAllNote =
		canManagePatching() && scopedHost?.ws_status?.connected
			? patchAllHint(scopedHost.patch_all, scopedHost.stats?.security_updates)
			: null;
	const noHostFigure = failedToLoad(scopedHostQuery) ? "-" : 0;
	const noFleetFigure = dashboardClosed || statsFailed ? "-" : 0;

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
	const isPacmanHostFilter =
		hostFilter &&
		hostFilter !== "all" &&
		isPacmanHost(hosts?.find((h) => h.id === hostFilter));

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
			: onlyMacHostRow(pkg.packageHosts);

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
	const selectableNames = selectableOnPage.map((p) => p.name);
	const {
		handleToggle: handleRangeToggle,
		handleMouseDown: handleRangeMouseDown,
	} = useRangeSelect({
		orderedIds: selectableNames,
		isSelected: (name) => selectedPackages.includes(name),
		toggle: (name) => {
			const pkg = selectableOnPage.find((p) => p.name === name);
			if (pkg) handleSelectPackage(pkg);
		},
		applyRange: (names, select) => {
			const nameSet = new Set(names);
			if (select) {
				rememberMeta(selectableOnPage.filter((p) => nameSet.has(p.name)));
				setSelectedPackages((prev) => [...new Set([...prev, ...names])]);
			} else {
				setSelectedPackages((prev) => prev.filter((n) => !nameSet.has(n)));
			}
		},
	});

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
	const openColumns = clientMode
		? columnConfig.filter((column) => column.id !== "sourceRepos")
		: columnConfig;
	const visibleColumns = openColumns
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
		const newConfig = [...openColumns];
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
			{ id: "packageHosts", label: "Installed On", visible: true, order: 1 },
			{ id: "status", label: "Status", visible: true, order: 2 },
			{ id: "latestVersion", label: "Latest Version", visible: true, order: 3 },
			{ id: "sourceRepos", label: "Source Repos", visible: true, order: 4 },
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
							<div className="flex-1 min-w-0">
								<Tooltip content={pkg.name} variant="label">
									<div className="text-sm font-medium text-secondary-900 dark:text-white group-hover:text-primary-600 dark:group-hover:text-primary-400 truncate">
										{pkg.name}
									</div>
								</Tooltip>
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
							<span className="badge-success w-fit">Up to date</span>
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
					<div className="text-sm text-secondary-900 dark:text-white whitespace-normal break-all">
						{pkg.latestVersion || "N/A"}
					</div>
				);
			case "sourceRepos": {
				const repos = pkg.sourceRepos || [];
				if (repos.length === 0 && macRowSource(pkg, macRowFor(pkg)))
					return <MacPackageSourceBadge pkg={pkg} hostRow={macRowFor(pkg)} />;
				if (repos.length === 0 && pkg.category)
					return (
						<span className="badge-secondary text-xs" title={pkg.category}>
							{packageCategoryLabel(pkg.category)}
						</span>
					);
				if (repos.length === 0)
					return (
						<span className="text-xs text-secondary-400 dark:text-secondary-500">
							-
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
		? (scopedHost?.stats?.total_packages ?? noHostFigure)
		: totalPackages;

	// Backend aggregate across the whole filtered set, not just this page. Only
	// meaningful fleet-wide: on one host every package is installed exactly once,
	// so the card would just restate Packages.
	const totalInstallationsCount = packagesResponse?.totalInstalls ?? 0;

	const outdatedPackagesCount = isHostScoped
		? (scopedHost?.stats?.outdated_packages ?? noHostFigure)
		: (dashboardStats?.cards?.totalOutdatedPackages ?? noFleetFigure);

	const securityUpdatesCount = isHostScoped
		? (scopedHost?.stats?.security_updates ?? noHostFigure)
		: (dashboardStats?.cards?.securityUpdates ?? noFleetFigure);
	const securityCoverage = isHostScoped
		? null
		: securityUpdatesCoverage(dashboardStats);

	const [showFilters, setShowFilters] = useState(false);
	const filtersRef = useRef(null);
	const filtersButtonRef = useRef(null);
	const filtersPanelRef = useRef(null);
	const chipRowRef = useRef(null);
	const pendingChipFocus = useRef(null);
	const categoryFilterId = useId();
	const updateStatusFilterId = useId();
	const hostFilterId = useId();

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

	useEffect(() => {
		const pending = pendingChipFocus.current;
		if (!pending) return;
		const chips = [
			...(chipRowRef.current?.querySelectorAll("[data-filter-chip]") ?? []),
		];
		const stillThere =
			pending.key === "*"
				? chips.length > 0
				: chips.some((c) => c.dataset.filterChip === pending.key);
		if (stillThere) return;
		pendingChipFocus.current = null;
		(
			chips[Math.min(pending.index, chips.length - 1)] ??
			filtersButtonRef.current
		)?.focus();
	});

	const closeFilters = () => {
		setShowFilters(false);
		filtersButtonRef.current?.focus();
	};

	const UPDATE_STATUS_LABELS = {
		"needs-updates": "Needing updates",
		"security-updates": "Security updates",
		"regular-updates": "Regular updates",
	};
	const activeFilterChips = [
		updateStatusFilter !== "all-packages" && {
			key: "status",
			label: `Showing: ${UPDATE_STATUS_LABELS[updateStatusFilter] ?? updateStatusFilter}`,
			clear: () => setUpdateStatusFilter("all-packages"),
		},
		categoryFilter !== "all" && {
			key: "category",
			label: isMacOSHostFilter
				? `Source: ${MAC_PACKAGE_SOURCE_SEGMENTS.find((seg) => seg.value === categoryFilter)?.label ?? categoryFilter}`
				: `Category: ${packageCategoryLabel(categoryFilter)}`,
			clear: () => selectCategoryFilter("all"),
		},
		deprecatedOnly && {
			key: "deprecated",
			label: "Deprecated only",
			clear: () => setBooleanParam("deprecated", false),
		},
		requestedOnly &&
			isMacOSHostFilter && {
				key: "requested",
				label: "Requested only",
				clear: () => setBooleanParam("requested", false),
			},
		isHostScoped && {
			key: "host",
			label: `Host: ${patchModalHostName || "Selected host"}`,
			clear: () => selectHostFilter("all"),
		},
	].filter(Boolean);

	const removeChip = (chip, index) => {
		pendingChipFocus.current = { key: chip.key, index };
		chip.clear();
	};

	const resetFilters = () => {
		setUpdateStatusFilter("all-packages");
		const next = new URLSearchParams(searchParams);
		next.delete("host");
		next.delete("filter");
		next.delete("category");
		next.delete("deprecated");
		next.delete("requested");
		setSearchParams(next, { replace: true });
	};

	const selectClass =
		"w-full border border-secondary-300 dark:border-secondary-600 rounded-lg px-3 py-2 focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white min-h-[44px] sm:min-h-0";
	const labelClass =
		"block text-sm font-medium text-secondary-700 dark:text-secondary-200 mb-1";

	const packagesToolbar = (
		<div className="flex w-full min-w-0 flex-wrap md:flex-nowrap items-center gap-2">
			<CollapsibleSearch
				value={searchTerm}
				onChange={setSearchTerm}
				placeholder="Search packages..."
				label="Search packages"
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
							aria-label="Package filters"
							className="absolute left-0 sm:left-auto sm:right-0 top-full mt-2 z-30 w-[min(20rem,calc(100vw-2rem))] rounded-xl border border-secondary-200 dark:border-secondary-600 bg-white dark:bg-secondary-800 shadow-xl p-4 space-y-3"
						>
							<div className="space-y-3">
								<div>
									<label htmlFor={categoryFilterId} className={labelClass}>
										{isMacOSHostFilter ? "Source" : "Category"}
									</label>
									<select
										id={categoryFilterId}
										value={categoryFilter}
										onChange={(e) => selectCategoryFilter(e.target.value)}
										className={selectClass}
									>
										{isMacOSHostFilter ? (
											MAC_PACKAGE_SOURCE_SEGMENTS.map((segment) => (
												<option key={segment.value} value={segment.value}>
													{segment.value === "all"
														? "All sources"
														: segment.label}
												</option>
											))
										) : (
											<>
												<option value="all">All Categories</option>
												{categories.map((category) => (
													<option key={category} value={category}>
														{packageCategoryLabel(category)}
													</option>
												))}
											</>
										)}
									</select>
									<LoadError
										query={categoriesQuery}
										what="the categories"
										compact
									/>
								</div>
								<div>
									<label htmlFor={updateStatusFilterId} className={labelClass}>
										Update status
									</label>
									<select
										id={updateStatusFilterId}
										value={updateStatusFilter}
										onChange={(e) => setUpdateStatusFilter(e.target.value)}
										className={selectClass}
									>
										<option value="all-packages">All Packages</option>
										<option value="needs-updates">
											Packages Needing Updates
										</option>
										<option value="security-updates">
											Security Updates Only
										</option>
										<option value="regular-updates">
											Regular Updates Only
										</option>
									</select>
								</div>
								<div>
									<label htmlFor={hostFilterId} className={labelClass}>
										Host
									</label>
									<select
										id={hostFilterId}
										value={hostFilter}
										onChange={(e) => selectHostFilter(e.target.value)}
										className={selectClass}
									>
										<option value="all">All Hosts</option>
										{hosts?.map((host) => (
											<option key={host.id} value={host.id}>
												{host.friendly_name}
											</option>
										))}
									</select>
									<LoadError
										query={hostOptionsQuery}
										what="the hosts"
										compact
									/>
								</div>
								{hasMacHosts && (
									<Toggle
										checked={deprecatedOnly}
										onChange={(value) => setBooleanParam("deprecated", value)}
										label="Deprecated only"
										description="Deprecated packages across the fleet"
										size="sm"
									/>
								)}
								{isMacOSHostFilter && (
									<Toggle
										checked={requestedOnly}
										onChange={(value) => setBooleanParam("requested", value)}
										label="Requested only"
										description="Hide Homebrew dependencies that were not installed on request"
										size="sm"
									/>
								)}
							</div>
							<div className="flex items-center justify-between gap-2 pt-1">
								<button
									type="button"
									onClick={() => resetFilters()}
									className="btn-outline min-h-[44px] sm:min-h-0"
								>
									Clear filters
								</button>
								<button
									type="button"
									onClick={() => closeFilters()}
									className="btn-primary min-h-[44px] sm:min-h-0"
								>
									Done
								</button>
							</div>
						</div>
					)}
				</div>
				<button
					type="button"
					onClick={() => setShowColumnSettings(true)}
					aria-label="Columns"
					className="btn-outline hidden md:flex items-center gap-1.5 sm:gap-2 px-2 xl:px-4 md:h-[38px] text-xs sm:text-sm"
				>
					<Columns className="h-4 w-4 flex-shrink-0" />
					<span className="hidden xl:inline">Columns</span>
				</button>
			</div>
		</div>
	);

	if (isLoading) {
		return (
			<div className="flex items-center justify-center h-64">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	}

	if (failedToLoad(packagesQuery)) {
		return <LoadError query={packagesQuery} what="the packages" />;
	}

	return (
		<div className="min-h-0 flex flex-col md:h-[calc(100vh-var(--app-main-inset))] md:overflow-hidden">
			<PageHeader
				toolbar={packagesToolbar}
				actions={
					<>
						{hostFilter && hostFilter !== "all" && canManagePatching() && (
							<button
								type="button"
								onClick={() => setShowPatchConfirmModal(true)}
								aria-label="Patch all packages on this host"
								aria-describedby={patchAllNote ? "patch-all-hint" : undefined}
								className="btn-primary flex items-center gap-2 min-h-[44px] md:min-h-0"
								title={
									isWindowsHostFilter
										? "Install pending Windows updates and winget app upgrades on this host"
										: isMacOSHostFilter
											? MACOS_PATCH_ALL_TITLE
											: "Run system package updates on this host"
								}
							>
								<Wrench className="h-4 w-4" />
								<span className="hidden sm:inline">Patch all</span>
							</button>
						)}
						<HeaderIconButton
							icon={RefreshCw}
							label="Refresh packages data"
							onClick={() => handleRefresh()}
							disabled={isRefreshing}
							spinning={isRefreshing}
						/>
					</>
				}
			/>

			{isHostScoped && patchAllNote && (
				<div className="mb-4">
					<p
						id="patch-all-hint"
						className="text-sm text-secondary-600 dark:text-secondary-300"
					>
						{patchAllNote}
					</p>
					<PatchAllLeftOut
						leftOut={scopedHost.patch_all.left_out}
						hostId={hostFilter}
						canChoose
						className="mt-1"
					/>
				</div>
			)}

			{isHostScoped && (
				<div className="flex flex-wrap items-center gap-2 sm:gap-3 mb-4 text-sm text-secondary-700 dark:text-secondary-200">
					<span>
						Packages on{" "}
						<span className="font-semibold text-secondary-900 dark:text-white">
							{patchModalHostName || "this host"}
						</span>
						. Every figure below counts this host only.
					</span>
					<button
						type="button"
						onClick={clearHostFilter}
						className="btn-outline flex items-center gap-1.5 px-3 py-1.5 min-h-[44px] sm:min-h-0 text-xs sm:text-sm"
						title="Show packages across every host"
					>
						<X className="h-3.5 w-3.5" />
						Clear filter
					</button>
				</div>
			)}

			<PageStats
				count={isHostScoped ? 3 : dashboardClosed || hostsClosed ? 4 : 5}
			>
				<StatPill
					icon={Package}
					iconClass="text-primary-600"
					label="Packages"
					short="All"
					value={<CountUp value={totalPackagesCount} />}
					onClick={() => {
						setUpdateStatusFilter("all-packages");
						setSearchTerm("");
						const next = new URLSearchParams(searchParams);
						next.delete("filter");
						next.delete("category");
						setSearchParams(next, { replace: true });
					}}
					title={
						isHostScoped
							? "Click to show all of this host's packages"
							: "Click to show all packages"
					}
				/>

				{!isHostScoped && (
					<StatPill
						icon={Package}
						iconClass="text-blue-600"
						label="Installations"
						short="Installs"
						value={<CountUp value={totalInstallationsCount} />}
					/>
				)}

				<StatPill
					icon={Package}
					iconClass="text-warning-600"
					label="Outdated Packages"
					short="Outdated"
					value={<CountUp value={outdatedPackagesCount} />}
					onClick={() => {
						setUpdateStatusFilter("needs-updates");
						selectCategoryFilter("all");
						setSearchTerm("");
					}}
					title={
						isHostScoped
							? "Click to filter this host's packages that need updates"
							: "Click to filter packages that need updates"
					}
				/>

				<StatPill
					icon={Shield}
					iconClass="text-danger-600"
					label="Security Packages"
					short="Security"
					value={<CountUp value={securityUpdatesCount} />}
					suffix={securityCoverage?.suffix}
					keepSuffix
					onClick={() => {
						setUpdateStatusFilter("security-updates");
						selectCategoryFilter("all");
						setSearchTerm("");
					}}
					title={
						isHostScoped
							? "Click to filter this host's packages with security updates"
							: [
									securityCoverage?.sentence,
									"Click to filter packages with security updates",
								]
									.filter(Boolean)
									.join(" ")
					}
				/>

				{!isHostScoped && !dashboardClosed && !hostsClosed && (
					<StatPill
						icon={Server}
						iconClass="text-warning-600"
						label="Outdated Hosts"
						short="Hosts"
						value={
							<CountUp
								value={dashboardStats?.cards?.hostsNeedingUpdates ?? 0}
							/>
						}
						onClick={() => navigate("/hosts?filter=needsUpdates")}
						title="Click to view hosts that need updates"
					/>
				)}
			</PageStats>

			{/* Packages List */}
			<div className="card flex-1 flex flex-col md:overflow-hidden min-h-0">
				<div className="px-4 py-4 sm:p-4 flex-1 flex flex-col md:overflow-hidden min-h-0">
					{activeFilterChips.length > 0 && (
						<div className="mb-4">
							<div
								ref={chipRowRef}
								className="flex flex-wrap items-center gap-2"
							>
								{activeFilterChips.map((chip, index) => (
									<button
										key={chip.key}
										type="button"
										data-filter-chip={chip.key}
										onClick={() => removeChip(chip, index)}
										aria-label={`Remove filter ${chip.label}`}
										className="relative inline-flex items-center gap-1 h-7 px-2 rounded-md text-xs font-medium bg-primary-50 text-primary-700 hover:bg-primary-100 dark:bg-primary-900/30 dark:text-primary-200 dark:hover:bg-primary-900/50 transition-colors before:absolute before:inset-x-0 before:-inset-y-2 before:content-[''] sm:before:hidden"
									>
										{chip.label}
										<X className="h-3.5 w-3.5" />
									</button>
								))}
								<button
									type="button"
									onClick={() => {
										pendingChipFocus.current = { key: "*", index: 0 };
										resetFilters();
									}}
									className="text-xs font-medium text-secondary-600 hover:text-secondary-900 dark:text-secondary-300 dark:hover:text-white min-h-[44px] sm:min-h-0 px-1"
								>
									Clear all
								</button>
							</div>
						</div>
					)}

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
									{!clientMode && selectableOnPage.length > 0 && (
										<MobileSelectAll
											checked={allSelectableOnPageSelected}
											onToggle={handleSelectAllOnPage}
											label="Select all on page"
											checkedLabel="Deselect all on page"
										/>
									)}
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
													{!clientMode && (
														<button
															type="button"
															onClick={(e) => handleRangeToggle(pkg.name, e)}
															onMouseDown={handleRangeMouseDown}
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
													)}
													<button
														type="button"
														onClick={() => navigate(`/packages/${pkg.id}`)}
														className="text-left flex-1 min-w-0"
													>
														<div className="flex items-center gap-3">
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
																			Up to date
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
												{!clientMode && pkg.sourceRepos?.length > 0 && (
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
								<TableShell className="hidden md:block h-full">
									<table className="w-full min-w-[60rem] table-fixed divide-y divide-secondary-200 dark:divide-secondary-600">
										<thead className="bg-secondary-50 dark:bg-secondary-700 sticky top-0 z-10">
											<tr>
												<th hidden={clientMode} className="w-12 px-2 py-2">
													<button
														type="button"
														onClick={handleSelectAllOnPage}
														className="flex items-center justify-center w-full"
														disabled={selectableOnPage.length === 0}
														title={
															allSelectableOnPageSelected
																? "Deselect all on page"
																: "Select all on page (shift-click rows to select a range)"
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
														className={`px-4 py-2 text-center text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap ${
															PACKAGE_COLUMN_WIDTH[column.id] || ""
														}`}
													>
														{PACKAGES_SORTABLE_COLUMNS.has(column.id) ? (
															<button
																type="button"
																onClick={() => handleSort(column.id)}
																className="th-sort"
															>
																{column.label}
																{getSortIcon(column.id)}
															</button>
														) : (
															<span className="flex items-center gap-1">
																{column.label}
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
														className={`transition-colors ${
															isSelected ? "row-selected" : "row-hover"
														}`}
													>
														<td hidden={clientMode} className="w-12 px-2 py-2">
															<button
																type="button"
																onClick={(e) => handleRangeToggle(pkg.name, e)}
																onMouseDown={handleRangeMouseDown}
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
								</TableShell>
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

			<BulkActionBar
				open={selectedPackages.length > 0}
				summary={`${selectedPackages.length} ${selectedPackages.length === 1 ? "package" : "packages"} selected`}
				onClear={() => setSelectedPackages([])}
				label="Bulk package actions"
			>
				{canManagePatching() && isPacmanHostFilter && (
					<Tooltip content={PACMAN_SELECTED_PATCH_UNSUPPORTED}>
						<span
							// biome-ignore lint/a11y/noNoninteractiveTabindex: a disabled button cannot take focus, so the wrapper carries the explanation
							tabIndex={0}
							className="inline-flex"
						>
							<button
								type="button"
								disabled
								className="btn-primary flex items-center gap-2 min-h-[44px] sm:min-h-[36px] pointer-events-none disabled:opacity-50 disabled:cursor-not-allowed"
								aria-label={`Patch selected (${selectedPackages.length})`}
							>
								<Wrench className="h-4 w-4" />
								<span className="hidden sm:inline">Patch selected</span>
								{`(${selectedPackages.length})`}
							</button>
						</span>
					</Tooltip>
				)}
				{canManagePatching() && !isPacmanHostFilter && (
					<button
						type="button"
						onClick={() => setShowPatchPackageMultiHostModal(true)}
						className="btn-primary flex items-center gap-2 min-h-[44px] sm:min-h-[36px]"
						aria-label={`Patch selected (${selectedPackages.length})`}
						title={
							hostFilter && hostFilter !== "all"
								? `Patch ${selectedPackages.length} selected package(s) on ${
										patchModalHostName || "this host"
									}`
								: `Patch ${selectedPackages.length} selected package(s) on chosen hosts`
						}
					>
						<Wrench className="h-4 w-4" />
						<span className="hidden sm:inline">Patch selected</span>
						{`(${selectedPackages.length})`}
					</button>
				)}
			</BulkActionBar>

			{/* Column Settings Modal */}
			{showColumnSettings && (
				<ColumnSettingsModal
					columnConfig={openColumns}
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
						<div
							ref={descriptionPanelRef}
							role="dialog"
							aria-modal="true"
							aria-labelledby="package-description-title"
							className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-lg w-full mx-4 relative z-10"
						>
							<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600">
								<div className="flex items-center justify-between">
									<h3
										id="package-description-title"
										className="text-lg font-medium text-secondary-900 dark:text-white"
									>
										{descriptionModal.packageName}
									</h3>
									<button
										type="button"
										onClick={() => setDescriptionModal(null)}
										aria-label="Close"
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
									className="btn-primary"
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
				aria-labelledby="packages-column-settings-title"
				className="bg-white dark:bg-secondary-800 rounded-lg p-6 w-full max-w-md"
			>
				<div className="flex justify-between items-center mb-4">
					<h3
						id="packages-column-settings-title"
						className="text-lg font-medium text-secondary-900 dark:text-white"
					>
						Customize Columns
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

export default Packages;

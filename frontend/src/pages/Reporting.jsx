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
	Bell,
	BookOpen,
	Calendar,
	CheckSquare,
	ChevronLeft,
	ChevronRight,
	GitBranch,
	MoreVertical,
	RefreshCw,
	Search,
	Settings,
	Square,
	Trash2,
	UserCheck,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useLocation, useNavigate, useSearchParams } from "react-router-dom";
import AlertDrawer from "../components/alerting/AlertDrawer";
import AlertStats from "../components/alerting/AlertStats";
import {
	SeverityBadge,
	StatusBadge,
	TypeBadge,
} from "../components/alerting/alertBadges";
import PageHeader, {
	HeaderIconButton,
	HeaderTabs,
} from "../components/layout/PageHeader";
import MobileSelectAll from "../components/ui/MobileSelectAll";
import TableShell from "../components/ui/TableShell";
import { useAuth } from "../contexts/AuthContext";
import { useConfirm } from "../contexts/ConfirmContext";
import { useToast } from "../contexts/ToastContext";
import { useAlertMutations } from "../hooks/useAlertMutations";
import { searchWithoutTab, useTabParam } from "../hooks/useTabParam";
import { alertAssigneesQuery, alertStatsQuery } from "../queries/pageQueries";
import {
	alertAge,
	HANDLING_GROUPS,
	HANDLING_VIEWS,
	handlingView,
	userLabel,
} from "../utils/alertHandling";
import { ASSIGNMENT_ACTIONS, formatAlertType } from "../utils/alertLabels";

import { alertsAPI, formatDate } from "../utils/api";
import { anchorVertically } from "../utils/popoverPosition";
import { NotificationPanel } from "./settings/AlertChannels";
import { AlertSettings } from "./settings/AlertSettings";

// System-only actions that should not appear in user-facing menus
const SYSTEM_ONLY_ACTIONS = new Set(["created", "updated"]);

// Approximate row metrics for the actions menu, used only to decide whether it
// would rather open upwards. The rendered height is capped either way.
const ACTION_HEIGHT = 36;
const SECTION_HEADING_HEIGHT = 24;
const MENU_PADDING = 8;

// Assignment filter values that are not a specific user id
const ASSIGNMENT_PRESETS = new Set([
	"all",
	"assignedToMe",
	"assigned",
	"unassigned",
]);

const isResponderAssignment = (value) =>
	Boolean(value) && !ASSIGNMENT_PRESETS.has(value);

const userDisplayName = (user) =>
	`${user.first_name || ""} ${user.last_name || ""}`.trim() ||
	user.username ||
	user.email ||
	"Unknown user";

const VALID_TABS = new Set([
	"alerts",
	"alert-settings",
	"destinations",
	"rules",
	"reports",
	"log",
]);

const ALERT_TH =
	"px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap";
const ALERT_TD = "px-3 sm:px-4 py-2";

const ALERT_COLUMNS = 8;
const DEFAULT_SORT = "handling";

const withoutDrawerParams = (search) => {
	const params = new URLSearchParams(searchWithoutTab(search));
	params.delete("alert");
	params.delete("view");
	return params.toString();
};

const groupRuns = (alerts, grouped) => {
	if (!grouped) return [{ key: "all", state: null, alerts }];
	const runs = [];
	for (const alert of alerts) {
		const state = alert.handling_state || "unacknowledged";
		const last = runs[runs.length - 1];
		if (last && last.state === state) last.alerts.push(alert);
		else runs.push({ key: `${state}-${runs.length}`, state, alerts: [alert] });
	}
	return runs;
};

const PAGE_SIZE_OPTIONS = [25, 50, 100, 200];
const DEFAULT_PAGE_SIZE = 50;
const PAGE_SIZE_STORAGE_KEY = "alerts-page-size";

const readStoredPageSize = () => {
	const stored = Number.parseInt(
		localStorage.getItem(PAGE_SIZE_STORAGE_KEY),
		10,
	);
	return PAGE_SIZE_OPTIONS.includes(stored) ? stored : DEFAULT_PAGE_SIZE;
};

const Reporting = () => {
	const { user: me, hasPermission } = useAuth();
	const canListUsers =
		typeof hasPermission === "function"
			? hasPermission("can_view_users")
			: true;
	const queryClient = useQueryClient();
	const toast = useToast();
	const confirm = useConfirm();
	const [searchParams, setSearchParams] = useSearchParams();
	const location = useLocation();
	const openAlertId = searchParams.get("alert");
	const urlView = searchParams.get("view");

	const urlTab = searchParams.get("tab");
	const urlSeverity = searchParams.get("severity");
	const urlStatus = searchParams.get("status");
	const urlType = searchParams.get("type");
	const urlAssignment = searchParams.get("assignment");

	const [searchTerm, setSearchTerm] = useState("");
	const [severityFilter, setSeverityFilter] = useState(urlSeverity || "all");
	const [typeFilter, setTypeFilter] = useState(urlType || "all");
	const [statusFilter, setStatusFilter] = useState(urlStatus || "all");
	const [assignmentFilter, setAssignmentFilter] = useState(
		urlAssignment || "all",
	);
	const [viewId, setViewId] = useState(handlingView(urlView).id);
	const [sortField, setSortField] = useState(DEFAULT_SORT);
	const [sortDirection, setSortDirection] = useState("asc");
	const [openActionMenu, setOpenActionMenu] = useState(null);
	const [menuPosition, setMenuPosition] = useState({
		top: 0,
		right: 0,
		maxHeight: 0,
	});
	const menuAnchorRef = useRef(null);
	const [selectedAlerts, setSelectedAlerts] = useState(new Set());
	const [activeTab, setActiveTab] = useState(
		VALID_TABS.has(urlTab) ? urlTab : "alerts",
	);
	const [currentPage, setCurrentPage] = useState(1);
	const [pageSize, setPageSize] = useState(readStoredPageSize);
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

	useTabParam(activeTab);

	useEffect(() => {
		if (urlTab && VALID_TABS.has(urlTab)) {
			setActiveTab(urlTab);
		}
	}, [urlTab]);

	useEffect(() => {
		setViewId(handlingView(urlView).id);
	}, [urlView]);

	const updateParams = useCallback(
		(mutate) =>
			setSearchParams(
				(prev) => {
					const next = new URLSearchParams(prev);
					mutate(next);
					return next;
				},
				{ replace: true },
			),
		[setSearchParams],
	);

	const selectView = (id) => {
		setViewId(id);
		setSortField(DEFAULT_SORT);
		setSortDirection("asc");
		updateParams((p) => (id === "all" ? p.delete("view") : p.set("view", id)));
	};

	const navigate = useNavigate();
	const pushedAlertRef = useRef(false);
	const openAlert = (id) => {
		pushedAlertRef.current = !openAlertId;
		setSearchParams((prev) => {
			const next = new URLSearchParams(prev);
			next.set("alert", id);
			return next;
		});
	};
	const closeAlert = useCallback(() => {
		if (pushedAlertRef.current) {
			pushedAlertRef.current = false;
			navigate(-1);
			return;
		}
		updateParams((p) => p.delete("alert"));
	}, [navigate, updateParams]);

	const filterSearch = withoutDrawerParams(location.search);
	useEffect(() => {
		const params = new URLSearchParams(filterSearch);
		setSeverityFilter(params.get("severity") || "all");
		setStatusFilter(params.get("status") || "all");
		setTypeFilter(params.get("type") || "all");
		setAssignmentFilter(params.get("assignment") || "all");
	}, [filterSearch]);

	const tabs = [
		{ id: "alerts", name: "Alerts", icon: AlertTriangle },
		{ id: "alert-settings", name: "Alert Lifecycle", icon: Settings },
		{ id: "destinations", name: "Destinations", icon: Bell },
		{ id: "rules", name: "Event Rules", icon: GitBranch },
		{ id: "reports", name: "Scheduled Reports", icon: Calendar },
		{ id: "log", name: "Delivery Log", icon: BookOpen },
	];

	// Server-side filtering, sorting and pagination for the alerts table.
	const alertsQueryParams = useMemo(() => {
		const params = {
			page: currentPage,
			limit: pageSize,
			sortBy: sortField,
			sortOrder: sortDirection,
		};
		if (debouncedSearch) params.search = debouncedSearch;
		if (severityFilter !== "all") params.severity = severityFilter;
		if (typeFilter !== "all") params.type = typeFilter;
		if (statusFilter !== "all") params.status = statusFilter;
		const view = handlingView(viewId);
		if (view.handling) params.handling = view.handling;
		if (assignmentFilter === "assignedToMe") {
			params.assignedToMe = "true";
		} else if (assignmentFilter !== "all") {
			params.assignment = assignmentFilter;
		}
		return params;
	}, [
		currentPage,
		pageSize,
		sortField,
		sortDirection,
		debouncedSearch,
		severityFilter,
		typeFilter,
		statusFilter,
		assignmentFilter,
		viewId,
	]);

	const {
		data: alertsResponse,
		isLoading: alertsLoading,
		isFetching: isFetchingAlerts,
		error: alertsError,
	} = useQuery({
		queryKey: ["alerts", "page", alertsQueryParams],
		queryFn: async () => {
			const response = await alertsAPI.getAlerts(alertsQueryParams);
			return response.data;
		},
		enabled: activeTab === "alerts",
		placeholderData: keepPreviousData,
		refetchInterval: 30000,
		refetchOnWindowFocus: true,
		refetchOnMount: true,
		staleTime: 0,
	});

	// Distinct alert types for the type filter. A single page of rows can no
	// longer supply the full option list.
	const { data: alertTypes } = useQuery({
		queryKey: ["alert-types"],
		queryFn: async () => {
			const response = await alertsAPI.getAlertTypes();
			return response.data.data || [];
		},
		enabled: activeTab === "alerts",
		staleTime: 5 * 60 * 1000,
	});

	const { data: statsData, isLoading: statsLoading } =
		useQuery(alertStatsQuery);

	// Fetch available actions
	const { data: availableActions } = useQuery({
		queryKey: ["alert-actions"],
		queryFn: async () => {
			const response = await alertsAPI.getAvailableActions();
			return response.data.data || [];
		},
	});

	const { data: usersData } = useQuery({
		...alertAssigneesQuery,
		enabled: canListUsers,
	});

	const workflowActions = useMemo(
		() =>
			(availableActions || []).filter(
				(a) => !a.is_state_action && !SYSTEM_ONLY_ACTIONS.has(a.name),
			),
		[availableActions],
	);
	const stepActions = useMemo(
		() => workflowActions.filter((a) => !ASSIGNMENT_ACTIONS.has(a.name)),
		[workflowActions],
	);
	const resolutionActions = useMemo(
		() => (availableActions || []).filter((a) => a.is_state_action),
		[availableActions],
	);

	const alertMutations = useAlertMutations({
		me,
		actions: availableActions || [],
	});

	// Delete alerts mutation
	const deleteAlertsMutation = useMutation({
		mutationFn: async (alertIds) => {
			if (alertIds.length === 1) {
				return alertsAPI.deleteAlert(alertIds[0]);
			} else {
				return alertsAPI.bulkDeleteAlerts(alertIds);
			}
		},
		onSuccess: () => {
			// Immediately refetch to show changes
			queryClient.invalidateQueries({ queryKey: ["alerts"] });
			queryClient.invalidateQueries({ queryKey: ["alert-stats"] });
			setSelectedAlerts(new Set()); // Clear selection after delete
		},
	});

	// Bulk action mutation (acknowledge, resolve, etc. for multiple alerts)
	const bulkActionMutation = useMutation({
		mutationFn: async ({ alertIds, action }) => {
			return alertsAPI.bulkAction(alertIds, action);
		},
		onSuccess: (_data, variables) => {
			queryClient.invalidateQueries({ queryKey: ["alerts"] });
			queryClient.invalidateQueries({ queryKey: ["alert-stats"] });
			setSelectedAlerts(new Set());
			toast.success(
				`${variables.alertIds.length} alert(s) updated: ${variables.action}`,
			);
		},
		onError: (err) => {
			toast.error(err.response?.data?.error || "Failed to perform bulk action");
		},
	});

	// Handle bulk action on selected alerts
	const handleBulkAction = async (actionName) => {
		if (selectedAlerts.size === 0) return;
		await bulkActionMutation.mutateAsync({
			alertIds: Array.from(selectedAlerts),
			action: actionName,
		});
	};

	// Track previous stats for trend indicators
	const prevStatsRef = useRef(null);
	useEffect(() => {
		if (statsData && prevStatsRef.current === null) {
			prevStatsRef.current = statsData;
		}
	}, [statsData]);

	const alerts = alertsResponse?.data || [];
	const stats = statsData || {};

	const isRefreshing = isFetchingAlerts;

	// Derive the row range from the response rather than local state so the
	// count stays in step with the rows on screen while a new page loads.
	const alertsPagination = alertsResponse?.pagination || {};
	const totalAlerts = alertsPagination.total || 0;
	const totalPages = Math.max(1, alertsPagination.pages || 1);
	const startIndex =
		totalAlerts === 0
			? 0
			: ((alertsPagination.page || currentPage) - 1) *
				(alertsPagination.limit || pageSize);
	const endIndex = Math.min(startIndex + alerts.length, totalAlerts);
	const filtersActive =
		Boolean(searchTerm) ||
		severityFilter !== "all" ||
		typeFilter !== "all" ||
		statusFilter !== "all" ||
		assignmentFilter !== "all";
	const activeView = handlingView(viewId);
	const grouped = sortField === DEFAULT_SORT;
	const runs = groupRuns(alerts, grouped);

	const assignmentUsers = usersData || [];
	const responderFilterActive = isResponderAssignment(assignmentFilter);
	const responderInUserList = assignmentUsers.some(
		(u) => u.id === assignmentFilter,
	);

	// biome-ignore lint/correctness/useExhaustiveDependencies: resetting to page 1 is the intent whenever a filter, sort or page size changes
	useEffect(() => {
		setCurrentPage(1);
		setSelectedAlerts(new Set());
	}, [
		debouncedSearch,
		severityFilter,
		typeFilter,
		statusFilter,
		assignmentFilter,
		viewId,
		sortField,
		sortDirection,
		pageSize,
	]);

	// Deleting the last rows of the final page can leave currentPage past the
	// end of the result set.
	useEffect(() => {
		if (currentPage <= totalPages) return;
		setCurrentPage(totalPages);
	}, [currentPage, totalPages]);

	const goToPage = (nextPage) => {
		setCurrentPage(Math.min(Math.max(nextPage, 1), totalPages));
		setSelectedAlerts(new Set());
	};

	const handlePageSizeChange = (newPageSize) => {
		setPageSize(newPageSize);
		localStorage.setItem(PAGE_SIZE_STORAGE_KEY, String(newPageSize));
	};

	const handleRefresh = () => {
		queryClient.invalidateQueries({ queryKey: ["alerts"] });
		queryClient.invalidateQueries({ queryKey: ["alert-stats"] });
	};

	// Handle sort
	const handleSort = (field) => {
		if (sortField === field) {
			setSortDirection(sortDirection === "asc" ? "desc" : "asc");
		} else {
			setSortField(field);
			setSortDirection("asc");
		}
	};

	// Get sort icon
	const getSortIcon = (field) => {
		if (sortField !== field) {
			return <ArrowUpDown className="h-4 w-4 text-secondary-400" />;
		}
		return sortDirection === "asc" ? (
			<ArrowUp className="h-4 w-4 text-primary-600" />
		) : (
			<ArrowDown className="h-4 w-4 text-primary-600" />
		);
	};

	const handleAction = (alertId, action) =>
		alertMutations.performAction.mutate({ alertId, action });

	const assignAlert = (alertId, userId) => {
		const user = !userId
			? null
			: userId === me?.id
				? me
				: assignmentUsers.find((u) => u.id === userId) || { id: userId };
		alertMutations.assign.mutate({ alertId, user });
	};

	// Calculate menu position based on button location
	const calculateMenuPosition = useCallback(() => {
		const anchor = menuAnchorRef.current;
		if (!anchor) return;
		const rect = anchor.getBoundingClientRect();
		const desiredHeight =
			(stepActions.length + resolutionActions.length + 1) * ACTION_HEIGHT +
			(stepActions.length > 0 ? SECTION_HEADING_HEIGHT : 0) +
			(resolutionActions.length > 0 ? SECTION_HEADING_HEIGHT : 0) +
			MENU_PADDING;
		const { top, maxHeight } = anchorVertically(rect, desiredHeight);
		setMenuPosition({
			top,
			right: Math.max(0, window.innerWidth - rect.right),
			maxHeight,
		});
	}, [stepActions.length, resolutionActions.length]);

	// Update menu position when menu opens
	useEffect(() => {
		if (openActionMenu) {
			calculateMenuPosition();
			const handleScroll = () => {
				if (openActionMenu) {
					calculateMenuPosition();
				}
			};
			const handleResize = () => {
				if (openActionMenu) {
					calculateMenuPosition();
				}
			};
			window.addEventListener("scroll", handleScroll, true);
			window.addEventListener("resize", handleResize);
			return () => {
				window.removeEventListener("scroll", handleScroll, true);
				window.removeEventListener("resize", handleResize);
			};
		}
	}, [openActionMenu, calculateMenuPosition]);

	useEffect(() => {
		if (!openActionMenu) return undefined;
		const handleClickOutside = (event) => {
			const anchor = menuAnchorRef.current;
			if (anchor?.contains(event.target)) return;
			const menuElement = document.querySelector(
				`[data-menu-id="${openActionMenu}"]`,
			);
			if (menuElement && !menuElement.contains(event.target)) {
				setOpenActionMenu(null);
			}
		};
		const handleKey = (event) => {
			if (event.key !== "Escape") return;
			event.preventDefault();
			setOpenActionMenu(null);
			menuAnchorRef.current?.focus();
		};
		document.addEventListener("mousedown", handleClickOutside);
		document.addEventListener("keydown", handleKey);
		return () => {
			document.removeEventListener("mousedown", handleClickOutside);
			document.removeEventListener("keydown", handleKey);
		};
	}, [openActionMenu]);

	const toggleActionMenu = (alertId, anchor) => {
		if (openActionMenu === alertId) {
			setOpenActionMenu(null);
			return;
		}
		menuAnchorRef.current = anchor;
		setOpenActionMenu(alertId);
		setTimeout(() => calculateMenuPosition(), 0);
	};

	const renderMenuButton = (alert, className) => (
		<button
			type="button"
			onClick={(e) => {
				e.stopPropagation();
				toggleActionMenu(alert.id, e.currentTarget);
			}}
			aria-label={`Actions for alert ${alert.title}`}
			aria-haspopup="menu"
			aria-expanded={openActionMenu === alert.id}
			className={`text-secondary-500 hover:text-secondary-700 dark:text-secondary-300 dark:hover:text-white ${className}`}
		>
			<MoreVertical className="h-5 w-5" />
		</button>
	);

	const renderAssignControl = (alert, className, buttonClassName) => {
		if (canListUsers) {
			return (
				<select
					value={alert.assigned_to_user_id || ""}
					onChange={(e) => {
						e.stopPropagation();
						assignAlert(alert.id, e.target.value);
					}}
					aria-label={`Assign alert ${alert.title}`}
					className={`text-sm border border-secondary-300 dark:border-secondary-600 rounded-md bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white hover:border-primary-500 focus:outline-none focus:ring-2 focus:ring-primary-500 focus:border-primary-500 ${className}`}
				>
					<option value="">Unassigned</option>
					{alert.assigned_to_user_id &&
						!assignmentUsers.some(
							(u) => u.id === alert.assigned_to_user_id,
						) && (
							<option value={alert.assigned_to_user_id}>
								{alert.assigned_to_user_id === me?.id
									? userLabel(me) || "You"
									: userLabel(alert.users_assigned) || "Another user"}
							</option>
						)}
					{assignmentUsers.map((u) => (
						<option key={u.id} value={u.id}>
							{u.username || u.email}
						</option>
					))}
				</select>
			);
		}
		const mine = Boolean(me?.id) && alert.assigned_to_user_id === me.id;
		return (
			<span className="flex items-center gap-2 flex-wrap text-sm text-secondary-700 dark:text-white">
				<span>
					{mine
						? "You"
						: alert.assigned_to_user_id
							? userLabel(alert.users_assigned) || "Another user"
							: "Unassigned"}
				</span>
				{!mine && (
					<button
						type="button"
						onClick={(e) => {
							e.stopPropagation();
							assignAlert(alert.id, me?.id);
						}}
						aria-label={`Assign alert ${alert.title} to me`}
						className={`btn-outline gap-1.5 text-xs px-2 py-1 ${buttonClassName || ""}`}
					>
						<UserCheck className="h-3.5 w-3.5" />
						Assign to me
					</button>
				)}
			</span>
		);
	};

	const handleRowClick = (alert) => openAlert(alert.id);

	// Handle checkbox selection
	const handleSelectAlert = (alertId, checked) => {
		const newSelected = new Set(selectedAlerts);
		if (checked) {
			newSelected.add(alertId);
		} else {
			newSelected.delete(alertId);
		}
		setSelectedAlerts(newSelected);
	};

	const allOnPageSelected =
		selectedAlerts.size > 0 && selectedAlerts.size === alerts.length;

	// Handle select all (current page only)
	const handleSelectAll = (checked) => {
		if (checked) {
			setSelectedAlerts(new Set(alerts.map((a) => a.id)));
		} else {
			setSelectedAlerts(new Set());
		}
	};

	// Handle delete selected alerts
	const handleDeleteSelected = async () => {
		if (selectedAlerts.size === 0) return;

		const count = selectedAlerts.size;
		const confirmed = await confirm({
			title: "Delete alerts",
			message: `Are you sure you want to delete ${count} alert${count === 1 ? "" : "s"}?`,
			confirmLabel: `Delete ${count} alert${count === 1 ? "" : "s"}`,
		});
		if (!confirmed) return;

		try {
			await deleteAlertsMutation.mutateAsync(Array.from(selectedAlerts));
			toast.success(`${count} alert${count === 1 ? "" : "s"} deleted`);
		} catch (error) {
			console.error("Failed to delete alerts:", error);
			toast.error(error.response?.data?.error || "Failed to delete alerts");
		}
	};

	if (alertsError) {
		return (
			<div className="bg-danger-50 border border-danger-200 rounded-md p-4">
				<div className="flex">
					<AlertTriangle className="h-5 w-5 text-danger-400" />
					<div className="ml-3">
						<h3 className="text-sm font-medium text-danger-800">
							Error loading alerts
						</h3>
						<p className="text-sm text-danger-700 mt-1">
							{alertsError.message || "Failed to load alerts"}
						</p>
						<button
							type="button"
							onClick={handleRefresh}
							className="mt-2 btn-danger text-xs"
						>
							Try again
						</button>
					</div>
				</div>
			</div>
		);
	}

	return (
		<div className="space-y-6">
			<PageHeader
				tabs={
					<HeaderTabs
						tabs={tabs.map((tab) => ({
							id: tab.id,
							label: tab.name,
							icon: tab.icon,
						}))}
						active={activeTab}
						onChange={setActiveTab}
						label="Reporting sections"
					/>
				}
				actions={
					<HeaderIconButton
						icon={RefreshCw}
						label="Refresh reporting data"
						onClick={handleRefresh}
						disabled={isRefreshing}
						spinning={isRefreshing}
					/>
				}
			/>

			<AlertStats
				stats={stats}
				loading={statsLoading}
				selectedFilter={activeTab === "alerts" ? severityFilter : null}
				onSelect={(filter) => {
					setActiveTab("alerts");
					setSeverityFilter(filter);
					setStatusFilter("open");
				}}
			/>

			{/* Alerts Tab */}
			{activeTab === "alerts" && (
				<>
					{/* Filters and Search */}
					<div className="card p-4 space-y-4">
						<div className="flex items-center gap-2 flex-wrap">
							<fieldset className="flex gap-2 overflow-x-auto -mx-1 px-1 pb-1 sm:pb-0 sm:flex-wrap min-w-0">
								<legend className="sr-only">Alert views</legend>
								{HANDLING_VIEWS.map((view) => {
									const active = view.id === viewId;
									return (
										<button
											key={view.id}
											type="button"
											onClick={() => selectView(view.id)}
											aria-pressed={active}
											className={`btn-outline whitespace-nowrap px-3 py-1.5 text-sm min-h-[44px] md:min-h-0 ${active ? "bg-primary-50 border-primary-300 text-primary-700 dark:bg-primary-900/40 dark:border-primary-600 dark:text-white" : ""}`}
										>
											{view.label}
										</button>
									);
								})}
							</fieldset>
							{!grouped && (
								<button
									type="button"
									onClick={() => {
										setSortField(DEFAULT_SORT);
										setSortDirection("asc");
									}}
									className="text-sm text-primary-600 dark:text-primary-400 hover:underline min-h-[44px] md:min-h-0"
								>
									Group by handling
								</button>
							)}
						</div>
						<div className="flex flex-col md:flex-row gap-4">
							{/* Search */}
							<div className="flex-1">
								<div className="relative">
									<Search className="absolute left-3 top-1/2 transform -translate-y-1/2 h-4 w-4 text-secondary-400" />
									<input
										type="text"
										placeholder="Search alerts..."
										value={searchTerm}
										onChange={(e) => setSearchTerm(e.target.value)}
										className="w-full pl-10 pr-4 py-2 border border-secondary-300 dark:border-secondary-600 rounded-md bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white"
									/>
								</div>
							</div>

							{/* Filters */}
							<div className="flex flex-wrap gap-2">
								<select
									value={severityFilter}
									onChange={(e) => setSeverityFilter(e.target.value)}
									className="px-3 py-2 border border-secondary-300 dark:border-secondary-600 rounded-md bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white text-sm"
								>
									<option value="all">All Severities</option>
									<option value="informational">Informational</option>
									<option value="warning">Warning</option>
									<option value="error">Error</option>
									<option value="critical">Critical</option>
								</select>

								<select
									value={typeFilter}
									onChange={(e) => setTypeFilter(e.target.value)}
									className="px-3 py-2 border border-secondary-300 dark:border-secondary-600 rounded-md bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white text-sm"
								>
									<option value="all">All Types</option>
									{(alertTypes || []).map((type) => (
										<option key={type} value={type}>
											{formatAlertType(String(type))}
										</option>
									))}
								</select>

								<select
									value={statusFilter}
									onChange={(e) => setStatusFilter(e.target.value)}
									className="px-3 py-2 border border-secondary-300 dark:border-secondary-600 rounded-md bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white text-sm"
								>
									<option value="all">All Status</option>
									<option value="open">Open</option>
									<option value="unacknowledged">Not acknowledged</option>
									<option value="acknowledged">Acknowledged</option>
									<option value="investigating">Investigating</option>
									<option value="escalated">Escalated</option>
									<option value="silenced">Silenced</option>
									<option value="done">Done</option>
									<option value="resolved">Resolved</option>
								</select>

								<select
									value={assignmentFilter}
									onChange={(e) => setAssignmentFilter(e.target.value)}
									className="px-3 py-2 border border-secondary-300 dark:border-secondary-600 rounded-md bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white text-sm"
								>
									<option value="all">All Assignments</option>
									<option value="assignedToMe">Assigned to me</option>
									<option value="assigned">Assigned</option>
									<option value="unassigned">Unassigned</option>
									{assignmentUsers.length > 0 && (
										<optgroup label="Assigned to responder">
											{assignmentUsers.map((u) => (
												<option key={u.id} value={u.id}>
													{userDisplayName(u)}
												</option>
											))}
										</optgroup>
									)}
									{responderFilterActive && !responderInUserList && (
										<option value={assignmentFilter}>
											{usersData ? "Unknown user" : "Loading users"}
										</option>
									)}
								</select>
							</div>
						</div>
					</div>

					{/* Alerts Table */}
					<div className="card overflow-hidden">
						{/* Bulk Actions Bar */}
						{selectedAlerts.size > 0 && (
							<div className="px-4 py-2 bg-primary-50 dark:bg-primary-900 border-b border-secondary-200 dark:border-secondary-700 flex items-center justify-between gap-2 flex-wrap">
								<div className="text-sm text-secondary-700 dark:text-white">
									{selectedAlerts.size} alert(s) selected
								</div>
								<div className="flex items-center gap-2 flex-wrap">
									{stepActions.map((action) => (
										<button
											key={action.name}
											type="button"
											onClick={() => handleBulkAction(action.name)}
											disabled={bulkActionMutation.isPending}
											className="btn-outline px-3 py-1.5 disabled:opacity-50 disabled:cursor-not-allowed"
										>
											{action.display_name}
										</button>
									))}
									{resolutionActions.map((action) => (
										<button
											key={action.name}
											type="button"
											onClick={() => handleBulkAction(action.name)}
											disabled={bulkActionMutation.isPending}
											className="btn-success px-3 py-1.5 disabled:opacity-50 disabled:cursor-not-allowed"
										>
											{action.display_name}
										</button>
									))}
									<button
										type="button"
										onClick={handleDeleteSelected}
										disabled={deleteAlertsMutation.isPending}
										className="btn-danger gap-2 px-3 py-1.5 disabled:opacity-50 disabled:cursor-not-allowed"
									>
										<Trash2 className="h-4 w-4" />
										Delete
									</button>
								</div>
							</div>
						)}
						{alertsLoading ? (
							<div className="text-center py-8">
								<RefreshCw className="h-8 w-8 animate-spin text-primary-600 mx-auto" />
								<p className="mt-2 text-sm text-secondary-500 dark:text-white">
									Loading alerts...
								</p>
							</div>
						) : alerts.length === 0 ? (
							<div className="text-center py-8">
								<AlertTriangle className="h-12 w-12 mx-auto text-secondary-400" />
								<h3 className="mt-2 text-sm font-medium text-secondary-900 dark:text-white">
									No alerts found
								</h3>
								<p className="mt-1 text-sm text-secondary-500 dark:text-secondary-300">
									{filtersActive
										? "Try adjusting your search filters"
										: activeView.id === "all"
											? "No active alerts"
											: activeView.empty}
								</p>
							</div>
						) : (
							<>
								<div className="md:hidden p-3 space-y-3">
									<MobileSelectAll
										checked={allOnPageSelected}
										onToggle={() => handleSelectAll(!allOnPageSelected)}
										label="Select all alerts"
										checkedLabel="Deselect all alerts"
									/>
									{runs.map((run) => (
										<div key={run.key} className="space-y-3">
											{run.state && (
												<h3 className="bg-secondary-100 dark:bg-secondary-700 px-4 py-2 rounded-lg text-sm font-medium text-secondary-900 dark:text-white">
													{HANDLING_GROUPS[run.state]}
												</h3>
											)}
											{run.alerts.map((alert) => {
												const selected = selectedAlerts.has(alert.id);
												return (
													<div
														key={alert.id}
														data-testid="alert-card"
														className={`card p-4 space-y-3 ${selected ? "ring-2 ring-primary-500" : ""}`}
													>
														<div className="flex items-start gap-2">
															<button
																type="button"
																onClick={() =>
																	handleSelectAlert(alert.id, !selected)
																}
																aria-label={`Select alert ${alert.title}`}
																aria-pressed={selected}
																className="-ml-2 -mt-2 min-w-[44px] min-h-[44px] flex items-center justify-center flex-shrink-0"
															>
																{selected ? (
																	<CheckSquare className="h-5 w-5 text-primary-600" />
																) : (
																	<Square className="h-5 w-5 text-secondary-400" />
																)}
															</button>
															<button
																type="button"
																onClick={() => handleRowClick(alert)}
																className="min-w-0 flex-1 text-left"
															>
																<span className="flex flex-wrap items-center gap-1.5">
																	<SeverityBadge severity={alert.severity} />
																	<TypeBadge type={alert.type} />
																	<StatusBadge alert={alert} />
																</span>
																<span className="mt-2 block text-base font-semibold text-secondary-900 dark:text-white break-words">
																	{alert.title}
																</span>
																{alert.message && (
																	<span className="mt-1 block text-sm text-secondary-500 dark:text-secondary-300 line-clamp-2 break-words">
																		{alert.message}
																	</span>
																)}
																<span
																	className="mt-1 block text-xs text-secondary-500 dark:text-secondary-400"
																	title={
																		alert.created_at
																			? formatDate(alert.created_at)
																			: undefined
																	}
																>
																	{alertAge(alert) || "-"}
																</span>
															</button>
															{renderMenuButton(
																alert,
																"-mr-2 -mt-2 min-w-[44px] min-h-[44px] flex items-center justify-center flex-shrink-0",
															)}
														</div>
														<div className="pt-2 border-t border-secondary-200 dark:border-secondary-600">
															<div className="block">
																<span className="text-xs font-medium text-secondary-500 dark:text-white">
																	Assigned to
																</span>
																<div className="mt-1">
																	{renderAssignControl(
																		alert,
																		"w-full min-h-[44px] px-3",
																		"min-h-[44px]",
																	)}
																</div>
															</div>
														</div>
													</div>
												);
											})}
										</div>
									))}
								</div>
								<TableShell className="hidden md:block">
									<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-700">
										<thead className="bg-secondary-50 dark:bg-secondary-800">
											<tr>
												<th scope="col" className={`${ALERT_TH} w-10`}>
													<button
														type="button"
														onClick={() => handleSelectAll(!allOnPageSelected)}
														aria-label="Select all alerts"
														aria-pressed={allOnPageSelected}
														className="flex items-center"
													>
														{allOnPageSelected ? (
															<CheckSquare className="h-4 w-4 text-primary-600" />
														) : (
															<Square className="h-4 w-4 text-secondary-400" />
														)}
													</button>
												</th>
												<th scope="col" className={ALERT_TH}>
													<button
														type="button"
														onClick={() => handleSort("severity")}
														className="th-sort"
													>
														Severity
														{getSortIcon("severity")}
													</button>
												</th>
												<th scope="col" className={ALERT_TH}>
													<button
														type="button"
														onClick={() => handleSort("type")}
														className="th-sort"
													>
														Type
														{getSortIcon("type")}
													</button>
												</th>
												<th scope="col" className={`${ALERT_TH} w-full`}>
													Alert
												</th>
												<th scope="col" className={ALERT_TH}>
													Assigned to
												</th>
												<th scope="col" className={ALERT_TH}>
													Status
												</th>
												<th scope="col" className={ALERT_TH}>
													<button
														type="button"
														onClick={() => handleSort("created_at")}
														className="th-sort"
													>
														Age
														{getSortIcon("created_at")}
													</button>
												</th>
												<th scope="col" className={ALERT_TH}>
													<span className="sr-only">Actions</span>
												</th>
											</tr>
										</thead>
										{runs.map((run) => (
											<tbody
												key={run.key}
												className="bg-white dark:bg-secondary-900 divide-y divide-secondary-200 dark:divide-secondary-700"
											>
												{run.state && (
													<tr>
														<th
															scope="rowgroup"
															colSpan={ALERT_COLUMNS}
															className="px-3 sm:px-4 py-2 text-left text-sm font-medium bg-secondary-100 dark:bg-secondary-700 text-secondary-900 dark:text-white"
														>
															{HANDLING_GROUPS[run.state]}
														</th>
													</tr>
												)}
												{run.alerts.map((alert) => (
													<tr
														key={alert.id}
														className={
															selectedAlerts.has(alert.id)
																? "row-selected"
																: "row-hover"
														}
													>
														<td className={`${ALERT_TD} whitespace-nowrap`}>
															<button
																type="button"
																onClick={() =>
																	handleSelectAlert(
																		alert.id,
																		!selectedAlerts.has(alert.id),
																	)
																}
																aria-label={`Select alert ${alert.title}`}
																aria-pressed={selectedAlerts.has(alert.id)}
																className="flex items-center"
															>
																{selectedAlerts.has(alert.id) ? (
																	<CheckSquare className="h-4 w-4 text-primary-600" />
																) : (
																	<Square className="h-4 w-4 text-secondary-400" />
																)}
															</button>
														</td>
														<td
															className={`${ALERT_TD} whitespace-nowrap cursor-pointer`}
															onClick={() => handleRowClick(alert)}
														>
															<SeverityBadge severity={alert.severity} />
														</td>
														<td
															className={`${ALERT_TD} whitespace-nowrap cursor-pointer`}
															onClick={() => handleRowClick(alert)}
														>
															<TypeBadge type={alert.type} />
														</td>
														<td
															className={`${ALERT_TD} cursor-pointer min-w-[14rem] max-w-0`}
															onClick={() => handleRowClick(alert)}
														>
															<button
																type="button"
																onClick={(e) => {
																	e.stopPropagation();
																	handleRowClick(alert);
																}}
																aria-haspopup="dialog"
																className="block max-w-full text-left text-sm font-medium text-secondary-900 dark:text-white truncate rounded focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-primary-500"
															>
																{alert.title}
															</button>
															{alert.message && (
																<div
																	className="text-xs text-secondary-500 dark:text-secondary-300 truncate"
																	title={alert.message}
																>
																	{alert.message}
																</div>
															)}
														</td>
														<td className={`${ALERT_TD} whitespace-nowrap`}>
															{renderAssignControl(
																alert,
																"px-2 py-1 w-full min-w-[8rem] max-w-[12rem]",
															)}
														</td>
														<td
															className={`${ALERT_TD} whitespace-nowrap cursor-pointer`}
															onClick={() => handleRowClick(alert)}
														>
															<StatusBadge alert={alert} />
														</td>
														<td
															className={`${ALERT_TD} whitespace-nowrap text-sm text-secondary-500 dark:text-white cursor-pointer`}
															onClick={() => handleRowClick(alert)}
															title={
																alert.created_at
																	? formatDate(alert.created_at)
																	: undefined
															}
														>
															{alertAge(alert) || "-"}
														</td>
														<td
															className={`${ALERT_TD} whitespace-nowrap text-sm`}
														>
															{renderMenuButton(
																alert,
																"p-1 rounded-md hover:bg-secondary-100 dark:hover:bg-secondary-700",
															)}
														</td>
													</tr>
												))}
											</tbody>
										))}
									</table>
								</TableShell>
							</>
						)}

						{/* Pagination Controls */}
						{alerts.length > 0 && (
							<div className="flex items-center justify-between px-4 py-3 bg-white dark:bg-secondary-800 border-t border-secondary-200 dark:border-secondary-600 flex-wrap gap-3">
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
											{PAGE_SIZE_OPTIONS.map((size) => (
												<option key={size} value={size}>
													{size}
												</option>
											))}
										</select>
									</div>
									<span className="text-sm text-secondary-700 dark:text-white">
										{startIndex + 1}-{endIndex} of {totalAlerts}
									</span>
								</div>
								<div className="flex items-center gap-2">
									<button
										type="button"
										onClick={() => goToPage(currentPage - 1)}
										disabled={currentPage === 1}
										className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-600 disabled:opacity-50 disabled:cursor-not-allowed"
										aria-label="Previous page"
									>
										<ChevronLeft className="h-4 w-4" />
									</button>
									<span className="text-sm text-secondary-700 dark:text-white">
										Page {currentPage} of {totalPages}
									</span>
									<button
										type="button"
										onClick={() => goToPage(currentPage + 1)}
										disabled={currentPage >= totalPages}
										className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-600 disabled:opacity-50 disabled:cursor-not-allowed"
										aria-label="Next page"
									>
										<ChevronRight className="h-4 w-4" />
									</button>
								</div>
							</div>
						)}
					</div>

					{/* Fixed dropdown menu (rendered outside table to avoid clipping) */}
					{openActionMenu && (
						<>
							<div
								className="fixed inset-0 z-40"
								onClick={(e) => {
									e.stopPropagation();
									setOpenActionMenu(null);
								}}
							/>
							<div
								data-menu-id={openActionMenu}
								className="fixed z-50 w-48 bg-white dark:bg-secondary-800 rounded-md shadow-lg border border-secondary-200 dark:border-secondary-600 overflow-y-auto"
								style={{
									top: `${menuPosition.top}px`,
									right: `${menuPosition.right}px`,
									maxHeight: `${menuPosition.maxHeight}px`,
								}}
								onClick={(e) => e.stopPropagation()}
							>
								<div className="py-1">
									{alerts.find((a) => a.id === openActionMenu)
										?.assigned_to_user_id !== me?.id && (
										<button
											type="button"
											onClick={(e) => {
												e.stopPropagation();
												assignAlert(openActionMenu, me?.id);
												setOpenActionMenu(null);
											}}
											className="w-full text-left px-4 py-2 text-sm text-secondary-700 dark:text-white hover:bg-secondary-100 dark:hover:bg-secondary-700 flex items-center gap-2"
										>
											<UserCheck className="h-4 w-4" />
											Assign to me
										</button>
									)}
									{stepActions.length > 0 && (
										<>
											<div className="px-4 py-1 text-xs font-semibold text-secondary-400 dark:text-secondary-300">
												Workflow
											</div>
											{stepActions.map((action) => (
												<button
													key={action.name}
													type="button"
													onClick={(e) => {
														e.stopPropagation();
														handleAction(openActionMenu, action.name);
														setOpenActionMenu(null);
													}}
													className="w-full text-left px-4 py-2 text-sm text-secondary-700 dark:text-white hover:bg-secondary-100 dark:hover:bg-secondary-700"
												>
													{action.display_name}
												</button>
											))}
										</>
									)}
									{stepActions.length > 0 && resolutionActions.length > 0 && (
										<div className="border-t border-secondary-200 dark:border-secondary-600 my-1" />
									)}
									{resolutionActions.length > 0 && (
										<>
											<div className="px-4 py-1 text-xs font-semibold text-secondary-400 dark:text-secondary-300">
												Resolve
											</div>
											{resolutionActions.map((action) => (
												<button
													key={action.name}
													type="button"
													onClick={(e) => {
														e.stopPropagation();
														handleAction(openActionMenu, action.name);
														setOpenActionMenu(null);
													}}
													className="w-full text-left px-4 py-2 text-sm text-secondary-700 dark:text-white hover:bg-secondary-100 dark:hover:bg-secondary-700"
												>
													{action.display_name}
												</button>
											))}
										</>
									)}
								</div>
							</div>
						</>
					)}
				</>
			)}

			{/* Alert Settings Tab */}
			{activeTab === "alert-settings" && <AlertSettings />}

			{/* Destinations Tab */}
			{activeTab === "destinations" && (
				<NotificationPanel panel="destinations" />
			)}

			{/* Event Rules Tab */}
			{activeTab === "rules" && <NotificationPanel panel="routes" />}

			{/* Scheduled Reports Tab */}
			{activeTab === "reports" && <NotificationPanel panel="reports" />}

			{/* Delivery Log Tab */}
			{activeTab === "log" && <NotificationPanel panel="log" />}

			{openAlertId && (
				<AlertDrawer
					alertId={openAlertId}
					onClose={closeAlert}
					me={me}
					canListUsers={canListUsers}
					users={assignmentUsers}
					workflowActions={workflowActions}
					resolutionActions={resolutionActions}
					mutations={alertMutations}
				/>
			)}
		</div>
	);
};

export default Reporting;

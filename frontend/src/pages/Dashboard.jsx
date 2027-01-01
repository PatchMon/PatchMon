import { closestCenter, DndContext, DragOverlay } from "@dnd-kit/core";
import {
	arrayMove,
	rectSortingStrategy,
	SortableContext,
} from "@dnd-kit/sortable";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import confetti from "canvas-confetti";
import {
	ArcElement,
	BarElement,
	CategoryScale,
	Chart as ChartJS,
	Legend,
	LinearScale,
	LineElement,
	PointElement,
	Title,
	Tooltip,
} from "chart.js";
import {
	Activity,
	AlertTriangle,
	BarChart3,
	CheckCircle,
	Eye,
	EyeOff,
	Folder,
	GitBranch,
	Package,
	Power,
	RefreshCw,
	RotateCcw,
	Save,
	Server,
	Settings,
	Shield,
	Users,
	WifiOff,
	X,
} from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { Doughnut, Line, Pie } from "react-chartjs-2";
import { useNavigate } from "react-router-dom";
import AddHostWizard from "../components/AddHostWizard";
import {
	ALERTING_WIDGET_CARD_IDS,
	AlertResponderWorkload,
	AlertSeverityDoughnut,
	AlertStatusBoxes,
	AlertsByType,
	AlertVolumeTrend,
	DeliveryByDestination,
	RecentAlerts,
} from "../components/alerting/widgets";
import { decorateLineDatasets } from "../components/charts/chartGradients";
import FitChart from "../components/charts/FitChart";
import {
	ActiveBenchmarkScans,
	COMPLIANCE_WIDGET_CARD_IDS,
	ComplianceProfilesPie,
	FailuresBySeverityDoughnut,
	HostComplianceStatusBar,
	LastScanAgeBar,
	OpenSCAPDistributionDoughnut,
} from "../components/compliance/widgets";
import { chartGridColor } from "../components/compliance/widgets/chartOptions";
import { isCardPermitted } from "../components/dashboard/cardPermissions";
import FavouriteHosts from "../components/dashboard/FavouriteHosts";
import GettingStarted, {
	shouldShowGettingStarted,
} from "../components/dashboard/GettingStarted";
import InventoryCard from "../components/dashboard/InventoryCard";
import {
	cardsToSave,
	defaultCardOrder,
	mergeCards,
} from "../components/dashboard/mergeCards";
import NeedsAttention from "../components/dashboard/NeedsAttention";
import OsDistributionChart from "../components/dashboard/OsDistributionChart";
import OsDistributionPie from "../components/dashboard/OsDistributionPie";
import ServerStatusCard from "../components/dashboard/ServerStatusCard";
import SortableDashboardCard, {
	EDIT_CONTROL_BUTTON,
	EDIT_CONTROLS_POSITION,
	useEditModeSensors,
} from "../components/dashboard/SortableDashboardCard";
import FailedCard from "../components/FailedCard";
import CountUp from "../components/glass/CountUp";
import {
	FAVOURITE_HOSTS_KEY,
	useFavouriteHosts,
} from "../components/hosts/useFavouriteHosts";
import LoadError from "../components/LoadError";
import PageHeader, { HeaderIconButton } from "../components/layout/PageHeader";
import {
	PATCHING_WIDGET_CARD_IDS,
	PatchingActivePolicies,
	PatchingPendingApproval,
	PatchingRecentRuns,
	PatchRunOutcomesDoughnut,
	PatchRunStatusBoxes,
	PatchRunsByType,
} from "../components/patching/widgets";
import { ChartCardHeader } from "../components/ui/CardLinkIcon";
import StatPill, { statTone } from "../components/ui/StatPill";
import WidgetList from "../components/ui/WidgetList";
import { useAuth } from "../contexts/AuthContext";
import { useTheme } from "../contexts/ThemeContext";
import { useToast } from "../contexts/ToastContext";
import ClientNoHosts from "../ee/msp/client/ClientNoHosts";
import { isClientCard } from "../ee/msp/client/clientDashboard";
import { useClientMode } from "../ee/msp/useClientMode";
import { usePageRefresh } from "../hooks/usePageRefresh";
import {
	alertAssigneesQuery,
	alertsOverviewQuery,
	dashboardStatsQuery,
	hostCountsQuery,
	notReportingCount,
} from "../queries/pageQueries";
import {
	alertsAPI,
	dashboardAPI,
	dashboardPreferencesAPI,
	formatRelativeTime,
	settingsAPI,
} from "../utils/api";
import { complianceAPI } from "../utils/complianceApi";
import { cardName, groupCardsByType } from "../utils/dashboardGroups";
import { failedToLoad, failedUnknown, isUnknown } from "../utils/loadErrors";
import { patchingAPI } from "../utils/patchingApi";
import { invalidateHostScope } from "../utils/queryScopes";
import { securityUpdatesCoverage } from "../utils/securityCoverage";

// Register Chart.js components
ChartJS.register(
	ArcElement,
	Tooltip,
	Legend,
	CategoryScale,
	LinearScale,
	BarElement,
	LineElement,
	PointElement,
	Title,
);

// Hosts-page filter for the not-reporting card. The server-side `inactive`
// filter resolves to the same "active host, silent past 2x the update interval"
// set the card counts, so the count and the resulting list always agree. The
// update-status chart reaches the same list through the `filter` its segment
// carries, rather than through this constant.
const ERRORED_HOSTS_FILTER = "inactive";

const WIDGET_CARD_IDS = {
	compliance: COMPLIANCE_WIDGET_CARD_IDS,
	patching: PATCHING_WIDGET_CARD_IDS,
	alerting: ALERTING_WIDGET_CARD_IDS,
};

// Every monitoring query the dashboard renders. Card layout and preferences are
// deliberately absent: refreshing the data must not reshuffle a layout the user
// is part-way through editing.
const DASHBOARD_REFRESH_KEYS = [
	["dashboardStats"],
	["dashboardAttention"],
	["packageTrends"],
	["dashboardRecentUsers"],
	["dashboardRecentCollection"],
	["compliance-dashboard"],
	["patching-dashboard"],
	["alerts"],
	["alert-stats"],
	["hostCounts"],
	["serverHealth"],
	["serverStatus"],
	["license", "status"],
	FAVOURITE_HOSTS_KEY,
];

const STATS_CARDS = [
	"totalHosts",
	"hostsNotReporting",
	"hostsNeedingUpdates",
	"upToDateHosts",
	"totalOutdatedPackages",
	"securityUpdates",
	"hostsNeedingReboot",
	"totalHostGroups",
	"totalUsers",
	"totalRepos",
	"complianceStats",
	"quickStats",
];

const CHART_CARDS = [
	"osDistribution",
	"osDistributionBar",
	"osDistributionDoughnut",
	"updateStatus",
	"packagePriority",
	"recentUsers",
	"recentCollection",
	"packageTrends",
	"inventory",
	"serverStatus",
	...COMPLIANCE_WIDGET_CARD_IDS,
	...PATCHING_WIDGET_CARD_IDS,
	...ALERTING_WIDGET_CARD_IDS,
];

const getCardType = (cardId) => {
	if (STATS_CARDS.includes(cardId)) return "stats";
	if (CHART_CARDS.includes(cardId)) return "charts";
	return "fullwidth";
};

// Drag-to-resize handle on the right edge of a card in edit mode
const CARD_RESIZE_PIXELS_PER_COLUMN = 40;

const CardResizeHandle = ({ card_id, col_span, on_resize }) => {
	const [dragging, set_dragging] = useState(false);
	const [start_x, set_start_x] = useState(0);
	const [start_span, set_start_span] = useState(1);

	const handle_pointer_down = useCallback(
		(e) => {
			e.preventDefault();
			e.stopPropagation();
			set_dragging(true);
			set_start_x(e.clientX);
			set_start_span(Math.min(3, Math.max(1, Number(col_span ?? 1))));
		},
		[col_span],
	);

	useEffect(() => {
		if (!dragging) return;
		const handle_pointer_move = (e) => {
			const delta_x = e.clientX - start_x;
			const delta_cols = Math.round(delta_x / CARD_RESIZE_PIXELS_PER_COLUMN);
			const new_span = Math.min(3, Math.max(1, start_span + delta_cols));
			on_resize(card_id, new_span);
			set_start_span(new_span);
			set_start_x(e.clientX);
		};
		const handle_pointer_up = () => {
			set_dragging(false);
		};
		window.addEventListener("pointermove", handle_pointer_move);
		window.addEventListener("pointerup", handle_pointer_up);
		return () => {
			window.removeEventListener("pointermove", handle_pointer_move);
			window.removeEventListener("pointerup", handle_pointer_up);
		};
	}, [dragging, start_x, start_span, card_id, on_resize]);

	const span = Math.min(3, Math.max(1, Number(col_span ?? 1)));
	return (
		<div
			role="slider"
			aria-label="Card width in columns"
			aria-valuenow={span}
			aria-valuemin={1}
			aria-valuemax={3}
			tabIndex={0}
			onPointerDown={handle_pointer_down}
			className={`absolute right-0 top-0 bottom-0 w-2 cursor-col-resize z-20 flex items-center justify-center group ${
				dragging ? "bg-primary-400" : ""
			}`}
		>
			<div
				className={`h-12 w-0.5 rounded-full transition-opacity ${
					dragging
						? "bg-primary-600"
						: "bg-secondary-400 group-hover:bg-primary-500"
				}`}
			/>
		</div>
	);
};

const UPDATE_STATUS_COLOURS = {
	upToDate: "#10B981",
	needsUpdates: "#F59E0B",
	inactive: "#EF4444",
	awaitingData: "#6B7280",
};

const decoratePackageTrends = (d) =>
	d?.chartData
		? {
				...d,
				chartData: {
					...d.chartData,
					datasets: decorateLineDatasets(d.chartData.datasets),
				},
			}
		: d;
const Dashboard = ({ onEditModeChange }) => {
	const [dashboard_edit_mode, set_dashboard_edit_mode] = useState(false);
	useEffect(() => {
		onEditModeChange?.(dashboard_edit_mode);
		return () => onEditModeChange?.(false);
	}, [dashboard_edit_mode, onEditModeChange]);
	const [edit_mode_order, set_edit_mode_order] = useState(null);
	const [edit_mode_layout, set_edit_mode_layout] = useState(null);
	const [cardPreferences, setCardPreferences] = useState([]);
	const [packageTrendsPeriod, setPackageTrendsPeriod] = useState("1"); // days
	const [packageTrendsHost, setPackageTrendsHost] = useState("all"); // host filter
	const [systemStatsJobId, setSystemStatsJobId] = useState(null); // Track job ID for system statistics
	const [isTriggeringJob, setIsTriggeringJob] = useState(false);
	const [isMobile, setIsMobile] = useState(window.innerWidth < 640);
	const [active_drag_id, set_active_drag_id] = useState(null);
	const [over_id, set_over_id] = useState(null);
	const [active_drag_rect, set_active_drag_rect] = useState(null);
	const navigate = useNavigate();
	const query_client = useQueryClient();
	const toast = useToast();
	const { isDark, isGlass } = useTheme();
	const { permissions, canManageHosts, canManagePolicies } = useAuth();
	const [showAddHost, setShowAddHost] = useState(false);
	const clientMode = useClientMode();
	const cardPermitted = (cardId) =>
		(!clientMode || isClientCard(cardId)) &&
		isCardPermitted(cardId, permissions, WIDGET_CARD_IDS);

	// First-time setup celebration
	useEffect(() => {
		if (localStorage.getItem("patchmon_first_time_complete") === "1") {
			localStorage.removeItem("patchmon_first_time_complete");
			confetti({
				particleCount: 100,
				spread: 70,
				origin: { y: 0.6 },
			});
			toast.success("Welcome to PatchMon!");
		}
	}, [toast]);

	// Navigation handlers
	const handleTotalHostsClick = () => {
		navigate("/hosts", { replace: true });
	};

	const handleHostsNeedingUpdatesClick = () => {
		navigate("/hosts?filter=needsUpdates");
	};

	const handleOutdatedPackagesClick = () => {
		navigate("/packages?filter=outdated");
	};

	const handleSecurityUpdatesClick = () => {
		navigate("/packages?filter=security");
	};

	const handleErroredHostsClick = () => {
		navigate(`/hosts?filter=${ERRORED_HOSTS_FILTER}`);
	};

	const handleOfflineHostsClick = () => {
		// "Offline" was a conflated label in the legacy UI; the new vocabulary
		// is "stale" (overdue + WS down). The Hosts page also legacy-redirects
		// `?filter=offline` to `?filter=stale` for any old bookmarks.
		navigate("/hosts?filter=stale");
	};

	// New navigation handlers for top cards
	const handleUsersClick = () => {
		navigate("/settings/users");
	};

	const handleHostGroupsClick = () => {
		navigate("/settings/host-groups");
	};

	const handleRepositoriesClick = () => {
		navigate("/repositories");
	};

	const handleComplianceClick = () => {
		navigate("/compliance");
	};

	const handleNeedsRebootClick = () => {
		// Navigate to hosts with reboot filter, clearing any other filters
		const newSearchParams = new URLSearchParams();
		newSearchParams.set("reboot", "true");
		navigate(`/hosts?${newSearchParams.toString()}`);
	};

	const handleUpToDateClick = () => {
		// Navigate to hosts with upToDate filter, clearing any other filters
		const newSearchParams = new URLSearchParams();
		newSearchParams.set("filter", "upToDate");
		navigate(`/hosts?${newSearchParams.toString()}`);
	};

	const handleUpdateStatusClick = () => {
		navigate("/hosts?filter=needsUpdates", { replace: true });
	};

	const handleUpdateStatusChartClick = (_, elements) => {
		if (elements.length > 0 && stats?.charts?.updateStatusDistribution) {
			const elementIndex = elements[0].index;
			const statusItem = stats.charts.updateStatusDistribution[elementIndex];

			// The segment carries the filter it links to. Deriving it from the
			// display label instead breaks silently the moment a segment is
			// renamed: no branch matches, no filter is applied, and the click
			// lands on an unfiltered host list that looks like it worked.
			if (statusItem?.filter) {
				navigate(`/hosts?filter=${statusItem.filter}`, { replace: true });
			}
		}
	};

	const handlePackagePriorityChartClick = (_, elements) => {
		if (elements.length > 0 && stats?.charts?.packageUpdateDistribution) {
			const elementIndex = elements[0].index;
			const priorityItem = stats.charts.packageUpdateDistribution[elementIndex];
			if (!priorityItem?.name) return;

			const priorityName = priorityItem.name;
			// Map priority names to filter parameters
			if (priorityName.toLowerCase().includes("security")) {
				navigate("/packages?filter=security", { replace: true });
			} else if (priorityName.toLowerCase().includes("regular")) {
				navigate("/packages?filter=regular", { replace: true });
			}
		}
	};

	// Helper function to format the update interval threshold
	// The server serialises this as update_interval, not updateInterval.
	const formatUpdateIntervalThreshold = () => {
		if (!settings?.update_interval) return "24 hours";

		const intervalMinutes = settings.update_interval;
		const thresholdMinutes = intervalMinutes * 2; // 2x the update interval

		if (thresholdMinutes < 60) {
			return `${thresholdMinutes} minutes`;
		} else if (thresholdMinutes < 1440) {
			const hours = Math.floor(thresholdMinutes / 60);
			const minutes = thresholdMinutes % 60;
			if (minutes === 0) {
				return `${hours} hour${hours > 1 ? "s" : ""}`;
			}
			return `${hours}h ${minutes}m`;
		} else {
			const days = Math.floor(thresholdMinutes / 1440);
			const hours = Math.floor((thresholdMinutes % 1440) / 60);
			if (hours === 0) {
				return `${days} day${days > 1 ? "s" : ""}`;
			}
			return `${days}d ${hours}h`;
		}
	};

	const statsQuery = useQuery(dashboardStatsQuery);
	const { data: stats, isLoading } = statsQuery;

	// The header button refreshes the whole screen, not just this query.
	const { refresh: refreshDashboard, isRefreshing } = usePageRefresh(
		DASHBOARD_REFRESH_KEYS,
	);

	// Package trends data query
	const trendsQuery = useQuery({
		queryKey: ["packageTrends", packageTrendsPeriod, packageTrendsHost],
		queryFn: ({ queryKey }) => {
			const [, period, host] = queryKey;
			const params = { days: period };
			if (host && host !== "all") {
				params.hostId = host;
			}
			return dashboardAPI.getPackageTrends(params).then((res) => res.data);
		},
		select: decoratePackageTrends,
		// Deliberately above the 60s default. This aggregates up to a year of
		// system_statistics with no server-side cache, and the series is
		// day-granular, so refetching it on every remount past a minute costs a
		// lot and can change nothing. The Refresh button still forces it.
		staleTime: 5 * 60 * 1000,
		enabled: cardPermitted("packageTrends"),
	});

	const {
		data: packageTrendsData,
		isLoading: packageTrendsLoading,
		refetch: refetchPackageTrends,
		isFetching: packageTrendsFetching,
	} = trendsQuery;

	const trendsHost = packageTrendsData?.hosts?.find(
		(h) => h.id === packageTrendsHost,
	);
	const packageTrendsHostName = trendsHost
		? trendsHost.friendly_name || trendsHost.hostname
		: undefined;

	// Fetch user's dashboard preferences (must be fetched before recentUsers query)
	const preferencesQuery = useQuery({
		queryKey: ["dashboardPreferences"],
		queryFn: () => dashboardPreferencesAPI.get().then((res) => res.data),
		staleTime: 5 * 60 * 1000, // Consider data fresh for 5 minutes
	});

	const preferences = preferencesQuery.data;

	// Fetch recent users (permission protected server-side)
	// Only fetch if user has permission AND the card is enabled in user's preferences
	const hasViewUsersPermission = permissions?.can_view_users === true;
	const isRecentUsersCardEnabled = cardPreferences.some(
		(card) => card.cardId === "recentUsers" && card.enabled,
	);
	const recentUsersQuery = useQuery({
		queryKey: ["dashboardRecentUsers"],
		queryFn: () => dashboardAPI.getRecentUsers().then((res) => res.data),
		staleTime: 60 * 1000,
		enabled:
			hasViewUsersPermission &&
			isRecentUsersCardEnabled &&
			preferences !== undefined, // Only fetch if user has permission, card is enabled, and preferences are loaded
	});

	const recentUsers = recentUsersQuery.data;

	const hostCountsResult = useQuery({
		...hostCountsQuery,
		enabled:
			cardPermitted("hostsNotReporting") &&
			(dashboard_edit_mode ||
				cardPreferences.some(
					(c) => c.cardId === "hostsNotReporting" && c.enabled,
				)),
	});
	const notReporting = notReportingCount(hostCountsResult.data);

	// Fetch recent collection (permission protected server-side)
	const recentCollectionQuery = useQuery({
		queryKey: ["dashboardRecentCollection"],
		queryFn: () => dashboardAPI.getRecentCollection().then((res) => res.data),
		staleTime: 60 * 1000,
		enabled: cardPermitted("recentCollection"),
	});

	const recentCollection = recentCollectionQuery.data;

	const is_any_compliance_card_enabled =
		cardPreferences.some(
			(c) => COMPLIANCE_WIDGET_CARD_IDS.includes(c.cardId) && c.enabled,
		) ||
		cardPreferences.some((c) => c.cardId === "complianceStats" && c.enabled);
	const complianceQuery = useQuery({
		queryKey: ["compliance-dashboard"],
		queryFn: () => complianceAPI.getDashboard().then((res) => res.data),
		staleTime: 60 * 1000,
		enabled: cardPermitted("complianceStats") && is_any_compliance_card_enabled,
	});

	const compliance_dashboard = complianceQuery.data;

	// Fetch patching dashboard only when at least one patching card is enabled
	const is_any_patching_card_enabled = cardPreferences.some(
		(c) => PATCHING_WIDGET_CARD_IDS.includes(c.cardId) && c.enabled,
	);
	const patchingQuery = useQuery({
		queryKey: ["patching-dashboard"],
		queryFn: () => patchingAPI.getDashboard(),
		staleTime: 30 * 1000,
		refetchInterval: 30 * 1000,
		enabled: cardPermitted("patchingRunStatus") && is_any_patching_card_enabled,
	});

	const patching_dashboard = patchingQuery.data;

	// Fetch alerting data only when at least one alerting card is enabled
	const is_any_alerting_card_enabled =
		cardPermitted("alertStatusBoxes") &&
		cardPreferences.some(
			(c) => ALERTING_WIDGET_CARD_IDS.includes(c.cardId) && c.enabled,
		);
	const alertOverviewQuery = useQuery({
		...alertsOverviewQuery,
		staleTime: 30 * 1000,
		enabled: is_any_alerting_card_enabled,
	});
	const alerting_overview = alertOverviewQuery.data;
	const alertStatsQuery = useQuery({
		queryKey: ["alert-stats"],
		queryFn: async () => {
			const response = await alertsAPI.getAlertStats();
			return response.data.data || {};
		},
		staleTime: 30 * 1000,
		refetchInterval: 30 * 1000,
		enabled: is_any_alerting_card_enabled,
	});
	const alerting_stats = alertStatsQuery.data;
	const { data: alerting_users } = useQuery({
		...alertAssigneesQuery,
		enabled:
			is_any_alerting_card_enabled && permissions?.can_view_users === true,
	});

	// Fetch settings to get the agent update interval
	const { data: settings } = useQuery({
		queryKey: ["settings"],
		queryFn: () => settingsAPI.get().then((res) => res.data),
		enabled: permissions?.can_manage_settings === true,
	});

	// Fetch default card configuration
	const defaultCardsQuery = useQuery({
		queryKey: ["dashboardDefaultCards"],
		queryFn: () =>
			dashboardPreferencesAPI.getDefaults().then((res) => res.data),
	});

	const defaultCards = defaultCardsQuery.data;

	// Fetch dashboard row layout (column counts per row type)
	const layoutQuery = useQuery({
		queryKey: ["dashboardLayout"],
		queryFn: () => dashboardPreferencesAPI.getLayout().then((res) => res.data),
		staleTime: 5 * 60 * 1000,
	});
	const dashboard_layout = layoutQuery.data;
	const savedCardsKnown = !isUnknown(
		preferencesQuery,
		defaultCardsQuery,
		layoutQuery,
	);

	// Update dashboard preferences (used by edit-mode save; state reset is in handle_edit_mode_save)
	const update_preferences_mutation = useMutation({
		mutationFn: (preferences) => dashboardPreferencesAPI.update(preferences),
		onSuccess: (response) => {
			query_client.setQueryData(
				["dashboardPreferences"],
				response.data.preferences,
			);
		},
		onError: (err) => {
			console.error("Failed to update dashboard preferences:", err);
		},
	});

	// Update dashboard layout (used by edit-mode save and list modal)
	const update_layout_mutation = useMutation({
		mutationFn: (layout) =>
			dashboardPreferencesAPI.updateLayout({
				stats_columns: Number(layout.stats_columns),
				charts_columns: Number(layout.charts_columns),
			}),
		onSuccess: (response) => {
			query_client.setQueryData(["dashboardLayout"], {
				stats_columns: response.data.stats_columns,
				charts_columns: response.data.charts_columns,
			});
		},
		onError: (err) => {
			console.error("Failed to update dashboard layout:", err);
		},
	});

	const { favourites } = useFavouriteHosts();
	const hasFavourites = favourites.length > 0;
	const had_favourites_ref = useRef(false);
	const savedCardsPending = preferencesQuery.isPending;

	useEffect(() => {
		if (!defaultCards || savedCardsPending) return;
		setCardPreferences(
			mergeCards(defaultCards, preferences, {
				hasFavourites,
				typeOf: getCardType,
			}),
		);
	}, [preferences, savedCardsPending, defaultCards, hasFavourites]);

	// Clear edit-mode order when exiting dashboard edit mode (e.g. after cancel)
	useEffect(() => {
		if (!dashboard_edit_mode && edit_mode_order) {
			set_edit_mode_order(null);
		}
	}, [dashboard_edit_mode, edit_mode_order]);

	// DnD sensors for edit mode
	const edit_mode_sensors = useEditModeSensors();

	const handle_edit_mode_drag_end = useCallback((event) => {
		set_active_drag_id(null);
		set_over_id(null);
		set_active_drag_rect(null);
		const { active, over } = event;
		if (!over || active.id === over.id) return;
		set_edit_mode_order((prev) => {
			if (!prev) return prev;
			const enabled = prev
				.filter((c) => c.enabled)
				.sort((a, b) => a.order - b.order);
			const old_index = enabled.findIndex((c) => c.cardId === active.id);
			const new_index = enabled.findIndex((c) => c.cardId === over.id);
			if (old_index === -1 || new_index === -1) return prev;
			const new_enabled = arrayMove(enabled, old_index, new_index);
			const disabled = prev
				.filter((c) => !c.enabled)
				.sort((a, b) => a.order - b.order);
			return [
				...new_enabled.map((c, i) => ({ ...c, order: i })),
				...disabled.map((c, i) => ({
					...c,
					order: new_enabled.length + i,
				})),
			];
		});
	}, []);

	const handle_edit_mode_save = useCallback(async () => {
		if (!edit_mode_order) return;
		const next = cardsToSave(
			edit_mode_order,
			preferences,
			had_favourites_ref.current,
		);
		const layout_changed =
			edit_mode_layout &&
			(dashboard_layout?.stats_columns !== edit_mode_layout.stats_columns ||
				dashboard_layout?.charts_columns !== edit_mode_layout.charts_columns);
		const pending = [];
		pending.push(update_preferences_mutation.mutateAsync(next));
		if (layout_changed) {
			pending.push(
				update_layout_mutation.mutateAsync({
					stats_columns: edit_mode_layout.stats_columns,
					charts_columns: edit_mode_layout.charts_columns,
				}),
			);
		}
		try {
			await Promise.all(pending);
			set_dashboard_edit_mode(false);
			set_edit_mode_order(null);
			set_edit_mode_layout(null);
		} catch (_e) {
			// Errors logged in mutations
		}
	}, [
		edit_mode_order,
		edit_mode_layout,
		dashboard_layout,
		preferences,
		update_preferences_mutation,
		update_layout_mutation,
	]);

	const handle_edit_mode_cancel = useCallback(() => {
		set_dashboard_edit_mode(false);
		set_edit_mode_order(null);
		set_edit_mode_layout(null);
	}, []);

	// Reset edit-mode state to the curated defaults from the server
	const handle_edit_mode_reset = useCallback(() => {
		if (!defaultCards) return;
		set_edit_mode_order(
			defaultCardOrder(defaultCards).map((c) => ({
				cardId: c.cardId,
				enabled: c.enabled,
				order: c.order,
				col_span: c.col_span,
			})),
		);
		set_edit_mode_layout({ stats_columns: 6, charts_columns: 4 });
	}, [defaultCards]);

	// Enter rearrange-cards (edit) mode: used by settings icon and openDashboardSettings event
	const handle_enter_edit_mode = useCallback(() => {
		if (!savedCardsKnown) return;
		had_favourites_ref.current = hasFavourites;
		set_edit_mode_order(
			cardPreferences.map((c) => ({
				cardId: c.cardId,
				enabled: c.enabled,
				order: c.order,
				col_span: c.col_span ?? 1,
			})),
		);
		set_edit_mode_layout({
			stats_columns: dashboard_layout?.stats_columns ?? 6,
			charts_columns: dashboard_layout?.charts_columns ?? 4,
		});
		set_dashboard_edit_mode(true);
	}, [cardPreferences, dashboard_layout, savedCardsKnown, hasFavourites]);

	// Listen for custom event from Layout component (e.g. header settings icon)
	useEffect(() => {
		window.addEventListener("openDashboardSettings", handle_enter_edit_mode);
		return () => {
			window.removeEventListener(
				"openDashboardSettings",
				handle_enter_edit_mode,
			);
		};
	}, [handle_enter_edit_mode]);

	// Track window size for responsive chart options
	useEffect(() => {
		const handleResize = () => {
			setIsMobile(window.innerWidth < 640);
		};
		window.addEventListener("resize", handleResize);
		return () => window.removeEventListener("resize", handleResize);
	}, []);

	// Helper function to check if a card should be displayed
	// Also checks permissions to ensure users can't see cards they don't have access to
	const isCardEnabled = (cardId) => {
		if (!cardPermitted(cardId)) return false;
		const card = cardPreferences.find((c) => c.cardId === cardId);
		if (!card) return true; // Default to enabled if not found
		return card.enabled;
	};

	const GRID_COLS_CLASS = {
		2: "lg:grid-cols-2",
		3: "lg:grid-cols-3",
		4: "lg:grid-cols-4",
		5: "md:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4 2xl:grid-cols-5",
	};

	const STATS_GRID_COLS = {
		2: "grid-cols-2",
		3: "grid-cols-2 md:grid-cols-3",
		4: "grid-cols-2 md:grid-cols-3 lg:grid-cols-4",
		5: "grid-cols-2 md:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5",
		6: "grid-cols-2 md:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5 2xl:grid-cols-6",
	};
	// Fixed row heights so card heights match between edit mode and normal view (no dynamic jump when reordering)
	const CHARTS_ROW_HEIGHT = "grid-auto-rows-[320px]";
	const FULLWIDTH_ROW_HEIGHT = "grid-auto-rows-[300px]";

	const isSixPillRow = (cards) => {
		const pills = cards.filter((card) => card.enabled !== false);
		return (
			pills.some((card) => card.cardId === "hostsNotReporting") &&
			pills.reduce(
				(count, card) => count + (card.cardId === "quickStats" ? 4 : 1),
				0,
			) === 6
		);
	};

	const SIX_PILLS_GRID =
		"grid-cols-2 md:grid-cols-3 lg:grid-cols-4 xl:grid-cols-6";

	// Helper: get grid class for a group type given a layout object (used for edit mode and normal view)
	const getGroupClassNameForLayout = (cardType, layout, cards) => {
		const stats_cols = layout?.stats_columns ?? 6;
		const charts_cols = layout?.charts_columns ?? 4;
		const charts_lg = GRID_COLS_CLASS[charts_cols] ?? "lg:grid-cols-4";
		switch (cardType) {
			case "stats":
				if (stats_cols === 6 && isSixPillRow(cards))
					return `grid ${SIX_PILLS_GRID} gap-2 sm:gap-3 xl:gap-2 2xl:gap-3`;
				return `grid ${STATS_GRID_COLS[stats_cols] ?? STATS_GRID_COLS[6]} gap-2 sm:gap-3`;
			case "charts":
				return `grid grid-cols-1 ${charts_lg} gap-4 sm:gap-6 ${CHARTS_ROW_HEIGHT}`;
			case "widecharts":
				return `grid grid-cols-1 ${charts_lg} gap-4 sm:gap-6 ${CHARTS_ROW_HEIGHT}`;
			case "fullwidth":
				return `grid grid-cols-1 gap-6 ${FULLWIDTH_ROW_HEIGHT}`;
			default:
				return `grid grid-cols-1 gap-6 ${FULLWIDTH_ROW_HEIGHT}`;
		}
	};

	// Helper function to get CSS class for card group (uses saved layout when present)
	const getGroupClassName = (group) =>
		getGroupClassNameForLayout(group.type, dashboard_layout, group.cards);

	// Column span class per card (1–3 columns)
	const COL_SPAN_CLASS = {
		1: "",
		2: "lg:col-span-2",
		3: "lg:col-span-3",
	};
	const get_card_col_span_class = (card) => {
		const span =
			card?.col_span != null
				? Math.min(3, Math.max(1, Number(card.col_span)))
				: 1;
		return COL_SPAN_CLASS[span] ?? "";
	};

	const securityCoverage = securityUpdatesCoverage(stats);

	// Helper function to render a card by ID
	const cardQueries = {
		...Object.fromEntries(
			COMPLIANCE_WIDGET_CARD_IDS.map((id) => [id, [complianceQuery]]),
		),
		complianceActiveBenchmarkScans: [],
		...Object.fromEntries(
			PATCHING_WIDGET_CARD_IDS.map((id) => [id, [patchingQuery]]),
		),
		...Object.fromEntries(
			ALERTING_WIDGET_CARD_IDS.map((id) => [id, [alertOverviewQuery]]),
		),
		alertStatusBoxes: [alertStatsQuery, alertOverviewQuery],
		alertSeverityDoughnut: [alertStatsQuery],
		deliveryByDestination: [],
		recentUsers: [recentUsersQuery],
		recentCollection: [recentCollectionQuery],
	};

	const renderCard = (cardId) => {
		const queries = cardQueries[cardId] ?? [];
		if (failedUnknown(...queries)) {
			return <FailedCard title={cardName(cardId)} query={queries} />;
		}
		switch (cardId) {
			case "hostsNeedingReboot":
				return (
					<StatPill
						icon={Power}
						iconClass={statTone(stats.cards.hostsNeedingReboot > 0).iconClass}
						label="Needs Reboots"
						short="Reboots"
						value={<CountUp value={stats.cards.hostsNeedingReboot} />}
						onClick={handleNeedsRebootClick}
					/>
				);
			case "totalHosts":
				return (
					<StatPill
						icon={Server}
						iconClass={statTone(false).iconClass}
						label="Total Hosts"
						short="Hosts"
						value={<CountUp value={stats.cards.totalHosts} />}
						onClick={handleTotalHostsClick}
					/>
				);

			case "hostsNotReporting":
				return (
					<StatPill
						icon={WifiOff}
						{...statTone(
							notReporting > 0,
							hostCountsResult.data?.down > 0 ? "danger" : "warning",
						)}
						label="Not Reporting"
						short="No report"
						value={<CountUp value={notReporting ?? "-"} />}
						onClick={handleErroredHostsClick}
					/>
				);

			case "favouriteHosts":
				return <FavouriteHosts />;

			case "inventory":
				return <InventoryCard distribution={stats.charts.osDistribution} />;

			case "serverStatus":
				return <ServerStatusCard />;

			case "hostsNeedingUpdates":
				return (
					<StatPill
						icon={AlertTriangle}
						iconClass={statTone(stats.cards.hostsNeedingUpdates > 0).iconClass}
						label="Needs Updating"
						short="Updates"
						value={<CountUp value={stats.cards.hostsNeedingUpdates} />}
						onClick={handleHostsNeedingUpdatesClick}
					/>
				);

			case "upToDateHosts":
				return (
					<StatPill
						icon={CheckCircle}
						iconClass={statTone(false).iconClass}
						label="Up to date"
						value={<CountUp value={stats.cards.upToDateHosts} />}
						onClick={handleUpToDateClick}
					/>
				);

			case "totalOutdatedPackages":
				return (
					<StatPill
						icon={Package}
						iconClass={
							statTone(stats.cards.totalOutdatedPackages > 0).iconClass
						}
						label="Outdated Packages"
						short="Outdated"
						value={<CountUp value={stats.cards.totalOutdatedPackages} />}
						onClick={handleOutdatedPackagesClick}
					/>
				);

			case "securityUpdates":
				return (
					<StatPill
						icon={Shield}
						iconClass={
							statTone(stats.cards.securityUpdates > 0, "danger").iconClass
						}
						label="Security Updates"
						short="Security"
						value={<CountUp value={stats.cards.securityUpdates} />}
						suffix={securityCoverage?.suffix}
						title={securityCoverage?.sentence}
						keepSuffix
						onClick={handleSecurityUpdatesClick}
					/>
				);

			case "totalHostGroups":
				return (
					<StatPill
						icon={Folder}
						iconClass={statTone(false).iconClass}
						label="Host Groups"
						short="Groups"
						value={<CountUp value={stats.cards.totalHostGroups} />}
						onClick={handleHostGroupsClick}
					/>
				);

			case "totalUsers":
				return (
					<StatPill
						icon={Users}
						iconClass={statTone(false).iconClass}
						label="Users"
						value={<CountUp value={stats.cards.totalUsers} />}
						onClick={handleUsersClick}
					/>
				);

			case "totalRepos":
				return (
					<StatPill
						icon={GitBranch}
						iconClass={statTone(false).iconClass}
						label="Repositories"
						short="Repos"
						value={<CountUp value={stats.cards.totalRepos} />}
						onClick={handleRepositoriesClick}
					/>
				);

			case "complianceStats": {
				const compliance_compliant =
					compliance_dashboard?.summary?.hosts_compliant ?? 0;
				const compliance_total =
					compliance_dashboard?.summary?.hosts_with_compliance_enabled ?? 0;
				return (
					<StatPill
						icon={Shield}
						iconClass={
							statTone(compliance_compliant < compliance_total).iconClass
						}
						label="Compliance"
						short="Compliant"
						value={
							<CountUp
								value={
									failedUnknown(complianceQuery)
										? "-"
										: `${compliance_compliant}/${compliance_total}`
								}
							/>
						}
						suffix={compliance_total === 1 ? "host" : "hosts"}
						onClick={handleComplianceClick}
					/>
				);
			}

			case "erroredHosts":
				return (
					<button
						type="button"
						className={`border rounded-lg p-4 cursor-pointer hover:shadow-card-hover dark:hover:shadow-card-hover-dark transition-shadow duration-200 w-full text-left ${
							stats.cards.erroredHosts > 0
								? "bg-danger-50 border-danger-200"
								: "bg-success-50 border-success-200"
						}`}
						onClick={handleErroredHostsClick}
						onKeyDown={(e) => {
							if (e.key === "Enter" || e.key === " ") {
								e.preventDefault();
								handleErroredHostsClick();
							}
						}}
					>
						<div className="flex">
							<AlertTriangle
								className={`h-5 w-5 ${
									stats.cards.erroredHosts > 0
										? "text-danger-400"
										: "text-success-400"
								}`}
							/>
							<div className="ml-3">
								{stats.cards.erroredHosts > 0 ? (
									<>
										<h3 className="text-sm font-medium text-danger-800">
											{stats.cards.erroredHosts} host
											{stats.cards.erroredHosts > 1 ? "s" : ""} haven't reported
											in {formatUpdateIntervalThreshold()}+
										</h3>
										<p className="text-sm text-danger-700 mt-1">
											These hosts may be offline or experiencing connectivity
											issues.
										</p>
									</>
								) : (
									<>
										<h3 className="text-sm font-medium text-success-800">
											All hosts are reporting normally
										</h3>
										<p className="text-sm text-success-700 mt-1">
											No hosts have failed to report in the last{" "}
											{formatUpdateIntervalThreshold()}.
										</p>
									</>
								)}
							</div>
						</div>
					</button>
				);

			case "offlineHosts":
				return (
					<button
						type="button"
						className={`border rounded-lg p-4 cursor-pointer hover:shadow-card-hover dark:hover:shadow-card-hover-dark transition-shadow duration-200 w-full text-left ${
							stats.cards.offlineHosts > 0
								? "bg-warning-50 border-warning-200"
								: "bg-success-50 border-success-200"
						}`}
						onClick={handleOfflineHostsClick}
						onKeyDown={(e) => {
							if (e.key === "Enter" || e.key === " ") {
								e.preventDefault();
								handleOfflineHostsClick();
							}
						}}
					>
						<div className="flex">
							<WifiOff
								className={`h-5 w-5 ${
									stats.cards.offlineHosts > 0
										? "text-warning-400"
										: "text-success-400"
								}`}
							/>
							<div className="ml-3">
								{stats.cards.offlineHosts > 0 ? (
									<>
										<h3 className="text-sm font-medium text-warning-800">
											{stats.cards.offlineHosts} stale host
											{stats.cards.offlineHosts > 1 ? "s" : ""}
										</h3>
										<p className="text-sm text-warning-700 mt-1">
											These hosts haven't reported in over{" "}
											{formatUpdateIntervalThreshold()}.
										</p>
									</>
								) : (
									<>
										<h3 className="text-sm font-medium text-success-800">
											All hosts are reporting
										</h3>
										<p className="text-sm text-success-700 mt-1">
											No hosts are stale.
										</p>
									</>
								)}
							</div>
						</div>
					</button>
				);

			case "osDistribution":
				return (
					<OsDistributionPie
						distribution={stats.charts.osDistribution}
						chart={Pie}
						options={chartOptions}
					/>
				);

			case "osDistributionDoughnut":
				return (
					<OsDistributionPie
						distribution={stats.charts.osDistribution}
						chart={Doughnut}
						options={doughnutChartOptions}
					/>
				);

			case "osDistributionBar":
				return (
					<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
						<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-4 flex-shrink-0">
							OS Distribution
						</h3>
						<div className="flex-1 min-h-0">
							<OsDistributionChart distribution={stats.charts.osDistribution} />
						</div>
					</div>
				);

			case "updateStatus":
				return (
					<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
						<ChartCardHeader
							title="Update Status"
							link={{
								onClick: handleUpdateStatusClick,
								label: "View hosts needing updates",
							}}
						/>
						<div className="relative w-full flex-1 min-h-[12rem]">
							<div className="absolute inset-0">
								<FitChart
									chart={Pie}
									data={updateStatusChartData}
									options={updateStatusChartOptions}
									className="w-full h-full"
								/>
							</div>
						</div>
					</div>
				);

			case "packagePriority":
				return (
					<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
						<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-4 flex-shrink-0">
							Outdated Packages by Priority
						</h3>
						<div className="relative w-full flex-1 min-h-[12rem]">
							<div className="absolute inset-0">
								<FitChart
									chart={Pie}
									data={packagePriorityChartData}
									options={packagePriorityChartOptions}
									className="w-full h-full"
								/>
							</div>
						</div>
					</div>
				);

			case "complianceHostStatus":
				return compliance_dashboard ? (
					<HostComplianceStatusBar data={compliance_dashboard} />
				) : (
					<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
						<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-4">
							Host Compliance Status
						</h3>
						<div className="h-64 flex items-center justify-center flex-1 min-h-0">
							<RefreshCw className="h-6 w-6 animate-spin text-secondary-400" />
						</div>
					</div>
				);

			case "complianceOpenSCAPDistribution":
				return compliance_dashboard ? (
					<OpenSCAPDistributionDoughnut data={compliance_dashboard} />
				) : (
					<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
						<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-4">
							OpenSCAP Benchmark Distribution
						</h3>
						<div className="h-64 flex items-center justify-center flex-1 min-h-0">
							<RefreshCw className="h-6 w-6 animate-spin text-secondary-400" />
						</div>
					</div>
				);

			case "complianceFailuresBySeverity":
				return compliance_dashboard ? (
					<FailuresBySeverityDoughnut data={compliance_dashboard} />
				) : (
					<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
						<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-4">
							Failures by Severity
						</h3>
						<div className="h-64 flex items-center justify-center flex-1 min-h-0">
							<RefreshCw className="h-6 w-6 animate-spin text-secondary-400" />
						</div>
					</div>
				);

			case "complianceProfilesInUse":
				return compliance_dashboard ? (
					<ComplianceProfilesPie data={compliance_dashboard} />
				) : (
					<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
						<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-4">
							Compliance Profiles in Use
						</h3>
						<div className="h-64 flex items-center justify-center flex-1 min-h-0">
							<RefreshCw className="h-6 w-6 animate-spin text-secondary-400" />
						</div>
					</div>
				);

			case "complianceLastScanAge":
				return compliance_dashboard ? (
					<LastScanAgeBar data={compliance_dashboard} />
				) : (
					<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
						<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-4">
							Last Scan Age
						</h3>
						<div className="h-64 flex items-center justify-center flex-1 min-h-0">
							<RefreshCw className="h-6 w-6 animate-spin text-secondary-400" />
						</div>
					</div>
				);

			case "complianceActiveBenchmarkScans":
				return <ActiveBenchmarkScans />;

			case "patchingRunStatus":
				return <PatchRunStatusBoxes data={patching_dashboard} />;

			case "patchingRunOutcomesDoughnut":
				return <PatchRunOutcomesDoughnut data={patching_dashboard} />;

			case "patchingPendingApproval":
				return <PatchingPendingApproval data={patching_dashboard} />;

			case "patchingRunsByType":
				return <PatchRunsByType data={patching_dashboard} />;

			case "patchingActivePolicies":
				return <PatchingActivePolicies data={patching_dashboard} />;

			case "patchingRecentRuns":
				return <PatchingRecentRuns data={patching_dashboard} />;

			case "alertStatusBoxes":
				return (
					<AlertStatusBoxes
						stats={alerting_stats}
						overview={alerting_overview}
					/>
				);

			case "alertSeverityDoughnut":
				return <AlertSeverityDoughnut stats={alerting_stats} />;

			case "alertVolumeTrend":
				return <AlertVolumeTrend overview={alerting_overview} />;

			case "alertsByType":
				return <AlertsByType overview={alerting_overview} />;

			case "recentAlerts":
				return <RecentAlerts overview={alerting_overview} />;

			case "alertResponderWorkload":
				return (
					<AlertResponderWorkload
						overview={alerting_overview}
						users={alerting_users}
					/>
				);

			case "deliveryByDestination":
				return <DeliveryByDestination />;

			case "packageTrends":
				return (
					<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
						<div className="flex flex-col sm:flex-row sm:flex-wrap sm:items-center sm:justify-between gap-4 mb-4 flex-shrink-0">
							<h3 className="text-lg font-medium text-secondary-900 dark:text-white sm:whitespace-nowrap">
								Package Trends Over Time
							</h3>
							<div className="flex flex-col gap-2">
								<div className="flex flex-col sm:flex-row sm:flex-wrap items-stretch sm:items-center gap-2 sm:gap-3">
									{/* Refresh Button */}
									<button
										type="button"
										onClick={async () => {
											if (packageTrendsHost === "all") {
												// For "All Hosts", trigger system statistics collection job
												setIsTriggeringJob(true);
												try {
													const response =
														await dashboardAPI.triggerSystemStatistics();
													if (response.data?.data?.jobId) {
														setSystemStatsJobId(response.data.data.jobId);
														// Wait a moment for the job to complete, then refetch
														setTimeout(() => {
															refetchPackageTrends();
														}, 2000);
														// Clear the job ID message after 2 seconds
														setTimeout(() => {
															setSystemStatsJobId(null);
														}, 2000);
													}
												} catch (error) {
													console.error(
														"Failed to trigger system statistics:",
														error,
													);
													// Still refetch data even if job trigger fails
													refetchPackageTrends();
												} finally {
													setIsTriggeringJob(false);
												}
											} else {
												// For individual host, just refetch the data
												refetchPackageTrends();
											}
										}}
										disabled={packageTrendsFetching || isTriggeringJob}
										className="px-3 py-2.5 sm:py-1.5 text-sm border border-secondary-300 dark:border-secondary-600 rounded-md bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white hover:bg-secondary-50 dark:hover:bg-secondary-700 focus:ring-2 focus:ring-primary-500 focus:border-primary-500 disabled:opacity-50 disabled:cursor-not-allowed flex items-center justify-center gap-2 min-h-[44px]"
										title={
											packageTrendsHost === "all"
												? "Trigger system statistics collection"
												: "Refresh data"
										}
									>
										<RefreshCw
											className={`h-4 w-4 ${
												packageTrendsFetching || isTriggeringJob
													? "animate-spin"
													: ""
											}`}
										/>
										Refresh
									</button>

									{/* Period Selector */}
									<select
										value={packageTrendsPeriod}
										onChange={(e) => setPackageTrendsPeriod(e.target.value)}
										className="px-3 py-2.5 sm:py-1.5 text-sm border border-secondary-300 dark:border-secondary-600 rounded-md bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white focus:ring-2 focus:ring-primary-500 focus:border-primary-500 min-h-[44px]"
									>
										<option value="1">Last 24 hours</option>
										<option value="7">Last 7 days</option>
										<option value="30">Last 30 days</option>
										<option value="90">Last 90 days</option>
										<option value="180">Last 6 months</option>
										<option value="365">Last year</option>
									</select>

									{/* Host Selector */}
									<select
										value={packageTrendsHost}
										onChange={(e) => {
											setPackageTrendsHost(e.target.value);
											// Clear job ID message when host selection changes
											setSystemStatsJobId(null);
										}}
										title={packageTrendsHostName}
										className="px-3 py-2.5 sm:py-1.5 text-sm border border-secondary-300 dark:border-secondary-600 rounded-md bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white focus:ring-2 focus:ring-primary-500 focus:border-primary-500 min-h-[44px] w-full sm:w-44 min-w-0 truncate"
									>
										<option value="all">All Hosts</option>
										{packageTrendsData?.hosts?.length > 0 ? (
											packageTrendsData.hosts.map((host) => (
												<option key={host.id} value={host.id}>
													{host.friendly_name || host.hostname}
												</option>
											))
										) : (
											<option disabled>
												{packageTrendsLoading
													? "Loading hosts..."
													: failedUnknown(trendsQuery)
														? "Could not load hosts"
														: "No hosts available"}
											</option>
										)}
									</select>
								</div>
								{/* Job ID Message */}
								{systemStatsJobId && packageTrendsHost === "all" && (
									<p className="text-xs text-secondary-600 dark:text-white/70 ml-1">
										Ran collection job #{systemStatsJobId}
									</p>
								)}
							</div>
						</div>

						<div className="h-64 w-full">
							{packageTrendsLoading ? (
								<div className="flex items-center justify-center h-full">
									<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
								</div>
							) : packageTrendsData?.chartData ? (
								<div className="relative h-full min-h-[150px]">
									<div className="absolute inset-0">
										<Line
											key={`${packageTrendsPeriod}-${packageTrendsHost}`}
											data={packageTrendsData.chartData}
											options={packageTrendsChartOptions}
										/>
									</div>
								</div>
							) : failedUnknown(trendsQuery) ? (
								<LoadError query={trendsQuery} what="the trends" compact />
							) : (
								<div className="flex items-center justify-center h-full text-secondary-500 dark:text-white/70">
									No data available
								</div>
							)}
						</div>
					</div>
				);

			case "quickStats": {
				// Calculate dynamic stats
				const updatePercentage =
					stats.cards.totalHosts > 0
						? (
								(stats.cards.hostsNeedingUpdates / stats.cards.totalHosts) *
								100
							).toFixed(1)
						: 0;
				const onlineHosts = stats.cards.totalHosts - stats.cards.erroredHosts;
				const onlinePercentage =
					stats.cards.totalHosts > 0
						? ((onlineHosts / stats.cards.totalHosts) * 100).toFixed(0)
						: 0;
				const securityPercentage =
					stats.cards.totalOutdatedPackages > 0
						? (
								(stats.cards.securityUpdates /
									stats.cards.totalOutdatedPackages) *
								100
							).toFixed(0)
						: 0;
				const avgPackagesPerHost =
					stats.cards.totalHosts > 0
						? Math.round(
								stats.cards.totalOutdatedPackages / stats.cards.totalHosts,
							)
						: 0;

				const quickPills = [
					{
						key: "updates",
						icon: Package,
						...statTone(stats.cards.hostsNeedingUpdates > 0),
						label: "Need Updates",
						short: "Updates",
						value: <CountUp value={`${updatePercentage}%`} />,
						suffix: `${stats.cards.hostsNeedingUpdates}/${stats.cards.totalHosts}`,
						onClick: handleHostsNeedingUpdatesClick,
					},
					{
						key: "security",
						icon: Shield,
						...statTone(stats.cards.securityUpdates > 0, "danger"),
						label: "Security",
						value: <CountUp value={stats.cards.securityUpdates} />,
						suffix: `${securityPercentage}%`,
						onClick: handleSecurityUpdatesClick,
					},
					{
						key: "reporting",
						icon: Activity,
						...statTone(onlineHosts < stats.cards.totalHosts),
						label: "Reporting",
						value: <CountUp value={`${onlinePercentage}%`} />,
						suffix: `${onlineHosts}/${stats.cards.totalHosts}`,
						onClick: handleTotalHostsClick,
					},
					{
						key: "avg",
						icon: BarChart3,
						iconClass: statTone(false).iconClass,
						label: "Avg outdated per host",
						short: "Avg/Host",
						value: <CountUp value={avgPackagesPerHost} />,
						onClick: handleOutdatedPackagesClick,
					},
				];
				const pills = quickPills.map(({ key, ...pill }) => (
					<StatPill key={key} {...pill} />
				));
				return dashboard_edit_mode ? (
					<div className="grid grid-cols-2 gap-2 pt-10">{pills}</div>
				) : (
					pills
				);
			}

			case "recentUsers":
				return (
					<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
						<div className="flex flex-wrap items-center justify-between gap-2 mb-4 flex-shrink-0">
							<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
								Recent Users Logged in
							</h3>
							{recentUsers?.length > 0 && (
								<span className="inline-flex items-center gap-1.5 whitespace-nowrap text-xs font-medium px-2.5 py-1 rounded bg-blue-100 text-blue-800 dark:bg-blue-900/30 dark:text-blue-300">
									<Users className="h-3 w-3" />
									{recentUsers.length}{" "}
									{recentUsers.length === 1 ? "user" : "users"}
								</span>
							)}
						</div>
						{!recentUsers || recentUsers.length === 0 ? (
							<div className="flex flex-col items-center justify-center py-6 text-secondary-400 dark:text-white flex-1">
								<Users className="h-8 w-8 mb-2" />
								<p className="text-sm">No users found</p>
							</div>
						) : (
							<WidgetList
								rows={recentUsers.slice(0, 5).map((u) => ({
									key: u.id,
									primary: (
										<span className="font-medium text-secondary-900 dark:text-white">
											{u.username}
										</span>
									),
									meta: (
										<span className="whitespace-nowrap">
											{u.last_login
												? formatRelativeTime(u.last_login)
												: "Never"}
										</span>
									),
								}))}
							/>
						)}
					</div>
				);

			case "recentCollection":
				return (
					<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
						<div className="flex flex-wrap items-center justify-between gap-2 mb-4 flex-shrink-0">
							<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
								Recent Collection
							</h3>
							{recentCollection?.length > 0 && (
								<span className="inline-flex items-center gap-1.5 whitespace-nowrap text-xs font-medium px-2.5 py-1 rounded bg-blue-100 text-blue-800 dark:bg-blue-900/30 dark:text-blue-300">
									<Server className="h-3 w-3" />
									{recentCollection.length}{" "}
									{recentCollection.length === 1 ? "host" : "hosts"}
								</span>
							)}
						</div>
						{!recentCollection || recentCollection.length === 0 ? (
							<div className="flex flex-col items-center justify-center py-6 text-secondary-400 dark:text-white flex-1">
								<Server className="h-8 w-8 mb-2" />
								<p className="text-sm">No hosts found</p>
							</div>
						) : (
							<WidgetList
								rows={recentCollection.slice(0, 5).map((host) => ({
									key: host.id,
									primary: (
										<button
											type="button"
											onClick={() => navigate(`/hosts/${host.id}`)}
											className="font-medium text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 hover:underline break-words text-left"
										>
											{host.friendly_name || host.hostname}
										</button>
									),
									meta: (
										<span className="whitespace-nowrap">
											{host.last_update
												? formatRelativeTime(host.last_update)
												: "Never"}
										</span>
									),
								}))}
							/>
						)}
					</div>
				);

			default:
				return null;
		}
	};

	if (isLoading) {
		return (
			<div className="flex items-center justify-center h-64">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	}

	if (failedToLoad(statsQuery)) {
		return <LoadError query={statsQuery} what="the dashboard" />;
	}

	const chartOptions = {
		responsive: true,
		maintainAspectRatio: false,
		elements: {
			arc: { borderRadius: 5 },
		},
		plugins: {
			legend: {
				position: isMobile ? "bottom" : "right",
				labels: {
					color: isDark ? "#ffffff" : "#374151",
					font: {
						size: isMobile ? 10 : 12,
					},
					padding: isMobile ? 10 : 15,
					usePointStyle: true,
					pointStyle: "circle",
				},
			},
		},
		layout: {
			padding: {
				right: isMobile ? 10 : 20,
			},
		},
	};

	const doughnutChartOptions = {
		responsive: true,
		maintainAspectRatio: false,
		cutout: "70%",
		elements: {
			arc: { borderRadius: 5 },
		},
		plugins: {
			legend: {
				position: isMobile ? "bottom" : "right",
				labels: {
					color: isDark ? "#ffffff" : "#374151",
					font: {
						size: isMobile ? 10 : 12,
					},
					padding: isMobile ? 10 : 15,
					usePointStyle: true,
					pointStyle: "circle",
				},
			},
		},
		layout: {
			padding: {
				right: isMobile ? 10 : 20,
			},
		},
	};

	const updateStatusChartOptions = {
		responsive: true,
		maintainAspectRatio: false,
		elements: {
			arc: { borderRadius: 5 },
		},
		plugins: {
			legend: {
				position: "right",
				labels: {
					color: isDark ? "#ffffff" : "#374151",
					font: {
						size: 12,
					},
					padding: 15,
					usePointStyle: true,
					pointStyle: "circle",
				},
			},
		},
		layout: {
			padding: {
				right: 20,
			},
		},
		onClick: handleUpdateStatusChartClick,
		onHover: (event, elements) => {
			const target = event.native?.target;
			if (target) {
				target.style.cursor = elements.length > 0 ? "pointer" : "default";
			}
		},
	};

	const packagePriorityChartOptions = {
		responsive: true,
		maintainAspectRatio: false,
		elements: {
			arc: { borderRadius: 5 },
		},
		plugins: {
			legend: {
				position: "right",
				labels: {
					color: isDark ? "#ffffff" : "#374151",
					font: {
						size: 12,
					},
					padding: 15,
					usePointStyle: true,
					pointStyle: "circle",
				},
			},
		},
		layout: {
			padding: {
				right: 20,
			},
		},
		onClick: handlePackagePriorityChartClick,
	};

	const packageTrendsChartOptions = {
		responsive: true,
		maintainAspectRatio: false,
		plugins: {
			legend: {
				position: "top",
				labels: {
					color: isDark ? "#ffffff" : "#374151",
					font: {
						size: 12,
					},
					padding: 20,
					usePointStyle: true,
					pointStyle: "circle",
				},
			},
			tooltip: {
				mode: "index",
				intersect: false,
				backgroundColor: isDark ? "#374151" : "#ffffff",
				titleColor: isDark ? "#ffffff" : "#374151",
				bodyColor: isDark ? "#ffffff" : "#374151",
				borderColor: isDark ? "#4B5563" : "#E5E7EB",
				borderWidth: 1,
				callbacks: {
					title: (context) => {
						const label = context[0].label;

						// Handle "Now" label
						if (label === "Now") {
							return "Now";
						}

						// Handle empty or invalid labels
						if (!label || typeof label !== "string") {
							return "Unknown Date";
						}

						// Check if it's a full ISO timestamp (for "Last 24 hours")
						// Format: "2025-01-15T14:30:00.000Z" or "2025-01-15T14:30:00.000"
						if (label.includes("T") && label.includes(":")) {
							try {
								const date = new Date(label);
								// Check if date is valid
								if (Number.isNaN(date.getTime())) {
									return label; // Return original label if date is invalid
								}
								// Format full ISO timestamp with date and time
								return date.toLocaleDateString("en-US", {
									month: "short",
									day: "numeric",
									hour: "numeric",
									minute: "2-digit",
									hour12: true,
								});
							} catch (_error) {
								return label; // Return original label if parsing fails
							}
						}

						// Format hourly labels (e.g., "2025-10-07T14" -> "Oct 7, 2:00 PM")
						if (label.includes("T") && !label.includes(":")) {
							try {
								const date = new Date(`${label}:00:00`);
								// Check if date is valid
								if (Number.isNaN(date.getTime())) {
									return label; // Return original label if date is invalid
								}
								return date.toLocaleDateString("en-US", {
									month: "short",
									day: "numeric",
									hour: "numeric",
									minute: "2-digit",
									hour12: true,
								});
							} catch (_error) {
								return label; // Return original label if parsing fails
							}
						}

						// Format daily labels (e.g., "2025-10-07" -> "Oct 7")
						try {
							const date = new Date(label);
							// Check if date is valid
							if (Number.isNaN(date.getTime())) {
								return label; // Return original label if date is invalid
							}
							return date.toLocaleDateString("en-US", {
								month: "short",
								day: "numeric",
							});
						} catch (_error) {
							return label; // Return original label if parsing fails
						}
					},
					label: (context) => {
						const value = context.parsed.y;
						if (value === null || value === undefined) {
							return `${context.dataset.label}: No data`;
						}
						return `${context.dataset.label}: ${value}`;
					},
				},
			},
		},
		scales: {
			x: {
				display: true,
				title: {
					display: true,
					text: packageTrendsPeriod === "1" ? "Time (Hours)" : "Date",
					color: isDark ? "#ffffff" : "#374151",
				},
				ticks: {
					color: isDark ? "#ffffff" : "#374151",
					font: {
						size: 11,
					},
					callback: function (value, _index, _ticks) {
						const label = this.getLabelForValue(value);

						// Handle "Now" label
						if (label === "Now") {
							return "Now";
						}

						// Handle empty or invalid labels
						if (!label || typeof label !== "string") {
							return "Unknown";
						}

						// Check if it's a full ISO timestamp (for "Last 24 hours")
						// Format: "2025-01-15T14:30:00.000Z" or "2025-01-15T14:30:00.000"
						if (label.includes("T") && label.includes(":")) {
							try {
								const date = new Date(label);
								// Check if date is valid
								if (Number.isNaN(date.getTime())) {
									return label; // Return original label if date is invalid
								}
								// Extract hour from full ISO timestamp
								const hourNum = date.getHours();
								return hourNum === 0
									? "12 AM"
									: hourNum < 12
										? `${hourNum} AM`
										: hourNum === 12
											? "12 PM"
											: `${hourNum - 12} PM`;
							} catch (_error) {
								return label; // Return original label if parsing fails
							}
						}

						// Format hourly labels (e.g., "2025-10-07T14" -> "2 PM")
						if (label.includes("T") && !label.includes(":")) {
							try {
								const hour = label.split("T")[1];
								const hourNum = parseInt(hour, 10);

								// Validate hour number
								if (Number.isNaN(hourNum) || hourNum < 0 || hourNum > 23) {
									return hour; // Return original hour if invalid
								}

								return hourNum === 0
									? "12 AM"
									: hourNum < 12
										? `${hourNum} AM`
										: hourNum === 12
											? "12 PM"
											: `${hourNum - 12} PM`;
							} catch (_error) {
								return label; // Return original label if parsing fails
							}
						}

						// Format daily labels (e.g., "2025-10-07" -> "Oct 7")
						try {
							const date = new Date(label);
							// Check if date is valid
							if (Number.isNaN(date.getTime())) {
								return label; // Return original label if date is invalid
							}
							return date.toLocaleDateString("en-US", {
								month: "short",
								day: "numeric",
							});
						} catch (_error) {
							return label; // Return original label if parsing fails
						}
					},
				},
				grid: {
					color: chartGridColor(isDark, isGlass),
				},
			},
			y: {
				display: true,
				title: {
					display: true,
					text: "Number of Packages",
					color: isDark ? "#ffffff" : "#374151",
				},
				ticks: {
					color: isDark ? "#ffffff" : "#374151",
					font: {
						size: 11,
					},
					beginAtZero: true,
				},
				grid: {
					color: chartGridColor(isDark, isGlass),
				},
			},
		},
		interaction: {
			mode: "nearest",
			axis: "x",
			intersect: false,
		},
	};

	const updateStatusChartData = {
		labels: stats.charts.updateStatusDistribution.map((item) => item.name),
		datasets: [
			{
				data: stats.charts.updateStatusDistribution.map((item) => item.count),
				backgroundColor: stats.charts.updateStatusDistribution.map(
					(item) => UPDATE_STATUS_COLOURS[item.filter],
				),
				borderWidth: 0,
			},
		],
	};

	const packagePriorityChartData = {
		labels: stats.charts.packageUpdateDistribution.map((item) => item.name),
		datasets: [
			{
				data: stats.charts.packageUpdateDistribution.map((item) => item.count),
				backgroundColor: [
					"#EF4444", // Red - Security
					"#3B82F6", // Blue - Regular
				],
				borderWidth: 0,
			},
		],
	};

	return (
		<div className="space-y-6">
			<PageHeader
				title="Dashboard"
				actions={
					<>
						<button
							type="button"
							onClick={handle_enter_edit_mode}
							disabled={!savedCardsKnown}
							className="hidden md:inline-flex btn-outline items-center gap-2 disabled:opacity-50 disabled:cursor-not-allowed"
						>
							<Settings className="h-4 w-4" />
							<span>Edit dashboard</span>
						</button>
						<HeaderIconButton
							icon={RefreshCw}
							label="Refresh dashboard data"
							onClick={() => refreshDashboard()}
							disabled={isRefreshing}
							spinning={isRefreshing}
						/>
					</>
				}
			/>
			<LoadError
				query={[preferencesQuery, defaultCardsQuery, layoutQuery]}
				what="your choice of dashboard cards"
				compact
			/>

			{!clientMode &&
				!dashboard_edit_mode &&
				!shouldShowGettingStarted(stats, dashboard_edit_mode) && (
					<NeedsAttention />
				)}

			{/* Edit mode bar: row layout, drag to reorder, Save order, Cancel */}
			{dashboard_edit_mode && (
				<div className="p-3 rounded-lg bg-primary-50 dark:bg-primary-900/20 border border-primary-200 dark:border-primary-800 space-y-3">
					<div className="flex flex-wrap items-center justify-between gap-3">
						<p className="text-sm text-primary-800 dark:text-primary-200">
							Drag cards to reorder. Drag the right edge of a card to make it
							wider or narrower. Change row columns below if needed, then Save
							order to apply.
						</p>
						<div className="flex items-center gap-2">
							<button
								type="button"
								onClick={handle_edit_mode_save}
								disabled={
									update_preferences_mutation.isPending ||
									update_layout_mutation.isPending
								}
								className="btn-primary gap-2 px-3 py-1.5 disabled:opacity-50 disabled:cursor-not-allowed"
							>
								{update_preferences_mutation.isPending ||
								update_layout_mutation.isPending ? (
									<>
										<span className="animate-spin rounded-full h-3.5 w-3.5 border-2 border-white border-t-transparent" />
										Saving...
									</>
								) : (
									<>
										<Save className="h-4 w-4" />
										Save order
									</>
								)}
							</button>
							<button
								type="button"
								onClick={handle_edit_mode_reset}
								disabled={
									update_preferences_mutation.isPending ||
									update_layout_mutation.isPending ||
									!defaultCards
								}
								className="inline-flex items-center gap-2 px-3 py-1.5 rounded-md text-sm font-medium bg-white dark:bg-secondary-800 border border-amber-400 dark:border-amber-600 text-amber-700 dark:text-amber-300 hover:bg-amber-50 dark:hover:bg-amber-900/20 disabled:opacity-50"
							>
								<RotateCcw className="h-4 w-4" />
								Reset to Defaults
							</button>
							<button
								type="button"
								onClick={handle_edit_mode_cancel}
								disabled={
									update_preferences_mutation.isPending ||
									update_layout_mutation.isPending
								}
								className="btn-outline gap-2 px-3 py-1.5 disabled:opacity-50 disabled:cursor-not-allowed"
							>
								<X className="h-4 w-4" />
								Cancel
							</button>
						</div>
					</div>
					{/* Row layout: columns per row (same as list modal) */}
					{edit_mode_layout && (
						<div className="flex flex-wrap items-center gap-4 pt-2 border-t border-primary-200 dark:border-primary-800">
							<span className="text-xs font-medium text-primary-800 dark:text-primary-200">
								Row layout:
							</span>
							<div className="flex flex-wrap items-center gap-3">
								<div className="flex items-center gap-2">
									<label
										htmlFor="edit-stats-columns"
										className="text-xs text-primary-700 dark:text-primary-300"
									>
										Stats row
									</label>
									<select
										id="edit-stats-columns"
										value={edit_mode_layout.stats_columns}
										onChange={(e) => {
											const v = Number(e.target.value);
											set_edit_mode_layout((prev) =>
												prev ? { ...prev, stats_columns: v } : null,
											);
										}}
										className="rounded-md border border-primary-300 dark:border-primary-700 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white text-sm py-1 px-2"
									>
										{[2, 3, 4, 5, 6].map((n) => (
											<option key={n} value={n}>
												{n} columns
											</option>
										))}
									</select>
								</div>
								<div className="flex items-center gap-2">
									<label
										htmlFor="edit-charts-columns"
										className="text-xs text-primary-700 dark:text-primary-300"
									>
										Charts row
									</label>
									<select
										id="edit-charts-columns"
										value={edit_mode_layout.charts_columns}
										onChange={(e) => {
											const v = Number(e.target.value);
											set_edit_mode_layout((prev) =>
												prev ? { ...prev, charts_columns: v } : null,
											);
										}}
										className="rounded-md border border-primary-300 dark:border-primary-700 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white text-sm py-1 px-2"
									>
										{[2, 3, 4, 5].map((n) => (
											<option key={n} value={n}>
												{n} columns
											</option>
										))}
									</select>
								</div>
							</div>
						</div>
					)}
				</div>
			)}

			{/* Dynamically Rendered Cards - Edit mode (grouped by type, using edit_mode_layout) or normal (grouped) */}
			{dashboard_edit_mode && edit_mode_order ? (
				<DndContext
					sensors={edit_mode_sensors}
					collisionDetection={closestCenter}
					onDragStart={(e) => {
						set_active_drag_id(e.active.id);
						const rect = e.active.rect.current;
						set_active_drag_rect(
							rect ? { width: rect.width, height: rect.height } : null,
						);
					}}
					onDragOver={(e) => set_over_id(e.over?.id ?? null)}
					onDragEnd={handle_edit_mode_drag_end}
				>
					<SortableContext
						items={edit_mode_order
							.filter((c) => c.enabled && isCardEnabled(c.cardId))
							.sort((a, b) => a.order - b.order)
							.map((c) => c.cardId)}
						strategy={rectSortingStrategy}
					>
						{(() => {
							const layout = edit_mode_layout ?? {
								stats_columns: dashboard_layout?.stats_columns ?? 6,
								charts_columns: dashboard_layout?.charts_columns ?? 4,
							};
							// In edit mode show ALL cards (enabled + hidden) so user can toggle visibility; filter only by permissions
							const all_cards = edit_mode_order.filter((c) =>
								cardPermitted(c.cardId),
							);
							const card_groups = groupCardsByType(all_cards, getCardType);
							// Within each group: enabled first (by order), then hidden at the end (by order)
							card_groups.forEach((group) => {
								group.cards.sort((a, b) => {
									if (a.enabled && !b.enabled) return -1;
									if (!a.enabled && b.enabled) return 1;
									return a.order - b.order;
								});
							});
							const handle_toggle_visibility = (card_id) => {
								set_edit_mode_order((prev) =>
									prev
										? prev.map((c) =>
												c.cardId === card_id
													? { ...c, enabled: !c.enabled }
													: c,
											)
										: prev,
								);
							};
							return (
								<>
									{card_groups.map((group) => (
										<div
											key={group.key}
											className={getGroupClassNameForLayout(
												group.type,
												layout,
												group.cards,
											)}
										>
											{group.cards.map((card) => {
												const is_drop_target =
													card.enabled &&
													over_id === card.cardId &&
													active_drag_id !== card.cardId;
												return (
													<div
														key={`card-${card.cardId}`}
														className={
															"relative min-h-0 " +
															get_card_col_span_class(card) +
															(is_drop_target
																? " ring-2 ring-primary-500 ring-offset-2 ring-offset-white dark:ring-offset-secondary-900 rounded-lg"
																: "")
														}
													>
														{card.enabled ? (
															<>
																<SortableDashboardCard
																	card_id={card.cardId}
																	render_card={renderCard}
																	extra_control={
																		<button
																			type="button"
																			onClick={() =>
																				handle_toggle_visibility(card.cardId)
																			}
																			className={`${EDIT_CONTROL_BUTTON} bg-green-100 dark:bg-green-900/80 text-green-800 dark:text-green-200 hover:bg-green-200 dark:hover:bg-green-800 cursor-pointer`}
																			title="Hide card"
																			aria-label="Hide card"
																		>
																			<Eye className="h-4 w-4" />
																		</button>
																	}
																/>
																{card.cardId !== "quickStats" && (
																	<CardResizeHandle
																		card_id={card.cardId}
																		col_span={card.col_span ?? 1}
																		on_resize={(id, new_span) => {
																			set_edit_mode_order((prev) =>
																				prev
																					? prev.map((c) =>
																							c.cardId === id
																								? { ...c, col_span: new_span }
																								: c,
																						)
																					: prev,
																			);
																		}}
																	/>
																)}
															</>
														) : (
															<>
																<div
																	inert=""
																	className="h-full opacity-50 pointer-events-none"
																>
																	{renderCard(card.cardId)}
																</div>
																<div className={EDIT_CONTROLS_POSITION}>
																	<button
																		type="button"
																		onClick={() =>
																			handle_toggle_visibility(card.cardId)
																		}
																		className={`${EDIT_CONTROL_BUTTON} bg-secondary-200 dark:bg-secondary-600 text-secondary-700 dark:text-secondary-200 hover:bg-secondary-300 dark:hover:bg-secondary-500 cursor-pointer`}
																		title="Show card"
																		aria-label="Show card"
																	>
																		<EyeOff className="h-4 w-4" />
																	</button>
																</div>
															</>
														)}
													</div>
												);
											})}
										</div>
									))}
								</>
							);
						})()}
					</SortableContext>
					<DragOverlay
						dropAnimation={{
							duration: 200,
							easing: "cubic-bezier(0.18, 0.67, 0.6, 1.22)",
						}}
					>
						{active_drag_id
							? (() => {
									const rect = active_drag_rect;
									const active_card = edit_mode_order.find(
										(c) => c.cardId === active_drag_id,
									);
									const col_span = Math.min(
										3,
										Math.max(1, Number(active_card?.col_span ?? 1)),
									);
									const fallback_width =
										col_span === 1 ? 256 : col_span === 2 ? 512 : 768;
									const style = rect
										? {
												width: rect.width,
												height: rect.height,
												minWidth: rect.width,
												minHeight: rect.height,
											}
										: {
												width: fallback_width,
												minHeight: "8rem",
												minWidth: fallback_width,
											};
									return (
										<div
											className="relative flex min-h-[8rem] flex-col overflow-hidden rounded-lg border-2 border-primary-400 bg-white shadow-xl dark:border-primary-500 dark:bg-secondary-800"
											style={style}
										>
											<div className="min-h-0 flex-1 overflow-auto p-2">
												{renderCard(active_drag_id)}
											</div>
										</div>
									);
								})()
							: null}
					</DragOverlay>
				</DndContext>
			) : clientMode && shouldShowGettingStarted(stats, dashboard_edit_mode) ? (
				<div className="card p-6 sm:p-10">
					<ClientNoHosts />
				</div>
			) : shouldShowGettingStarted(stats, dashboard_edit_mode) ? (
				<GettingStarted
					canAddHost={canManageHosts()}
					canManageGroups={canManageHosts()}
					canManagePolicies={canManagePolicies()}
					onAddHost={() => setShowAddHost(true)}
				/>
			) : (
				(() => {
					const order_source = edit_mode_order ?? cardPreferences;
					const enabledCards = order_source
						.filter((card) => isCardEnabled(card.cardId))
						.sort((a, b) => a.order - b.order);

					// Group consecutive cards of the same type for proper layout
					const cardGroups = groupCardsByType(enabledCards, getCardType);

					return (
						<>
							{cardGroups.map((group) => (
								<div
									key={group.key}
									className={`${getGroupClassName(group)} motion-stagger`}
								>
									{group.cards.map((card) => (
										<div
											key={`card-${card.cardId}`}
											className={
												card.cardId === "quickStats"
													? "contents"
													: `h-full ${get_card_col_span_class(card)}`
											}
										>
											{renderCard(card.cardId)}
										</div>
									))}
								</div>
							))}
						</>
					);
				})()
			)}
			<AddHostWizard
				isOpen={showAddHost}
				onClose={() => {
					setShowAddHost(false);
					invalidateHostScope(query_client);
				}}
			/>
		</div>
	);
};

export default Dashboard;

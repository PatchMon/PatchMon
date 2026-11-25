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
	CheckCircle,
	CheckSquare,
	ChevronDown,
	ChevronLeft,
	ChevronRight,
	Clock,
	Columns,
	Container,
	Download,
	ExternalLink,
	Eye as EyeIcon,
	EyeOff as EyeOffIcon,
	Filter,
	FolderPlus,
	GripVertical,
	Plus,
	Power,
	RefreshCw,
	RotateCcw,
	Search,
	Server,
	Shield,
	Square,
	Trash2,
	Wifi,
	WifiOff,
	Wrench,
	X,
} from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import AddHostWizard from "../components/AddHostWizard";
import HostStatusPills from "../components/HostStatusPills";
import {
	AgentVersionIndicators,
	ConfigVersionValue,
} from "../components/host/HostIdentity";
import InlineEdit from "../components/InlineEdit";
import InlineMultiGroupEdit from "../components/InlineMultiGroupEdit";
import InlineToggle from "../components/InlineToggle";
import PatchWizard from "../components/PatchWizard";
import ModalPortal from "../components/ui/ModalPortal";
import Tooltip from "../components/ui/Tooltip";
import { useAuth } from "../contexts/AuthContext";
import { useToast } from "../contexts/ToastContext";
import {
	HOSTS_SORT_FIELDS,
	useHostsUrlFilters,
} from "../hooks/useHostsUrlFilters";
import { usePageRefresh } from "../hooks/usePageRefresh";
import { useTick } from "../hooks/useTick";
import {
	adminHostsAPI,
	alertsAPI,
	dashboardAPI,
	formatLiveUptime,
	formatRelativeTime,
	hostGroupsAPI,
	settingsAPI,
	userPreferencesAPI,
} from "../utils/api";
import {
	bulkGroupChanges,
	countGroupMembers,
	groupCheckState,
} from "../utils/bulkGroupChanges";
import { resolvePatchHosts } from "../utils/bulkPatchHosts";
import {
	hasConfigVersionMismatch,
	hasHostIdMismatch,
	hasIdentityConflict,
} from "../utils/hostIdentity";
import { deriveReportingState } from "../utils/hostStatus";
import { getOSDisplayName, OSIcon } from "../utils/osIcons.jsx";
import { invalidateHostScope } from "../utils/queryScopes";

// Everything the page renders, not just the table: the stat cards, the filter
// dropdowns and the connection badge each have their own query.
const HOSTS_REFRESH_KEYS = [
	["hosts"],
	["hostCounts"],
	["hostFilterOptions"],
	["hostGroups"],
	["wsStatusSummary"],
];

const HOSTS_PAGE_SIZE_OPTIONS = [25, 50, 100, 200, 500];
const HOSTS_DEFAULT_PAGE_SIZE = 50;
const HOSTS_PAGE_SIZE_STORAGE_KEY = "hosts-page-size";
const WS_STATUS_BATCH_SIZE = 200;

// The Reporting and Connection filters depend on live WebSocket state the
// server does not hold, so they have to run client-side. To keep the row count,
// the range text and the page controls honest we fetch an unpaginated slab,
// filter it, then paginate the filtered result ourselves. The cap bounds that
// fetch; when the fleet exceeds it the UI says so rather than quietly showing a
// partial list.
const LIVE_FILTER_FETCH_LIMIT = 1000;

export const normalisePageSize = (value) => {
	const parsed = Number.parseInt(value, 10);
	return HOSTS_PAGE_SIZE_OPTIONS.includes(parsed)
		? parsed
		: HOSTS_DEFAULT_PAGE_SIZE;
};

const fetchWsStatusBatches = async (apiIds) => {
	const merged = {};
	for (let i = 0; i < apiIds.length; i += WS_STATUS_BATCH_SIZE) {
		const batch = apiIds.slice(i, i + WS_STATUS_BATCH_SIZE);
		const query = new URLSearchParams({ apiIds: batch.join(",") }).toString();
		const response = await fetch(`/api/v1/ws/status?${query}`, {
			credentials: "include",
		});
		if (!response.ok) {
			throw new Error("Failed to fetch WebSocket status");
		}
		const result = await response.json();
		if (result.data) {
			Object.assign(merged, result.data);
		}
	}
	return merged;
};

const Hosts = () => {
	const hostGroupFilterId = useId();
	const statusFilterId = useId();
	const connectionFilterId = useId();
	const osFilterId = useId();
	const osVersionFilterId = useId();
	const [showAddModal, setShowAddModal] = useState(false);
	const [selectedHosts, setSelectedHosts] = useState([]);
	// O(1) `.has()` lookup for the per-row "is this host selected?" check
	// inside the table's row map. Without this, `selectedHosts.includes(id)`
	// for every row × every selection is O(n²) — at 1k hosts that's a
	// million comparisons per render.
	const selectedHostsSet = useMemo(
		() => new Set(selectedHosts),
		[selectedHosts],
	);
	const [showBulkAssignModal, setShowBulkAssignModal] = useState(false);
	const [showBulkDeleteModal, setShowBulkDeleteModal] = useState(false);
	const [bulkPatchHosts, setBulkPatchHosts] = useState(null);
	const { canManagePatching, hasModule } = useAuth();
	const toast = useToast();
	const [showBulkRebootModal, setShowBulkRebootModal] = useState(false);
	const [bulkFetchReportMessage, setBulkFetchReportMessage] = useState({
		text: "",
		type: "success", // "success" or "error"
	});
	const [searchParams, setSearchParams] = useSearchParams();
	const navigate = useNavigate();

	// Single 60s tick for the whole table — every row's "Uptime" cell reads
	// from this so we don't spawn N intervals on N rows.
	const tickNow = useTick(60000);

	const {
		searchTerm,
		setSearchTerm,
		search: debouncedSearch,
		sortField,
		sortDirection,
		groupFilter,
		statusFilter,
		connectionFilter,
		osFilter,
		osVersionFilter,
		groupBy,
		hideStale,
		updateFilters,
	} = useHostsUrlFilters();
	const [showFilters, setShowFilters] = useState(false);
	const [showColumnSettings, setShowColumnSettings] = useState(false);
	const page = Math.max(1, Number.parseInt(searchParams.get("page"), 10) || 1);
	const pageSize = normalisePageSize(
		searchParams.get("pageSize") ||
			localStorage.getItem(HOSTS_PAGE_SIZE_STORAGE_KEY),
	);
	const offset = (page - 1) * pageSize;

	// Deep-link side effects run only when a param's VALUE changes, so paging
	// (which rewrites `page`) never reopens the panel or reselects hosts.
	const appliedUrlParamsRef = useRef(null);
	useEffect(() => {
		const current = {
			filter: searchParams.get("filter") || "",
			showFilters: searchParams.get("showFilters") || "",
			status: searchParams.get("status") || "",
			connection: searchParams.get("connection") || "",
			osFilter: searchParams.get("osFilter") || "",
			osVersionFilter: searchParams.get("osVersionFilter") || "",
			group: searchParams.get("group") || "",
			action: searchParams.get("action") || "",
			selected: searchParams.get("selected") || "",
		};
		const previous = appliedUrlParamsRef.current;
		appliedUrlParamsRef.current = current;
		const changed = (key) =>
			previous === null || previous[key] !== current[key];

		if (
			changed("filter") &&
			[
				"needsUpdates",
				"selected",
				"inactive",
				"stale",
				"upToDate",
				"awaitingData",
			].includes(current.filter)
		) {
			setShowFilters(true);
		}

		if (changed("showFilters") && current.showFilters === "true") {
			setShowFilters(true);
		}

		if (
			["status", "connection", "osFilter", "osVersionFilter", "group"].some(
				(key) => changed(key) && current[key],
			)
		) {
			setShowFilters(true);
		}

		// Add host action from navigation
		if (changed("action") && current.action === "add") {
			setShowAddModal(true);
			// Remove the action parameter from URL without triggering a page reload
			const newSearchParams = new URLSearchParams(searchParams);
			newSearchParams.delete("action");
			navigate(
				`/hosts${newSearchParams.toString() ? `?${newSearchParams.toString()}` : ""}`,
				{
					replace: true,
				},
			);
		}

		// Selected hosts from packages page (filter=selected)
		if (
			(changed("selected") || changed("filter")) &&
			current.selected &&
			current.filter === "selected"
		) {
			setSelectedHosts(current.selected.split(",").filter(Boolean));
		}
	}, [searchParams, navigate]);

	// Default column config (shared for initial state and reset)
	const default_column_config = useMemo(
		() => [
			{ id: "select", label: "Select", visible: true, order: 0 },
			{ id: "host", label: "Friendly Name", visible: true, order: 1 },
			{ id: "hostname", label: "System Hostname", visible: true, order: 2 },
			{ id: "ip", label: "IP Address", visible: false, order: 3 },
			{ id: "group", label: "Group", visible: true, order: 4 },
			{ id: "os", label: "OS", visible: true, order: 5 },
			{ id: "os_version", label: "OS Version", visible: false, order: 6 },
			{ id: "agent_version", label: "Agent Version", visible: true, order: 7 },
			{
				id: "config_version",
				label: "Config Version",
				visible: false,
				order: 8,
			},
			{
				id: "auto_update",
				label: "Agent Auto-Update",
				visible: true,
				order: 9,
			},
			{ id: "ws_status", label: "Connection", visible: true, order: 10 },
			{ id: "integrations", label: "Integrations", visible: true, order: 11 },
			{ id: "status", label: "Reporting", visible: true, order: 12 },
			{ id: "needs_reboot", label: "Reboot", visible: true, order: 13 },
			{ id: "uptime", label: "Uptime", visible: true, order: 14 },
			{ id: "updates", label: "Updates", visible: true, order: 15 },
			{
				id: "security_updates",
				label: "Security Updates",
				visible: true,
				order: 16,
			},
			{ id: "ssg_version", label: "SSG Version", visible: false, order: 17 },
			{ id: "notes", label: "Notes", visible: false, order: 18 },
			{ id: "last_update", label: "Last Update", visible: true, order: 19 },
			{ id: "actions", label: "Actions", visible: true, order: 20 },
		],
		[],
	);

	// Column configuration: server-backed so it persists across browsers
	const [columnConfig, setColumnConfig] = useState(default_column_config);

	const queryClient = useQueryClient();

	// Fetch user preferences (includes hosts_column_config from server)
	const { data: user_preferences, isFetched: user_preferences_fetched } =
		useQuery({
			queryKey: ["userPreferences"],
			queryFn: () => userPreferencesAPI.get().then((res) => res.data),
			staleTime: 2 * 60 * 1000,
		});

	// Apply server or localStorage config once preferences fetch has settled (so server wins)
	const column_config_initialized = useRef(false);
	useEffect(() => {
		if (column_config_initialized.current) return;
		if (!user_preferences_fetched) return;
		// Prefer server config; if request failed or no config on server, fall back to localStorage
		const server_config = user_preferences?.hosts_column_config;
		const defaultConfig = default_column_config;
		let saved_config = null;
		if (server_config?.length) {
			saved_config = server_config;
		} else {
			const from_storage = localStorage.getItem("hosts-column-config");
			if (from_storage) {
				try {
					const parsed = JSON.parse(from_storage);
					const has_old_columns = parsed.some(
						(col) =>
							col.id === "agentVersion" ||
							col.id === "autoUpdate" ||
							col.id === "osVersion" ||
							col.id === "lastUpdate",
					);
					if (!has_old_columns) saved_config = parsed;
					else localStorage.removeItem("hosts-column-config");
				} catch {
					localStorage.removeItem("hosts-column-config");
				}
			}
		}
		column_config_initialized.current = true;
		if (!saved_config) return;
		const merged = defaultConfig.map((defaultCol) => {
			const savedCol = saved_config.find((col) => col.id === defaultCol.id);
			if (savedCol) {
				const order =
					typeof savedCol.order === "number"
						? savedCol.order
						: defaultCol.order;
				return { ...defaultCol, visible: savedCol.visible, order };
			}
			return defaultCol;
		});
		const sorted = merged
			.slice()
			.sort((a, b) => a.order - b.order)
			.map((col, index) => ({ ...col, order: index }));
		const updated = sorted.map((col) =>
			col.id === "ws_status" ? { ...col, visible: true } : col,
		);
		setColumnConfig(updated);
		// If we had only localStorage and no server config, persist to server for cross-browser sync
		if (!server_config?.length) {
			const payload = updated.map((col) => ({
				id: col.id,
				visible: col.visible,
				order: col.order,
			}));
			userPreferencesAPI
				.update({ hosts_column_config: payload })
				.catch(() => {})
				.then(() =>
					queryClient.invalidateQueries({ queryKey: ["userPreferences"] }),
				);
		}
	}, [
		user_preferences,
		user_preferences_fetched,
		default_column_config,
		queryClient,
	]);

	// Build backend filter params. Offline connection status is shown as a
	// fleet summary, not as a paginated table filter, because live WS state
	// is not stored in the database. Legacy `?filter=offline` deep links
	// (e.g. from the dashboard "Offline / Stale Hosts" card) get rewritten
	// to `?filter=stale`, which is the closest semantic match.
	const urlFilter = searchParams.get("filter") || "";
	useEffect(() => {
		if (urlFilter !== "offline") return;
		const next = new URLSearchParams(searchParams);
		next.set("filter", "stale");
		navigate(`/hosts?${next.toString()}`, { replace: true });
	}, [urlFilter, searchParams, navigate]);
	// The Reporting filter (reporting / overdue / stale) and the Connection
	// filter (connected / offline) are derived from live WebSocket state that the
	// server does not hold at query time, so they have to run client-side. While
	// either is active we ask the server for one bounded slab rather than a page,
	// then filter and paginate that slab locally, so the count, the range text
	// and the page controls always agree with the rows on screen.
	const reportingFilterActive = Boolean(statusFilter && statusFilter !== "all");
	const connectionFilterActive = Boolean(
		connectionFilter && connectionFilter !== "all",
	);
	const liveFilterActive = reportingFilterActive || connectionFilterActive;

	const hostsQueryParams = useMemo(() => {
		const params = {};
		if (debouncedSearch) params.search = debouncedSearch;
		if (groupFilter && groupFilter !== "all") params.group = groupFilter;
		// statusFilter values are now reporting/overdue/stale (derived from the
		// new tri-state pills). The backend `status` query param expects the raw
		// host.status enum (active/inactive/...), which has different semantics,
		// so we apply this filter client-side against the reportingState field
		// returned by the backend, and never forward it as a server-side filter.
		if (osFilter && osFilter !== "all") params.os = osFilter;
		if (osVersionFilter && osVersionFilter !== "all")
			params.osVersion = osVersionFilter;
		if (urlFilter) params.filter = urlFilter;
		if (urlFilter === "selected") {
			const selected = searchParams.get("selected");
			if (selected) params.selected = selected;
		}
		if (searchParams.get("reboot") === "true") params.reboot = "true";
		if (hideStale) params.hideStale = "true";
		if (liveFilterActive) {
			params.limit = LIVE_FILTER_FETCH_LIMIT;
			params.offset = 0;
		} else {
			params.limit = pageSize;
			params.offset = offset;
		}
		params.sort = HOSTS_SORT_FIELDS[sortField] || "last_update";
		params.order = sortDirection;
		return params;
	}, [
		debouncedSearch,
		groupFilter,
		osFilter,
		osVersionFilter,
		urlFilter,
		searchParams,
		hideStale,
		liveFilterActive,
		pageSize,
		offset,
		sortField,
		sortDirection,
	]);

	const {
		data: hostsResponse,
		isLoading,
		error,
		refetch,
	} = useQuery({
		queryKey: ["hosts", hostsQueryParams],
		queryFn: () =>
			dashboardAPI.getHosts(hostsQueryParams).then((res) => res.data),
		placeholderData: keepPreviousData,
	});

	// The stat cards and the filter dropdowns come from their own queries, so a
	// button bound only to the table left them showing counts that disagreed
	// with the rows underneath.
	const { refresh: refreshHosts, isRefreshing } =
		usePageRefresh(HOSTS_REFRESH_KEYS);

	const hostsPage = useMemo(() => {
		if (Array.isArray(hostsResponse)) {
			return {
				items: hostsResponse,
				total: hostsResponse.length,
				limit: hostsResponse.length || pageSize,
				offset: 0,
				legacy: true,
			};
		}
		return {
			items: hostsResponse?.items || [],
			total: hostsResponse?.total || 0,
			limit: hostsResponse?.limit || pageSize,
			offset: hostsResponse?.offset || offset,
			legacy: false,
		};
	}, [hostsResponse, offset, pageSize]);

	const hosts = hostsPage.items;
	const serverTotalHosts = hostsPage.total;

	const paginationResetSignature = JSON.stringify({
		search: debouncedSearch,
		group: groupFilter,
		status: statusFilter,
		connection: connectionFilter,
		os: osFilter,
		osVersion: osVersionFilter,
		filter: urlFilter,
		selected: searchParams.get("selected") || "",
		reboot: searchParams.get("reboot") || "",
		hideStale,
		sortField,
		sortDirection,
		pageSize,
	});
	const previousPaginationResetSignature = useRef(paginationResetSignature);
	useEffect(() => {
		if (previousPaginationResetSignature.current === paginationResetSignature) {
			return;
		}
		previousPaginationResetSignature.current = paginationResetSignature;
		if (page === 1) return;
		const next = new URLSearchParams(searchParams);
		next.set("page", "1");
		setSearchParams(next, { replace: true });
	}, [page, paginationResetSignature, searchParams, setSearchParams]);

	const { data: hostGroups } = useQuery({
		queryKey: ["hostGroups"],
		queryFn: () => hostGroupsAPI.list().then((res) => res.data),
	});

	// Fetch global settings to check if auto-update master toggle is enabled
	// Fetch settings to check global auto-update status
	// Try public endpoint first (works for all users), fallback to full settings if user has permissions
	const { data: settings } = useQuery({
		queryKey: ["settings", "public"],
		queryFn: async () => {
			try {
				// Try public endpoint first (available to all authenticated users)
				return await settingsAPI.getPublic().then((res) => res.data);
			} catch (error) {
				// If public endpoint fails, try full settings (requires can_manage_settings)
				if (error.response?.status === 403 || error.response?.status === 401) {
					try {
						return await settingsAPI.get().then((res) => res.data);
					} catch (_e) {
						// If both fail, return minimal default
						return { auto_update: false };
					}
				}
				// For other errors, return minimal default
				return { auto_update: false };
			}
		},
	});

	const { data: hostFilterOptions } = useQuery({
		queryKey: ["hostFilterOptions"],
		queryFn: () => dashboardAPI.getHostFilterOptions().then((res) => res.data),
		staleTime: 5 * 60 * 1000,
	});

	const { data: hostCounts } = useQuery({
		queryKey: ["hostCounts"],
		queryFn: () => dashboardAPI.getHostCounts().then((res) => res.data),
	});

	const { data: wsStatusSummary } = useQuery({
		queryKey: ["wsStatusSummary"],
		queryFn: () => dashboardAPI.getWsStatusSummary().then((res) => res.data),
		refetchInterval: 10000,
		staleTime: 10000,
	});

	// host_down alert config drives the WS pill amber→red threshold (seconds).
	// Falls back to 30s when no config is available.
	const { data: hostDownAlertConfig } = useQuery({
		queryKey: ["alert-config", "host_down"],
		queryFn: () =>
			alertsAPI.getAlertConfigByType("host_down").then((res) => res.data.data),
		staleTime: 5 * 60 * 1000,
		refetchOnWindowFocus: false,
	});
	const hostDownThresholdSeconds = useMemo(() => {
		const raw = hostDownAlertConfig?.metadata?.threshold;
		const parsed = Number.parseInt(raw, 10);
		return Number.isFinite(parsed) && parsed > 0 ? parsed : 30;
	}, [hostDownAlertConfig]);

	// update_interval drives the Reporting pill threshold (×1 = green→amber,
	// ×2 = amber→red). Default 60 matches the backend default and applies
	// when settings haven't loaded or the public endpoint omits the field.
	const updateIntervalMinutes = useMemo(() => {
		const raw = settings?.update_interval;
		const parsed = Number.parseInt(raw, 10);
		return Number.isFinite(parsed) && parsed > 0 ? parsed : 60;
	}, [settings]);

	// State for auto-update confirmation dialog
	const [autoUpdateDialog, setAutoUpdateDialog] = useState({
		show: false,
		hostId: null,
		hostName: null,
	});

	// Track WebSocket status for the currently loaded page.
	const [wsStatusMap, setWsStatusMap] = useState({});

	// Fetch initial WebSocket status for the current page.
	useEffect(() => {
		if (!hosts || hosts.length === 0) return;
		let cancelled = false;

		const fetchInitialStatus = async () => {
			const apiIds = hosts
				.filter((host) => host.api_id)
				.map((host) => host.api_id);

			if (apiIds.length === 0) return;

			try {
				const statusMap = await fetchWsStatusBatches(apiIds);
				if (!cancelled) {
					setWsStatusMap(statusMap);
				}
			} catch (_error) {
				// Silently handle errors
			}
		};

		fetchInitialStatus();
		return () => {
			cancelled = true;
		};
	}, [hosts]);

	// Subscribe to WebSocket status changes for the current page via polling.
	useEffect(() => {
		if (!hosts || hosts.length === 0) return;
		let cancelled = false;

		// Use polling instead of SSE to avoid connection pool issues
		// Poll every 10 seconds instead of 19 persistent connections
		const pollInterval = setInterval(() => {
			const apiIds = hosts
				.filter((host) => host.api_id)
				.map((host) => host.api_id);

			if (apiIds.length === 0) return;

			fetchWsStatusBatches(apiIds)
				.then((statusMap) => {
					if (!cancelled) {
						setWsStatusMap(statusMap);
					}
				})
				.catch(() => {
					// Silently handle errors
				});
		}, 10000); // Poll every 10 seconds

		// Cleanup function
		return () => {
			cancelled = true;
			clearInterval(pollInterval);
		};
	}, [hosts]);

	const bulkUpdateGroupMutation = useMutation({
		mutationFn: ({ hostIds, addGroupIds, removeGroupIds }) =>
			adminHostsAPI.bulkChangeGroups(hostIds, addGroupIds, removeGroupIds),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["hosts"] });
			setSelectedHosts([]);
			setShowBulkAssignModal(false);
		},
	});

	const updateFriendlyNameMutation = useMutation({
		mutationFn: ({ hostId, friendlyName }) =>
			adminHostsAPI
				.updateFriendlyName(hostId, friendlyName)
				.then((res) => res.data),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["hosts"] });
		},
	});

	const updateHostGroupsMutation = useMutation({
		mutationFn: ({ hostId, groupIds }) =>
			adminHostsAPI.updateGroups(hostId, groupIds).then((res) => res.data),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["hosts"] });
		},
	});

	const toggleAutoUpdateMutation = useMutation({
		mutationFn: ({ hostId, autoUpdate }) =>
			adminHostsAPI
				.toggleAutoUpdate(hostId, autoUpdate)
				.then((res) => res.data),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["hosts"] });
		},
	});

	// Mutation to enable global auto-update setting
	const enableGlobalAutoUpdateMutation = useMutation({
		mutationFn: () =>
			settingsAPI.update({ autoUpdate: true }).then((res) => res.data),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["settings"] });
			queryClient.invalidateQueries({ queryKey: ["serverUrl"] });
			queryClient.invalidateQueries({ queryKey: ["serverUrlCorsCheck"] });
		},
	});

	// Handle auto-update toggle with global setting check
	const handleAutoUpdateToggle = (host, newValue) => {
		// If disabling, just do it
		if (!newValue) {
			toggleAutoUpdateMutation.mutate({
				hostId: host.id,
				autoUpdate: false,
			});
			return;
		}

		// If enabling and global is OFF, show confirmation dialog
		if (!settings?.auto_update) {
			setAutoUpdateDialog({
				show: true,
				hostId: host.id,
				hostName: host.friendly_name || host.hostname,
			});
			return;
		}

		// Global is ON, just enable the host
		toggleAutoUpdateMutation.mutate({
			hostId: host.id,
			autoUpdate: true,
		});
	};

	// Handle dialog actions
	const handleEnableBoth = () => {
		// Enable global setting first, then host
		enableGlobalAutoUpdateMutation.mutate(undefined, {
			onSuccess: () => {
				toggleAutoUpdateMutation.mutate({
					hostId: autoUpdateDialog.hostId,
					autoUpdate: true,
				});
				setAutoUpdateDialog({ show: false, hostId: null, hostName: null });
			},
		});
	};

	const handleEnableHostOnly = () => {
		// Just enable the host (user acknowledges it won't work)
		toggleAutoUpdateMutation.mutate({
			hostId: autoUpdateDialog.hostId,
			autoUpdate: true,
		});
		setAutoUpdateDialog({ show: false, hostId: null, hostName: null });
	};

	const bulkDeleteMutation = useMutation({
		mutationFn: (hostIds) => adminHostsAPI.deleteBulk(hostIds),
		onSuccess: () => {
			invalidateHostScope(queryClient);
			setSelectedHosts([]);
			setShowBulkDeleteModal(false);
		},
	});

	const bulkRebootMutation = useMutation({
		mutationFn: (hostIds) =>
			adminHostsAPI
				.bulkRebootHosts(hostIds, { delayMinutes: 1 })
				.then((res) => res.data),
		onSuccess: (data) => {
			queryClient.invalidateQueries({ queryKey: ["hosts"] });
			setShowBulkRebootModal(false);
			setBulkFetchReportMessage({
				text: data?.message || `Reboot queued for ${data?.queued || 0} host(s)`,
				type: "success",
			});
			setTimeout(
				() => setBulkFetchReportMessage({ text: "", type: "success" }),
				5000,
			);
		},
		onError: (error) => {
			setBulkFetchReportMessage({
				text: error.response?.data?.error || "Failed to queue reboots",
				type: "error",
			});
			setTimeout(
				() => setBulkFetchReportMessage({ text: "", type: "error" }),
				5000,
			);
		},
	});

	const bulkFetchReportMutation = useMutation({
		mutationFn: (hostIds) =>
			adminHostsAPI.fetchReportBulk(hostIds).then((res) => res.data),
		onSuccess: (data) => {
			queryClient.invalidateQueries({ queryKey: ["hosts"] });
			// Show success message
			if (data?.successCount !== undefined) {
				const message = `Report fetch queued for ${data.successCount} of ${data.totalRequested} host${data.totalRequested !== 1 ? "s" : ""}`;
				setBulkFetchReportMessage({ text: message, type: "success" });
				// Clear message after 5 seconds
				setTimeout(
					() => setBulkFetchReportMessage({ text: "", type: "success" }),
					5000,
				);
			} else if (data?.message) {
				setBulkFetchReportMessage({ text: data.message, type: "success" });
				setTimeout(
					() => setBulkFetchReportMessage({ text: "", type: "success" }),
					5000,
				);
			}
		},
		onError: (error) => {
			const errorMsg =
				error.response?.data?.error ||
				error.response?.data?.details ||
				"Failed to fetch reports";
			setBulkFetchReportMessage({ text: errorMsg, type: "error" });
			setTimeout(
				() => setBulkFetchReportMessage({ text: "", type: "error" }),
				5000,
			);
		},
	});

	// Helper functions for bulk selection
	const handleSelectHost = (hostId) => {
		setSelectedHosts((prev) =>
			prev.includes(hostId)
				? prev.filter((id) => id !== hostId)
				: [...prev, hostId],
		);
	};

	const handleSelectAll = (hostsToSelect) => {
		const hostIdsToSelect = hostsToSelect.map((host) => host.id);
		const allSelected = hostIdsToSelect.every((id) =>
			selectedHosts.includes(id),
		);
		if (allSelected) {
			// Deselect all hosts in this group
			setSelectedHosts((prev) =>
				prev.filter((id) => !hostIdsToSelect.includes(id)),
			);
		} else {
			// Select all hosts in this group (merge with existing selections)
			setSelectedHosts((prev) => {
				const newSelection = [...prev];
				hostIdsToSelect.forEach((id) => {
					if (!newSelection.includes(id)) {
						newSelection.push(id);
					}
				});
				return newSelection;
			});
		}
	};

	const handleBulkAssign = ({ addGroupIds, removeGroupIds }) => {
		bulkUpdateGroupMutation.mutate({
			hostIds: selectedHosts,
			addGroupIds,
			removeGroupIds,
		});
	};

	const handleBulkDelete = () => {
		bulkDeleteMutation.mutate(selectedHosts);
	};

	const handleBulkFetchReport = () => {
		bulkFetchReportMutation.mutate(selectedHosts);
	};

	// The wizard works on a snapshot of the selection taken when it opens, so a
	// table refetch or page change underneath cannot change what gets patched.
	const bulkPatchMutation = useMutation({
		mutationFn: (hostIds) =>
			resolvePatchHosts(hostIds, hosts, (id) =>
				dashboardAPI.getHostDetail(id).then((res) => res.data),
			),
		onSuccess: ({ hosts: presetHosts, missing }) => {
			if (missing.length > 0) {
				toast.warning(
					`${missing.length} selected host${missing.length !== 1 ? "s no longer exist" : " no longer exists"} and will not be patched.`,
				);
			}
			if (presetHosts.length > 0) setBulkPatchHosts(presetHosts);
		},
		onError: (err) =>
			toast.error(
				`Could not load the selected hosts: ${err.response?.data?.error || err.message}`,
			),
	});

	const handleBulkPatchSuccess = (mode, info) => {
		queryClient.invalidateQueries({ queryKey: ["patching-runs"] });
		queryClient.invalidateQueries({ queryKey: ["patching-dashboard"] });
		const runs = info?.runs || [];
		const count = `${runs.length} patch run${runs.length !== 1 ? "s" : ""}`;
		if (mode === "approval") {
			toast.success(`Submitted ${count} for approval`);
			return;
		}
		if (!info?.deferred && runs.length === 1 && runs[0].immediate) {
			navigate(`/patching/runs/${runs[0].runId}`);
			return;
		}
		toast.success(`Queued ${count}. View progress in Patching.`);
	};

	// Hosts in the current selection that the agent has flagged as needing a
	// reboot. Bulk reboot only acts on these — we never reboot a host that
	// didn't ask for it, even if the operator selected it by accident. The
	// confirm modal surfaces this filtered count.
	const selectedRebootCandidates = useMemo(() => {
		if (!hosts || selectedHosts.length === 0) return [];
		const selSet = new Set(selectedHosts);
		return hosts.filter((h) => selSet.has(h.id) && h.needs_reboot === true);
	}, [hosts, selectedHosts]);
	const selectedRebootSkipped =
		selectedHosts.length - selectedRebootCandidates.length;

	// Resolve selected host IDs for filter=selected (from URL or state)
	const selectedHostIdsForFilter = useMemo(() => {
		const filter = searchParams.get("filter");
		if (filter !== "selected") return null;
		if (selectedHosts.length > 0) return selectedHosts;
		const selected = searchParams.get("selected");
		if (selected) {
			return selected.split(",").filter(Boolean);
		}
		return null;
	}, [searchParams, selectedHosts]);
	const selectedHostIdsSetForFilter = useMemo(
		() => (selectedHostIdsForFilter ? new Set(selectedHostIdsForFilter) : null),
		[selectedHostIdsForFilter],
	);

	// Table filtering and sorting logic.
	//
	// `wsStatusMap` is intentionally NOT a dep of this memo — it changes
	// every 10 s (status poll) and should only update the visible connection
	// badges, not force a table re-sort.
	const filteredAndSortedHosts = useMemo(() => {
		if (!hosts || !Array.isArray(hosts)) return [];
		if (!hostsPage.legacy) return hosts;

		const filtered = hosts.filter((host) => {
			// Search, group, os are filtered by backend - trust the result.
			// URL filter for hosts needing updates, inactive hosts, up-to-date hosts, stale hosts, reboot required, or selected hosts.
			const filter = searchParams.get("filter");
			const rebootParam = searchParams.get("reboot");
			const selectedIds =
				filter === "selected" ? selectedHostIdsForFilter : null;
			const matchesUrlFilter =
				(filter !== "needsUpdates" ||
					(host.updatesCount && host.updatesCount > 0)) &&
				(filter !== "inactive" ||
					(host.effectiveStatus || host.status) === "inactive") &&
				// "Up to date" requires package data: a host we have never received
				// packages from is unknown, not healthy. Mirrors the server predicate.
				(filter !== "upToDate" ||
					(!host.isStale &&
						host.totalPackagesCount > 0 &&
						host.updatesCount === 0)) &&
				(filter !== "awaitingData" || !host.totalPackagesCount) &&
				(filter !== "stale" || host.isStale) &&
				(filter !== "selected" ||
					(selectedIds &&
						selectedIds.length > 0 &&
						selectedHostIdsSetForFilter?.has(host.id))) &&
				(!rebootParam || host.needs_reboot === true);

			// Hide stale filter
			const matchesHideStale = !hideStale || !host.isStale;

			return matchesUrlFilter && matchesHideStale;
		});

		// Sorting
		filtered.sort((a, b) => {
			let aValue, bValue;

			switch (sortField) {
				case "friendlyName":
					aValue = a.friendly_name?.toLowerCase() || "zzz_no_name";
					bValue = b.friendly_name?.toLowerCase() || "zzz_no_name";
					break;
				case "hostname":
					aValue = a.hostname?.toLowerCase() || "zzz_no_hostname";
					bValue = b.hostname?.toLowerCase() || "zzz_no_hostname";
					break;
				case "ip":
					aValue = a.ip?.toLowerCase() || "zzz_no_ip";
					bValue = b.ip?.toLowerCase() || "zzz_no_ip";
					break;
				case "group": {
					// Handle multiple groups per host - use first group alphabetically for sorting
					const aGroups = a.host_group_memberships || [];
					const bGroups = b.host_group_memberships || [];
					if (aGroups.length === 0) {
						aValue = "zzz_ungrouped";
					} else {
						const aGroupNames = aGroups
							.map((m) => m.host_groups?.name || "")
							.filter((name) => name)
							.sort();
						aValue = aGroupNames[0] || "zzz_ungrouped";
					}
					if (bGroups.length === 0) {
						bValue = "zzz_ungrouped";
					} else {
						const bGroupNames = bGroups
							.map((m) => m.host_groups?.name || "")
							.filter((name) => name)
							.sort();
						bValue = bGroupNames[0] || "zzz_ungrouped";
					}
					break;
				}
				case "os":
					aValue = a.os_type?.toLowerCase() || "zzz_unknown";
					bValue = b.os_type?.toLowerCase() || "zzz_unknown";
					break;
				case "os_version":
					aValue = a.os_version?.toLowerCase() || "zzz_unknown";
					bValue = b.os_version?.toLowerCase() || "zzz_unknown";
					break;
				case "agent_version":
					aValue = a.agent_version?.toLowerCase() || "zzz_no_version";
					bValue = b.agent_version?.toLowerCase() || "zzz_no_version";
					break;
				case "config_version":
					aValue = a.config_version?.toLowerCase() || "zzz_no_version";
					bValue = b.config_version?.toLowerCase() || "zzz_no_version";
					break;
				case "status":
					aValue = a.effectiveStatus || a.status;
					bValue = b.effectiveStatus || b.status;
					break;
				case "updates":
					aValue = a.updatesCount || 0;
					bValue = b.updatesCount || 0;
					break;
				case "security_updates":
					aValue = a.securityUpdatesCount || 0;
					bValue = b.securityUpdatesCount || 0;
					break;
				case "needs_reboot":
					// Sort by boolean: false (0) comes before true (1)
					aValue = a.needs_reboot ? 1 : 0;
					bValue = b.needs_reboot ? 1 : 0;
					break;
				case "uptime": {
					// Prefer boot_time (TIMESTAMPTZ) when present — matches the
					// server-side dashboard.sql sort and the live uptime shown in
					// the row. Falls back to parsing the legacy system_uptime
					// TEXT only when boot_time is null (e.g. agent hasn't been
					// upgraded yet to emit boot_time).
					const bootMinutes = (bootTimeIso) => {
						if (!bootTimeIso) return null;
						const ms = Date.parse(bootTimeIso);
						if (!Number.isFinite(ms)) return null;
						const minutes = Math.max(0, (Date.now() - ms) / 60000);
						return minutes;
					};
					// Parse uptime strings like "X days, Y hours, Z minutes" into total minutes for numeric sorting
					const parseUptimeToMinutes = (uptimeStr) => {
						// Handle null, undefined, empty string, or "Unknown"
						if (
							!uptimeStr ||
							uptimeStr.trim() === "" ||
							uptimeStr.toLowerCase() === "unknown"
						) {
							return -1; // Sort invalid/missing uptime to the end
						}

						let total = 0;
						// Match patterns: "X days", "X day", "X hours", "X hour", "X minutes", "X minute"
						// Case insensitive, flexible whitespace
						const daysMatch = uptimeStr.match(/(\d+)\s+days?/i);
						const hoursMatch = uptimeStr.match(/(\d+)\s+hours?/i);
						const minutesMatch = uptimeStr.match(/(\d+)\s+minutes?/i);

						if (daysMatch) total += parseInt(daysMatch[1], 10) * 1440;
						if (hoursMatch) total += parseInt(hoursMatch[1], 10) * 60;
						if (minutesMatch) total += parseInt(minutesMatch[1], 10);

						// If no matches found, return -1 to sort to the end
						return total > 0 ? total : -1;
					};
					const aBoot = bootMinutes(a.boot_time);
					const bBoot = bootMinutes(b.boot_time);
					aValue =
						aBoot !== null ? aBoot : parseUptimeToMinutes(a.system_uptime);
					bValue =
						bBoot !== null ? bBoot : parseUptimeToMinutes(b.system_uptime);
					break;
				}
				case "last_update":
					aValue = new Date(a.last_update);
					bValue = new Date(b.last_update);
					break;
				case "ssg_version":
					aValue = a.ssg_version || "";
					bValue = b.ssg_version || "";
					break;
				case "notes":
					aValue = (a.notes || "").toLowerCase();
					bValue = (b.notes || "").toLowerCase();
					break;
				case "integrations": {
					// Sort by integration count: both=2, one=1, none=0
					const aScore =
						(a.docker_enabled ? 1 : 0) + (a.compliance_enabled ? 1 : 0);
					const bScore =
						(b.docker_enabled ? 1 : 0) + (b.compliance_enabled ? 1 : 0);
					aValue = aScore;
					bValue = bScore;
					break;
				}
				default:
					aValue = a[sortField];
					bValue = b[sortField];
			}

			if (aValue < bValue) return sortDirection === "asc" ? -1 : 1;
			if (aValue > bValue) return sortDirection === "asc" ? 1 : -1;
			return 0;
		});

		return filtered;
	}, [
		hosts,
		hostsPage.legacy,
		sortField,
		sortDirection,
		searchParams,
		hideStale,
		selectedHostIdsForFilter,
		selectedHostIdsSetForFilter,
	]);

	// Apply the tri-state Status filter (reporting / overdue / stale) and the
	// Connection filter (connected / offline) on top of the backend / legacy-mode
	// filter result. Both cross-couple each host with the live WS map so the
	// dropdowns match what the user sees in the Reporting and Connection pills.
	// Done here rather than in the predicate above so the pill colours and the
	// filter logic stay in lock-step.
	const filteredHosts = useMemo(() => {
		if (!reportingFilterActive && !connectionFilterActive) {
			return filteredAndSortedHosts;
		}
		return filteredAndSortedHosts.filter((host) => {
			// Treat missing WS data as "assume connected" so the dropdowns
			// match the pills, which use the same convention.
			const wsEntry = wsStatusMap[host.api_id];
			const wsConnectedOrUnknown =
				wsEntry === undefined || wsEntry?.connected === true;
			if (
				connectionFilterActive &&
				wsConnectedOrUnknown !== (connectionFilter === "connected")
			) {
				return false;
			}
			return (
				!reportingFilterActive ||
				deriveReportingState(
					host,
					wsConnectedOrUnknown,
					updateIntervalMinutes,
				) === statusFilter
			);
		});
	}, [
		filteredAndSortedHosts,
		reportingFilterActive,
		connectionFilterActive,
		connectionFilter,
		statusFilter,
		wsStatusMap,
		updateIntervalMinutes,
	]);

	// Pagination is derived AFTER the client-side filters so the footer count,
	// the range text and the page controls describe the rows actually rendered.
	// With no client-side filter the server already returned exactly one page and
	// this is a pass-through.
	const totalHosts = liveFilterActive ? filteredHosts.length : serverTotalHosts;
	const totalPages = Math.max(1, Math.ceil(totalHosts / pageSize));
	const visibleHosts = useMemo(() => {
		if (!liveFilterActive) return filteredHosts;
		const start = (page - 1) * pageSize;
		return filteredHosts.slice(start, start + pageSize);
	}, [filteredHosts, liveFilterActive, page, pageSize]);
	const pageStart =
		visibleHosts.length === 0
			? 0
			: (liveFilterActive ? (page - 1) * pageSize : hostsPage.offset) + 1;
	const pageEnd = pageStart === 0 ? 0 : pageStart + visibleHosts.length - 1;

	// The client-side slab is bounded, so say so rather than silently hiding
	// matches that fell outside it.
	const liveFilterTruncated =
		liveFilterActive && serverTotalHosts > LIVE_FILTER_FETCH_LIMIT;

	// Clamp out-of-range deep links (`?page=999`) and pages that empty out after
	// a delete, but only once the totals are known so a legitimate deep link is
	// not stamped down to page 1 during the first fetch.
	useEffect(() => {
		if (!hostsResponse) return;
		if (page <= totalPages) return;
		const next = new URLSearchParams(searchParams);
		if (totalPages <= 1) {
			next.delete("page");
		} else {
			next.set("page", String(totalPages));
		}
		setSearchParams(next, { replace: true });
	}, [hostsResponse, page, totalPages, searchParams, setSearchParams]);

	// Get unique OS types from hosts for dynamic dropdown
	const uniqueOsTypes = useMemo(() => {
		const distribution = hostFilterOptions?.osDistribution;
		if (Array.isArray(distribution) && distribution.length > 0) {
			return Array.from(
				new Set(distribution.map((item) => item.os_type).filter(Boolean)),
			).sort();
		}
		if (!hosts) return [];
		const osTypes = new Set();
		hosts.forEach((host) => {
			if (host.os_type) {
				osTypes.add(host.os_type);
			}
		});
		return Array.from(osTypes).sort();
	}, [hostFilterOptions, hosts]);

	// Get unique OS versions for the selected OS type (for OS version filter dropdown)
	const uniqueOsVersionsForFilter = useMemo(() => {
		const distribution = hostFilterOptions?.osDistribution;
		if (
			Array.isArray(distribution) &&
			distribution.length > 0 &&
			osFilter &&
			osFilter !== "all"
		) {
			const filterLower = osFilter.toLowerCase();
			return Array.from(
				new Set(
					distribution
						.filter((item) => item.os_type?.toLowerCase() === filterLower)
						.map((item) => item.os_version)
						.filter(Boolean),
				),
			).sort();
		}
		if (!hosts || !osFilter || osFilter === "all") return [];
		const versions = new Set();
		const filterLower = osFilter.toLowerCase();
		hosts.forEach((host) => {
			if (
				host.os_type &&
				host.os_type.toLowerCase() === filterLower &&
				host.os_version
			) {
				versions.add(host.os_version);
			}
		});
		return Array.from(versions).sort();
	}, [hostFilterOptions, hosts, osFilter]);

	// Group hosts by selected field
	const groupedHosts = useMemo(() => {
		if (groupBy === "none") {
			return { "All Hosts": visibleHosts };
		}

		const groups = {};
		visibleHosts.forEach((host) => {
			if (groupBy === "group") {
				// Handle multiple groups per host
				const memberships = host.host_group_memberships || [];
				if (memberships.length === 0) {
					// Host has no groups, add to "Ungrouped"
					if (!groups.Ungrouped) {
						groups.Ungrouped = [];
					}
					groups.Ungrouped.push(host);
				} else {
					// Host has one or more groups, add to each group
					memberships.forEach((membership) => {
						const groupName = membership.host_groups?.name || "Unknown";
						if (!groups[groupName]) {
							groups[groupName] = [];
						}
						groups[groupName].push(host);
					});
				}
			} else {
				// Other grouping types (status, os, etc.)
				let groupKey;
				switch (groupBy) {
					case "status":
						groupKey =
							(host.effectiveStatus || host.status).charAt(0).toUpperCase() +
							(host.effectiveStatus || host.status).slice(1);
						break;
					case "os":
						groupKey = host.os_type || "Unknown";
						break;
					default:
						groupKey = "All Hosts";
				}

				if (!groups[groupKey]) {
					groups[groupKey] = [];
				}
				groups[groupKey].push(host);
			}
		});

		return groups;
	}, [visibleHosts, groupBy]);

	const handleSort = (field) => {
		updateFilters({
			sort: field,
			order: sortField === field && sortDirection === "asc" ? "desc" : "asc",
		});
	};

	const getSortIcon = (field) => {
		if (sortField !== field) return <ArrowUpDown className="h-4 w-4" />;
		return sortDirection === "asc" ? (
			<ArrowUp className="h-4 w-4" />
		) : (
			<ArrowDown className="h-4 w-4" />
		);
	};

	const setPageParam = (nextPage) => {
		const next = new URLSearchParams(searchParams);
		next.set("page", String(Math.min(Math.max(nextPage, 1), totalPages)));
		setSearchParams(next);
	};

	const setPageSizeParam = (nextPageSize) => {
		localStorage.setItem(HOSTS_PAGE_SIZE_STORAGE_KEY, String(nextPageSize));
		const next = new URLSearchParams(searchParams);
		next.set("pageSize", String(nextPageSize));
		next.set("page", "1");
		setSearchParams(next);
	};

	// Column management functions (persist to server so config is shared across browsers)
	const updateColumnConfig = (newConfig) => {
		setColumnConfig(newConfig);
		localStorage.setItem("hosts-column-config", JSON.stringify(newConfig));
		const payload = newConfig.map((col) => ({
			id: col.id,
			visible: col.visible,
			order: col.order,
		}));
		userPreferencesAPI
			.update({ hosts_column_config: payload })
			.catch(() => {})
			.then(() =>
				queryClient.invalidateQueries({ queryKey: ["userPreferences"] }),
			);
	};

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
		updateColumnConfig([...default_column_config]);
	};

	// Get visible columns in order
	const visibleColumns = columnConfig
		.filter((col) => col.visible)
		.sort((a, b) => a.order - b.order);

	// Helper function to render table cell content
	const renderCellContent = (column, host) => {
		switch (column.id) {
			case "select":
				return (
					<button
						type="button"
						onClick={() => handleSelectHost(host.id)}
						className="flex items-center gap-2 hover:text-secondary-700"
					>
						{selectedHostsSet.has(host.id) ? (
							<CheckSquare className="h-4 w-4 text-primary-600" />
						) : (
							<Square className="h-4 w-4 text-secondary-400" />
						)}
					</button>
				);
			case "host":
				return (
					<InlineEdit
						value={host.friendly_name}
						onSave={(newName) =>
							updateFriendlyNameMutation.mutate({
								hostId: host.id,
								friendlyName: newName,
							})
						}
						placeholder="Enter friendly name..."
						maxLength={100}
						linkTo={`/hosts/${host.id}`}
						validate={(value) => {
							if (!value.trim()) return "Friendly name is required";
							if (value.trim().length < 1)
								return "Friendly name must be at least 1 character";
							if (value.trim().length > 100)
								return "Friendly name must be less than 100 characters";
							return null;
						}}
						className="w-full"
					/>
				);
			case "hostname":
				return (
					<div className="text-sm text-secondary-900 dark:text-white font-mono">
						{host.hostname || "N/A"}
					</div>
				);
			case "ip":
				return (
					<div className="text-sm text-secondary-900 dark:text-white">
						{host.ip || "N/A"}
					</div>
				);
			case "group": {
				// Extract group IDs from the new many-to-many structure
				const groupIds =
					host.host_group_memberships?.map(
						(membership) => membership.host_groups.id,
					) || [];
				return (
					<InlineMultiGroupEdit
						key={`${host.id}-${groupIds.join(",")}`}
						value={groupIds}
						onSave={(newGroupIds) =>
							updateHostGroupsMutation.mutate({
								hostId: host.id,
								groupIds: newGroupIds,
							})
						}
						options={hostGroups || []}
						placeholder="Select groups..."
						className="w-full"
					/>
				);
			}
			case "os":
				return (
					<div className="flex items-center gap-2 text-sm text-secondary-900 dark:text-white">
						<OSIcon osType={host.os_type} className="h-4 w-4" />
						<span>{getOSDisplayName(host.os_type)}</span>
					</div>
				);
			case "os_version":
				return (
					<div className="text-sm text-secondary-900 dark:text-white">
						{host.os_version || "N/A"}
					</div>
				);
			case "agent_version":
				return (
					<div className="flex items-center gap-1.5 text-sm text-secondary-900 dark:text-white">
						<span>{host.agent_version || "N/A"}</span>
						<AgentVersionIndicators host={host} />
					</div>
				);
			case "config_version":
				return (
					<div className="text-sm text-secondary-900 dark:text-white">
						<ConfigVersionValue host={host} emptyLabel="N/A" />
					</div>
				);
			case "auto_update":
				return (
					<div className="flex items-center gap-1">
						<InlineToggle
							value={host.auto_update}
							onSave={(autoUpdate) => handleAutoUpdateToggle(host, autoUpdate)}
							trueLabel="Yes"
							falseLabel="No"
						/>
						{/* Warning badge when global auto-update is disabled */}
						{!settings?.auto_update && host.auto_update && (
							<span
								className="text-amber-500 dark:text-amber-400"
								title="Global auto-updates disabled in Settings > Agent Updates"
							>
								<AlertTriangle className="h-4 w-4" />
							</span>
						)}
					</div>
				);
			case "ws_status": {
				const wsStatus = wsStatusMap[host.api_id];
				if (!wsStatus) {
					return (
						<span className="badge badge-secondary">
							<span className="w-2 h-2 bg-secondary-400 rounded-full mr-1.5" />
							Unknown
						</span>
					);
				}
				const seconds = wsStatus.disconnected_seconds_ago;
				// When duration is unknown (server cold-start with the agent
				// already disconnected, so the registry never recorded a
				// DisconnectedAt), treat it as past-threshold rather than
				// within-grace. Otherwise the pill is stuck on amber forever.
				const withinGrace =
					typeof seconds === "number" && seconds <= hostDownThresholdSeconds;
				// `secure` is preserved by registry.Unregister across disconnects,
				// so the protocol label stays meaningful even when offline.
				const protocol = wsStatus.secure ? "WSS" : "WS";
				let badgeClass;
				let label;
				let ariaLabel;
				let tooltipText;
				// Connection state must not be carried by colour alone (WCAG
				// 1.4.1): the icon and the label both change with the state.
				let StateIcon;
				if (wsStatus.connected) {
					badgeClass =
						"badge bg-success-100 text-success-800 dark:bg-success-900 dark:text-success-200";
					label = protocol;
					ariaLabel = "WebSocket connected";
					StateIcon = Wifi;
					tooltipText = `WebSocket connected${
						wsStatus.secure ? " (secure)" : ""
					}. Real-time control channel is active.`;
				} else if (withinGrace) {
					badgeClass =
						"badge bg-warning-100 text-warning-800 dark:bg-warning-900 dark:text-warning-200";
					label = `${protocol} reconnecting`;
					ariaLabel = "WebSocket disconnected, within grace window";
					StateIcon = WifiOff;
					tooltipText = `WebSocket disconnected (${Math.round(seconds)}s). Within the ${hostDownThresholdSeconds}s grace window, the agent may be reconnecting.`;
				} else {
					badgeClass =
						"badge bg-danger-100 text-danger-800 dark:bg-danger-900 dark:text-danger-200";
					label = `${protocol} offline`;
					ariaLabel = "WebSocket disconnected";
					StateIcon = WifiOff;
					tooltipText =
						typeof seconds === "number"
							? `WebSocket has been disconnected for ${Math.round(seconds)}s (threshold: ${hostDownThresholdSeconds}s).`
							: `WebSocket disconnected, duration unknown (likely past the ${hostDownThresholdSeconds}s threshold). The server may have restarted while the agent was already offline.`;
				}
				return (
					<Tooltip content={tooltipText}>
						<button
							type="button"
							aria-label={ariaLabel}
							className={`${badgeClass} gap-1 cursor-help focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-1`}
							onClick={(e) => e.preventDefault()}
						>
							<StateIcon className="h-3 w-3 flex-shrink-0" aria-hidden="true" />
							<span>{label}</span>
						</button>
					</Tooltip>
				);
			}
			case "integrations":
				return (
					<div className="flex items-center gap-1">
						{host.docker_enabled && (
							<span
								className="inline-flex items-center px-1.5 py-0.5 rounded text-xs font-medium bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200"
								title="Docker monitoring enabled"
							>
								<Container className="h-3 w-3" />
							</span>
						)}
						{host.compliance_enabled && (
							<span
								className="inline-flex items-center px-1.5 py-0.5 rounded text-xs font-medium bg-purple-100 text-purple-800 dark:bg-purple-900 dark:text-purple-200"
								title="Compliance scanning enabled"
							>
								<Shield className="h-3 w-3" />
							</span>
						)}
						{!host.docker_enabled && !host.compliance_enabled && (
							<span className="text-xs text-secondary-400 dark:text-white">
								-
							</span>
						)}
					</div>
				);
			case "status": {
				// Treat missing WS data as "assume connected" so a healthy
				// host doesn't flicker through "Stale" before wsStatusMap
				// loads. Aligned with HostStatusPills' wsConnectedOrUnknown.
				const wsEntry = wsStatusMap[host.api_id];
				const wsConnectedOrUnknown =
					wsEntry === undefined || wsEntry?.connected === true;
				const reportingState = deriveReportingState(
					host,
					wsConnectedOrUnknown,
					updateIntervalMinutes,
				);
				const lastUpdateRel = formatRelativeTime(host.last_update);
				let badgeClass;
				let label;
				let tooltipText;
				if (reportingState === "awaiting") {
					badgeClass =
						"badge bg-secondary-100 text-secondary-700 dark:bg-secondary-700 dark:text-secondary-200";
					label = "Awaiting report";
					tooltipText =
						"This host has been added but its agent has not sent a report yet. Install and start the agent on the host to begin monitoring.";
				} else if (reportingState === "reporting") {
					badgeClass =
						"badge bg-success-100 text-success-800 dark:bg-success-900 dark:text-success-200";
					label = "Reporting";
					tooltipText = `Agent reported recently. Last update: ${lastUpdateRel}.`;
				} else if (reportingState === "overdue") {
					badgeClass =
						"badge bg-warning-100 text-warning-800 dark:bg-warning-900 dark:text-warning-200";
					label = "Overdue";
					tooltipText = `Agent has not pushed a report yet but the WebSocket is still connected, so this is likely transient. Last update: ${lastUpdateRel}.`;
				} else {
					badgeClass =
						"badge bg-danger-100 text-danger-800 dark:bg-danger-900 dark:text-danger-200";
					label = "Stale";
					tooltipText = `Agent has not reported and the WebSocket is disconnected. Last update: ${lastUpdateRel}.`;
				}
				return (
					<Tooltip content={tooltipText}>
						<button
							type="button"
							className={`${badgeClass} cursor-help focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-1`}
							onClick={(e) => e.preventDefault()}
						>
							{label}
						</button>
					</Tooltip>
				);
			}
			case "needs_reboot":
				return (
					<div className="flex justify-center">
						{host.needs_reboot ? (
							<Tooltip content={host.reboot_reason || "Reboot required"}>
								<button
									type="button"
									className="badge bg-warning-100 text-warning-800 dark:bg-warning-900 dark:text-warning-200 gap-1 cursor-help focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-1"
									onClick={(e) => e.preventDefault()}
								>
									<RotateCcw className="h-3 w-3" />
									Required
								</button>
							</Tooltip>
						) : (
							<span className="badge bg-success-100 text-success-800 dark:bg-success-900 dark:text-success-200 gap-1">
								<CheckCircle className="h-3 w-3" />
								No
							</span>
						)}
					</div>
				);
			case "uptime": {
				const live = formatLiveUptime(host.boot_time, tickNow);
				return (
					<div className="text-sm text-secondary-900 dark:text-white">
						{live || host.system_uptime || "N/A"}
					</div>
				);
			}
			case "updates":
				return (
					<button
						type="button"
						onClick={() =>
							navigate(`/packages?host=${host.id}&filter=outdated`)
						}
						className="text-sm text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 font-medium hover:underline"
						title="View outdated packages for this host"
					>
						{host.updatesCount || 0}
					</button>
				);
			case "security_updates":
				return (
					<button
						type="button"
						onClick={() =>
							navigate(`/packages?host=${host.id}&filter=security-updates`)
						}
						className="text-sm text-red-600 hover:text-red-900 dark:text-red-400 dark:hover:text-red-300 font-medium hover:underline"
						title="View security updates for this host"
					>
						{host.securityUpdatesCount || 0}
					</button>
				);
			case "last_update":
				return (
					<div className="text-sm text-secondary-500 dark:text-white">
						{formatRelativeTime(host.last_update)}
					</div>
				);
			case "ssg_version":
				return (
					<div className="text-sm text-secondary-500 dark:text-white">
						{host.ssg_version || " -"}
					</div>
				);
			case "notes":
				return (
					<div className="text-sm text-secondary-900 dark:text-white max-w-xs">
						{host.notes ? (
							<div className="truncate" title={host.notes}>
								{host.notes}
							</div>
						) : (
							<span className="text-secondary-400 dark:text-white italic">
								No notes
							</span>
						)}
					</div>
				);
			case "actions":
				return (
					<Link
						to={`/hosts/${host.id}`}
						className="text-primary-600 hover:text-primary-900 flex items-center gap-1"
					>
						View
						<ExternalLink className="h-3 w-3" />
					</Link>
				);
			default:
				return null;
		}
	};

	const resetFilters = (changes = {}) => {
		setSearchTerm("");
		updateFilters(changes, { clear: true });
	};

	// Stats card click handlers
	const handleTotalHostsClick = () => {
		setSearchTerm("");
		setShowFilters(false);
		navigate("/hosts", { replace: true });
	};

	const handleNeedsUpdatesClick = () => {
		setShowFilters(true);
		updateFilters({ filter: "needsUpdates", status: "", reboot: "" });
	};

	const handleConnectionFilterClick = (value) => {
		setShowFilters(true);
		resetFilters({ connection: value });
	};

	if (isLoading && !hostsResponse) {
		return (
			<div className="flex items-center justify-center h-64">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	}

	if (error) {
		return (
			<div className="bg-danger-50 border border-danger-200 rounded-md p-4">
				<div className="flex">
					<AlertTriangle className="h-5 w-5 text-danger-400" />
					<div className="ml-3">
						<h3 className="text-sm font-medium text-danger-800">
							Error loading hosts
						</h3>
						<p className="text-sm text-danger-700 mt-1">
							{error.message || "Failed to load hosts"}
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
		);
	}

	return (
		<div className="min-h-0 flex flex-col md:h-[calc(100vh-var(--app-main-inset))] md:overflow-hidden">
			{/* Page Header */}
			<div className="flex items-center justify-between mb-6">
				<div>
					<h1 className="text-2xl font-semibold text-secondary-900 dark:text-white">
						Hosts
					</h1>
					<p className="text-sm text-secondary-600 dark:text-white/80 mt-1">
						Manage and monitor your connected hosts
					</p>
				</div>
				<div className="flex items-center gap-3">
					<button
						type="button"
						onClick={() => refreshHosts()}
						disabled={isRefreshing}
						className="btn-outline flex items-center justify-center p-2"
						title="Refresh hosts data"
					>
						<RefreshCw
							className={`h-4 w-4 ${isRefreshing ? "animate-spin" : ""}`}
						/>
					</button>
					<button
						type="button"
						onClick={() => setShowAddModal(true)}
						className="btn-primary flex items-center gap-2"
					>
						<Plus className="h-4 w-4" />
						Add Host
					</button>
				</div>
			</div>

			{/* Stats Summary */}
			<div className="grid grid-cols-2 sm:grid-cols-4 gap-3 sm:gap-4 mb-6">
				<button
					type="button"
					className="card p-4 cursor-pointer hover:shadow-card-hover dark:hover:shadow-card-hover-dark transition-shadow duration-200 text-left w-full"
					onClick={handleTotalHostsClick}
				>
					<div className="flex items-center">
						<Server className="h-5 w-5 text-primary-600 mr-2" />
						<div>
							<p className="text-sm text-secondary-500 dark:text-white">
								Total Hosts
							</p>
							<p className="text-xl font-semibold text-secondary-900 dark:text-white">
								{hostCounts?.total ?? totalHosts}
							</p>
						</div>
					</div>
				</button>
				<button
					type="button"
					className="card p-4 cursor-pointer hover:shadow-card-hover dark:hover:shadow-card-hover-dark transition-shadow duration-200 text-left w-full"
					onClick={handleNeedsUpdatesClick}
				>
					<div className="flex items-center">
						<Clock className="h-5 w-5 text-warning-600 mr-2" />
						<div>
							<p className="text-sm text-secondary-500 dark:text-white">
								Needs Updates
							</p>
							<p className="text-xl font-semibold text-secondary-900 dark:text-white">
								{hostCounts?.needsUpdates ??
									hosts.filter((h) => h.updatesCount > 0).length}
							</p>
						</div>
					</div>
				</button>
				<button
					type="button"
					className="card p-4 cursor-pointer hover:shadow-card-hover dark:hover:shadow-card-hover-dark transition-shadow duration-200 text-left w-full"
					onClick={() => {
						setSearchTerm("");
						navigate("/hosts?reboot=true", { replace: true });
					}}
				>
					<div className="flex items-center">
						<RotateCcw className="h-5 w-5 text-orange-600 mr-2" />
						<div>
							<p className="text-sm text-secondary-500 dark:text-white">
								Needs Reboots
							</p>
							<p className="text-xl font-semibold text-secondary-900 dark:text-white">
								{hostCounts?.needsReboot ??
									hosts.filter((h) => h.needs_reboot === true).length}
							</p>
						</div>
					</div>
				</button>
				<div className="card p-4">
					<div className="flex items-center">
						<Wifi className="h-5 w-5 text-primary-600 mr-2 shrink-0" />
						<div className="flex-1 min-w-0">
							{(() => {
								const totalForStatus = hostCounts?.total ?? 0;
								const connectedCount = wsStatusSummary?.connected ?? 0;
								const offlineCount = Math.max(
									totalForStatus - connectedCount,
									0,
								);
								return (
									<div className="flex flex-wrap items-center gap-x-2 gap-y-1">
										<button
											type="button"
											onClick={() => handleConnectionFilterClick("connected")}
											title="Click to filter hosts that are connected"
											className="flex items-center gap-1.5 rounded-md px-2 py-1 -ml-2 min-h-[44px] cursor-pointer hover:bg-secondary-100 dark:hover:bg-secondary-700 transition-colors"
										>
											<div className="w-2 h-2 bg-green-500 rounded-full shrink-0"></div>
											<span className="text-xl font-semibold text-secondary-900 dark:text-white">
												{connectedCount}
											</span>
											<span className="text-sm text-secondary-500 dark:text-white">
												Connected
											</span>
										</button>
										<button
											type="button"
											onClick={() => handleConnectionFilterClick("offline")}
											title="Click to filter hosts that are offline"
											className="flex items-center gap-1.5 rounded-md px-2 py-1 min-h-[44px] cursor-pointer hover:bg-secondary-100 dark:hover:bg-secondary-700 transition-colors"
										>
											<div className="w-2 h-2 bg-red-500 rounded-full shrink-0"></div>
											<span className="text-xl font-semibold text-secondary-900 dark:text-white">
												{offlineCount}
											</span>
											<span className="text-sm text-secondary-500 dark:text-white">
												Offline
											</span>
										</button>
									</div>
								);
							})()}
						</div>
					</div>
				</div>
			</div>

			{/* Hosts List */}
			<div className="card flex-1 flex flex-col md:overflow-hidden min-h-0">
				<div className="px-4 py-4 sm:p-4 flex-1 flex flex-col md:overflow-hidden min-h-0">
					<div className="flex flex-col sm:flex-row sm:items-center sm:justify-end gap-3 mb-4">
						{bulkFetchReportMessage.text && (
							<div
								className={`flex items-center gap-2 px-4 py-2 rounded-lg text-sm ${
									bulkFetchReportMessage.type === "success"
										? "bg-green-50 dark:bg-green-900/30 border border-green-200 dark:border-green-700 text-green-800 dark:text-green-200"
										: "bg-red-50 dark:bg-red-900/30 border border-red-200 dark:border-red-700 text-red-800 dark:text-red-200"
								}`}
							>
								{bulkFetchReportMessage.type === "success" ? (
									<CheckCircle className="h-4 w-4" />
								) : (
									<AlertTriangle className="h-4 w-4" />
								)}
								<span>{bulkFetchReportMessage.text}</span>
							</div>
						)}
						{selectedHosts.length > 0 && (
							<div className="flex flex-wrap items-center gap-2 sm:gap-3">
								<span className="text-sm text-secondary-600 dark:text-white/80 flex-shrink-0">
									{selectedHosts.length} host
									{selectedHosts.length !== 1 ? "s" : ""} selected
								</span>
								<button
									type="button"
									onClick={handleBulkFetchReport}
									disabled={bulkFetchReportMutation.isPending}
									className="btn-outline flex items-center gap-1.5 sm:gap-2 px-3 sm:px-4 py-2 min-h-[44px] text-xs sm:text-sm"
									title="Fetch reports from selected hosts"
								>
									<Download
										className={`h-4 w-4 flex-shrink-0 ${
											bulkFetchReportMutation.isPending ? "animate-spin" : ""
										}`}
									/>
									<span className="hidden sm:inline">Fetch Reports</span>
									<span className="sm:hidden">Fetch</span>
								</button>
								{canManagePatching() && hasModule("patching") && (
									<button
										type="button"
										onClick={() => bulkPatchMutation.mutate(selectedHosts)}
										disabled={bulkPatchMutation.isPending}
										className="btn-outline flex items-center gap-1.5 sm:gap-2 px-3 sm:px-4 py-2 min-h-[44px] text-xs sm:text-sm"
										title="Patch all available updates on the selected hosts"
									>
										<Wrench className="h-4 w-4 flex-shrink-0" />
										<span className="hidden sm:inline">Patch Selected</span>
										<span className="sm:hidden">Patch</span>
									</button>
								)}
								<button
									type="button"
									onClick={() => setShowBulkRebootModal(true)}
									disabled={selectedRebootCandidates.length === 0}
									className="btn-outline flex items-center gap-1.5 sm:gap-2 px-3 sm:px-4 py-2 min-h-[44px] text-xs sm:text-sm disabled:opacity-50 disabled:cursor-not-allowed"
									title={
										selectedRebootCandidates.length === 0
											? "No selected hosts are flagged as needing a reboot"
											: selectedRebootSkipped > 0
												? `Reboot ${selectedRebootCandidates.length} host${selectedRebootCandidates.length !== 1 ? "s" : ""} that need it (${selectedRebootSkipped} skipped — not flagged)`
												: `Reboot ${selectedRebootCandidates.length} host${selectedRebootCandidates.length !== 1 ? "s" : ""} that need it`
									}
								>
									<Power className="h-4 w-4 flex-shrink-0" />
									<span className="hidden sm:inline">
										Reboot
										{selectedRebootCandidates.length > 0
											? ` (${selectedRebootCandidates.length})`
											: ""}
									</span>
									<span className="sm:hidden">Reboot</span>
								</button>
								<button
									type="button"
									onClick={() => setShowBulkAssignModal(true)}
									className="btn-outline flex items-center gap-1.5 sm:gap-2 px-3 sm:px-4 py-2 min-h-[44px] text-xs sm:text-sm"
								>
									<FolderPlus className="h-4 w-4 flex-shrink-0" />
									<span className="hidden sm:inline">Assign to Group</span>
									<span className="sm:hidden">Assign</span>
								</button>
								<button
									type="button"
									onClick={() => setShowBulkDeleteModal(true)}
									className="btn-danger flex items-center gap-1.5 sm:gap-2 px-3 sm:px-4 py-2 min-h-[44px] text-xs sm:text-sm"
								>
									<Trash2 className="h-4 w-4 flex-shrink-0" />
									<span>Delete</span>
								</button>
								<button
									type="button"
									onClick={() => setSelectedHosts([])}
									className="text-xs sm:text-sm text-secondary-500 dark:text-white/70 hover:text-secondary-700 dark:hover:text-white/90 min-h-[44px] px-2"
								>
									<span className="hidden sm:inline">Clear Selection</span>
									<span className="sm:hidden">Clear</span>
								</button>
							</div>
						)}
					</div>

					{/* Table Controls */}
					<div className="mb-4 space-y-4">
						{/* Search and Filter Bar */}
						<div className="flex flex-col sm:flex-row gap-4">
							<div className="flex-1">
								<div className="relative">
									<Search className="absolute left-3 top-1/2 transform -translate-y-1/2 h-4 w-4 text-secondary-400 dark:text-white" />
									<input
										type="text"
										placeholder="Search hosts, IP addresses, or OS..."
										value={searchTerm}
										onChange={(e) => setSearchTerm(e.target.value)}
										className="pl-10 pr-4 py-2 w-full border border-secondary-300 dark:border-secondary-600 rounded-lg focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white placeholder-secondary-500 dark:placeholder-secondary-400"
									/>
								</div>
							</div>
							<div className="flex flex-wrap gap-2">
								<button
									type="button"
									onClick={() => setShowFilters(!showFilters)}
									className={`btn-outline flex items-center gap-1.5 sm:gap-2 px-2 sm:px-4 py-2 min-h-[44px] text-xs sm:text-sm ${showFilters ? "bg-primary-50 border-primary-300" : ""}`}
								>
									<Filter className="h-4 w-4 flex-shrink-0" />
									<span className="hidden sm:inline">Filters</span>
								</button>
								<button
									type="button"
									onClick={() => setShowColumnSettings(true)}
									className="btn-outline flex items-center gap-1.5 sm:gap-2 px-2 sm:px-4 py-2 min-h-[44px] text-xs sm:text-sm"
								>
									<Columns className="h-4 w-4 flex-shrink-0" />
									<span className="hidden sm:inline">Columns</span>
								</button>
								<div className="relative">
									<select
										value={groupBy}
										onChange={(e) => updateFilters({ groupBy: e.target.value })}
										className="appearance-none bg-white dark:bg-secondary-800 border-2 border-secondary-300 dark:border-secondary-600 rounded-lg px-2 py-2 pr-6 text-xs sm:text-sm focus:ring-2 focus:ring-primary-500 focus:border-primary-500 text-secondary-900 dark:text-white hover:border-secondary-400 dark:hover:border-secondary-500 transition-colors min-w-[100px] sm:min-w-[120px] min-h-[44px]"
									>
										<option value="none">No Grouping</option>
										<option value="group">By Group</option>
										<option value="status">By Status</option>
										<option value="os">By OS</option>
									</select>
									<ChevronDown className="absolute right-1 top-1/2 transform -translate-y-1/2 h-4 w-4 text-secondary-400 dark:text-white pointer-events-none" />
								</div>
								<button
									type="button"
									onClick={() => updateFilters({ hideStale: !hideStale })}
									className={`btn-outline flex items-center gap-1.5 sm:gap-2 px-2 sm:px-4 py-2 min-h-[44px] text-xs sm:text-sm ${hideStale ? "bg-primary-50 border-primary-300" : ""}`}
								>
									<AlertTriangle className="h-4 w-4 flex-shrink-0" />
									<span className="hidden sm:inline">Hide Stale</span>
								</button>
							</div>
						</div>

						{/* Advanced Filters */}
						{showFilters && (
							<div className="bg-secondary-50 dark:bg-secondary-700 p-3 sm:p-4 rounded-lg border dark:border-secondary-600">
								<div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3 sm:gap-4">
									<div>
										<label
											htmlFor={hostGroupFilterId}
											className="block text-sm font-medium text-secondary-700 dark:text-secondary-200 mb-1"
										>
											Host Group
										</label>
										<select
											id={hostGroupFilterId}
											value={groupFilter}
											onChange={(e) => updateFilters({ group: e.target.value })}
											className="w-full border border-secondary-300 dark:border-secondary-600 rounded-lg px-3 py-2.5 sm:py-2 focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white min-h-[44px]"
										>
											<option value="all">All Groups</option>
											<option value="ungrouped">Ungrouped</option>
											{hostGroups?.map((group) => (
												<option key={group.id} value={group.id}>
													{group.name}
												</option>
											))}
										</select>
									</div>
									<div>
										<label
											htmlFor={statusFilterId}
											className="block text-sm font-medium text-secondary-700 dark:text-secondary-200 mb-1"
										>
											Reporting
										</label>
										<select
											id={statusFilterId}
											value={statusFilter}
											onChange={(e) =>
												updateFilters({ status: e.target.value })
											}
											className="w-full border border-secondary-300 dark:border-secondary-600 rounded-lg px-3 py-2.5 sm:py-2 focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white min-h-[44px]"
										>
											<option value="all">All</option>
											<option value="reporting">Reporting</option>
											<option value="overdue">Overdue</option>
											<option value="stale">Stale</option>
											<option value="awaiting">Awaiting report</option>
										</select>
									</div>
									<div>
										<label
											htmlFor={connectionFilterId}
											className="block text-sm font-medium text-secondary-700 dark:text-secondary-200 mb-1"
										>
											Connection
										</label>
										<select
											id={connectionFilterId}
											value={connectionFilter}
											onChange={(e) =>
												updateFilters({ connection: e.target.value })
											}
											className="w-full border border-secondary-300 dark:border-secondary-600 rounded-lg px-3 py-2.5 sm:py-2 focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white min-h-[44px]"
										>
											<option value="all">All</option>
											<option value="connected">Connected</option>
											<option value="offline">Offline</option>
										</select>
									</div>
									<div>
										<label
											htmlFor={osFilterId}
											className="block text-sm font-medium text-secondary-700 dark:text-secondary-200 mb-1"
										>
											Operating System
										</label>
										<select
											id={osFilterId}
											value={osFilter}
											onChange={(e) =>
												updateFilters({
													osFilter: e.target.value,
													osVersionFilter: "",
												})
											}
											className="w-full border border-secondary-300 dark:border-secondary-600 rounded-lg px-3 py-2.5 sm:py-2 focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white min-h-[44px]"
										>
											<option value="all">All OS</option>
											{uniqueOsTypes.map((osType) => (
												<option key={osType} value={osType.toLowerCase()}>
													{osType}
												</option>
											))}
										</select>
									</div>
									{osFilter &&
										osFilter !== "all" &&
										(uniqueOsVersionsForFilter.length > 0 ||
											(osVersionFilter && osVersionFilter !== "all")) && (
											<div>
												<label
													htmlFor={osVersionFilterId}
													className="block text-sm font-medium text-secondary-700 dark:text-secondary-200 mb-1"
												>
													OS Version
												</label>
												<select
													id={osVersionFilterId}
													value={osVersionFilter}
													onChange={(e) =>
														updateFilters({ osVersionFilter: e.target.value })
													}
													className="w-full border border-secondary-300 dark:border-secondary-600 rounded-lg px-3 py-2.5 sm:py-2 focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white min-h-[44px]"
												>
													<option value="all">All Versions</option>
													{(osVersionFilter &&
													osVersionFilter !== "all" &&
													!uniqueOsVersionsForFilter.includes(osVersionFilter)
														? [osVersionFilter, ...uniqueOsVersionsForFilter]
														: uniqueOsVersionsForFilter
													).map((ver) => (
														<option key={ver} value={ver}>
															{ver}
														</option>
													))}
												</select>
											</div>
										)}
									<div className="flex items-end">
										<button
											type="button"
											onClick={() => resetFilters()}
											className="btn-outline w-full min-h-[44px]"
										>
											Clear Filters
										</button>
									</div>
								</div>
							</div>
						)}
					</div>

					{liveFilterTruncated && (
						<div className="mb-4 flex items-start gap-2 rounded-md border border-warning-200 dark:border-warning-700 bg-warning-50 dark:bg-warning-900 p-3">
							<AlertTriangle className="h-4 w-4 flex-shrink-0 mt-0.5 text-warning-600 dark:text-warning-300" />
							<p className="text-sm text-warning-800 dark:text-warning-200">
								The Reporting and Connection filters are applied to the first{" "}
								{LIVE_FILTER_FETCH_LIMIT.toLocaleString()} hosts only, out of{" "}
								{serverTotalHosts.toLocaleString()} matching your other filters.
								Narrow the search, group or OS filters to cover every host.
							</p>
						</div>
					)}

					<div className="flex-1 md:overflow-hidden">
						{!hosts || hosts.length === 0 ? (
							<div className="text-center py-8">
								<Server className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
								<p className="text-secondary-500">No hosts registered yet</p>
								<p className="text-sm text-secondary-400 mt-2">
									Click "Add Host" to manually register a new host and get API
									credentials
								</p>
							</div>
						) : visibleHosts.length === 0 ? (
							<div className="text-center py-8">
								<Search className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
								<p className="text-secondary-500">
									No hosts match your current filters
								</p>
								<p className="text-sm text-secondary-400 mt-2">
									Try adjusting your search terms or filters to see more results
								</p>
							</div>
						) : (
							<div className="md:h-full overflow-auto">
								<div className="space-y-6">
									{Object.entries(groupedHosts).map(
										([groupName, groupHosts]) => (
											<div key={groupName} className="space-y-3">
												{/* Group Header */}
												{groupBy !== "none" && (
													<div className="flex items-center justify-between bg-secondary-100 dark:bg-secondary-700 px-4 py-2 rounded-lg">
														<h3 className="text-sm font-medium text-secondary-900 dark:text-white">
															{groupName} ({groupHosts.length})
														</h3>
													</div>
												)}

												{/* Mobile Card Layout */}
												<div className="md:hidden space-y-3">
													{groupHosts.map((host) => {
														const isInactive =
															(host.effectiveStatus || host.status) ===
															"inactive";
														const isSelected = selectedHostsSet.has(host.id);
														const wsStatus = wsStatusMap[host.api_id];
														const groupIds =
															host.host_group_memberships?.map(
																(membership) => membership.host_groups.id,
															) || [];
														const groups =
															hostGroups?.filter((g) =>
																groupIds.includes(g.id),
															) || [];

														return (
															<div
																key={host.id}
																className={`card p-4 space-y-3 ${
																	isSelected
																		? "ring-2 ring-primary-500 bg-primary-50 dark:bg-primary-900/20"
																		: isInactive
																			? "bg-red-50 dark:bg-red-900/20"
																			: ""
																}`}
															>
																{/* Header with select and main info */}
																<div className="flex items-start justify-between gap-3">
																	<div className="flex items-center gap-2 flex-1 min-w-0">
																		{visibleColumns.some(
																			(col) => col.id === "select",
																		) && (
																			<button
																				type="button"
																				onClick={() =>
																					handleSelectHost(host.id)
																				}
																				className="flex-shrink-0 min-w-[44px] min-h-[44px] flex items-center justify-center"
																			>
																				{isSelected ? (
																					<CheckSquare className="h-5 w-5 text-primary-600" />
																				) : (
																					<Square className="h-5 w-5 text-secondary-400" />
																				)}
																			</button>
																		)}
																		<div className="flex-1 min-w-0">
																			{visibleColumns.some(
																				(col) => col.id === "host",
																			) && (
																				<Link
																					to={`/hosts/${host.id}`}
																					className="text-base font-semibold text-secondary-900 dark:text-white hover:text-primary-600 dark:hover:text-primary-400 block truncate"
																				>
																					{host.friendly_name || "Unnamed Host"}
																				</Link>
																			)}
																			{visibleColumns.some(
																				(col) => col.id === "hostname",
																			) &&
																				host.hostname && (
																					<div className="text-sm text-secondary-500 dark:text-white font-mono truncate">
																						{host.hostname}
																					</div>
																				)}
																		</div>
																	</div>
																	{visibleColumns.some(
																		(col) => col.id === "actions",
																	) && (
																		<Link
																			to={`/hosts/${host.id}`}
																			className="btn-primary text-sm px-3 py-2 min-h-[44px] flex items-center gap-1 flex-shrink-0"
																		>
																			View
																			<ExternalLink className="h-4 w-4" />
																		</Link>
																	)}
																</div>

																{/* OS + status pills */}
																<div className="flex items-center justify-between gap-2 flex-wrap">
																	{visibleColumns.some(
																		(col) => col.id === "os",
																	) && (
																		<div className="flex items-center gap-2 text-sm">
																			<OSIcon
																				osType={host.os_type}
																				className="h-4 w-4"
																			/>
																			<span className="text-secondary-700 dark:text-white">
																				{getOSDisplayName(host.os_type)}
																			</span>
																		</div>
																	)}
																	<HostStatusPills
																		host={host}
																		wsStatus={wsStatus}
																		hostDownThresholdSeconds={
																			hostDownThresholdSeconds
																		}
																		updateIntervalMinutes={
																			updateIntervalMinutes
																		}
																		compact
																	/>
																</div>

																{(visibleColumns.some(
																	(col) => col.id === "config_version",
																) ||
																	hasConfigVersionMismatch(host) ||
																	hasHostIdMismatch(host) ||
																	hasIdentityConflict(host)) && (
																	<div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
																		<div className="flex items-center gap-1.5">
																			<span className="text-secondary-500 dark:text-white">
																				Agent:
																			</span>
																			<span className="text-secondary-700 dark:text-white">
																				{host.agent_version || "N/A"}
																			</span>
																			<AgentVersionIndicators host={host} />
																		</div>
																		{visibleColumns.some(
																			(col) => col.id === "config_version",
																		) && (
																			<div className="flex items-center gap-1.5">
																				<span className="text-secondary-500 dark:text-white">
																					Config:
																				</span>
																				<span className="text-secondary-700 dark:text-white">
																					<ConfigVersionValue
																						host={host}
																						emptyLabel="N/A"
																					/>
																				</span>
																			</div>
																		)}
																	</div>
																)}

																{/* Group info */}
																<div className="flex flex-wrap items-center gap-3 text-sm">
																	{visibleColumns.some(
																		(col) => col.id === "group",
																	) &&
																		groups.length > 0 && (
																			<div className="flex items-center gap-1 flex-wrap">
																				<span className="text-secondary-500 dark:text-white">
																					Groups:
																				</span>
																				{groups.map((g, idx) => (
																					<span
																						key={g.id}
																						className="text-secondary-700 dark:text-white"
																					>
																						{g.name}
																						{idx < groups.length - 1 ? "," : ""}
																					</span>
																				))}
																			</div>
																		)}
																</div>

																{/* Updates info */}
																<div className="flex items-center gap-4 pt-2 border-t border-secondary-200 dark:border-secondary-600">
																	{visibleColumns.some(
																		(col) => col.id === "updates",
																	) && (
																		<button
																			type="button"
																			onClick={() =>
																				navigate(
																					`/packages?host=${host.id}&filter=outdated`,
																				)
																			}
																			className="text-sm text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 font-medium min-h-[44px] flex items-center"
																		>
																			{host.updatesCount || 0} Updates
																		</button>
																	)}
																	{visibleColumns.some(
																		(col) => col.id === "security_updates",
																	) && (
																		<button
																			type="button"
																			onClick={() =>
																				navigate(
																					`/packages?host=${host.id}&filter=security-updates`,
																				)
																			}
																			className="text-sm text-danger-600 hover:text-danger-700 dark:text-danger-400 dark:hover:text-danger-300 font-medium min-h-[44px] flex items-center"
																		>
																			{host.securityUpdatesCount || 0} Security
																		</button>
																	)}
																	{visibleColumns.some(
																		(col) => col.id === "last_update",
																	) && (
																		<div className="text-xs text-secondary-500 dark:text-white ml-auto">
																			Updated{" "}
																			{formatRelativeTime(host.last_update)}
																		</div>
																	)}
																</div>
															</div>
														);
													})}
												</div>

												{/* Desktop Table Layout */}
												<div className="hidden md:block">
													<table className="w-full divide-y divide-secondary-200 dark:divide-secondary-600">
														<thead className="bg-secondary-50 dark:bg-secondary-700">
															<tr>
																{visibleColumns.map((column) => (
																	<th
																		key={column.id}
																		className="px-3 sm:px-4 py-2 text-center text-xs font-medium text-secondary-500 dark:text-white uppercase tracking-wider whitespace-nowrap"
																	>
																		{column.id === "select" ? (
																			<button
																				type="button"
																				onClick={() =>
																					handleSelectAll(groupHosts)
																				}
																				className="flex items-center gap-2 hover:text-secondary-700"
																			>
																				{groupHosts.every((host) =>
																					selectedHostsSet.has(host.id),
																				) ? (
																					<CheckSquare className="h-4 w-4" />
																				) : (
																					<Square className="h-4 w-4" />
																				)}
																			</button>
																		) : column.id === "host" ? (
																			<button
																				type="button"
																				onClick={() =>
																					handleSort("friendlyName")
																				}
																				className="flex items-center gap-2 hover:text-secondary-700"
																			>
																				{column.label}
																				{getSortIcon("friendlyName")}
																			</button>
																		) : column.id === "hostname" ? (
																			<button
																				type="button"
																				onClick={() => handleSort("hostname")}
																				className="flex items-center gap-2 hover:text-secondary-700"
																			>
																				{column.label}
																				{getSortIcon("hostname")}
																			</button>
																		) : column.id === "ip" ? (
																			<button
																				type="button"
																				onClick={() => handleSort("ip")}
																				className="flex items-center gap-2 hover:text-secondary-700"
																			>
																				{column.label}
																				{getSortIcon("ip")}
																			</button>
																		) : column.id === "group" ? (
																			<button
																				type="button"
																				onClick={() => handleSort("group")}
																				className="flex items-center gap-2 hover:text-secondary-700"
																			>
																				{column.label}
																				{getSortIcon("group")}
																			</button>
																		) : column.id === "os" ? (
																			<button
																				type="button"
																				onClick={() => handleSort("os")}
																				className="flex items-center gap-2 hover:text-secondary-700"
																			>
																				{column.label}
																				{getSortIcon("os")}
																			</button>
																		) : column.id === "os_version" ? (
																			<button
																				type="button"
																				onClick={() => handleSort("os_version")}
																				className="flex items-center gap-2 hover:text-secondary-700"
																			>
																				{column.label}
																				{getSortIcon("os_version")}
																			</button>
																		) : column.id === "agent_version" ? (
																			<button
																				type="button"
																				onClick={() =>
																					handleSort("agent_version")
																				}
																				className="flex items-center gap-2 hover:text-secondary-700"
																			>
																				{column.label}
																				{getSortIcon("agent_version")}
																			</button>
																		) : column.id === "config_version" ? (
																			<button
																				type="button"
																				onClick={() =>
																					handleSort("config_version")
																				}
																				className="flex items-center gap-2 hover:text-secondary-700"
																			>
																				{column.label}
																				{getSortIcon("config_version")}
																			</button>
																		) : column.id === "auto_update" ? (
																			<div className="flex items-center gap-2 font-normal text-xs text-secondary-500 dark:text-white normal-case tracking-wider">
																				{column.label}
																			</div>
																		) : column.id === "ws_status" ? (
																			<div className="flex items-center gap-2 font-normal text-xs text-secondary-500 dark:text-white normal-case tracking-wider">
																				<Wifi className="h-3 w-3" />
																				{column.label}
																			</div>
																		) : column.id === "integrations" ? (
																			<button
																				type="button"
																				onClick={() =>
																					handleSort("integrations")
																				}
																				className="flex items-center gap-2 hover:text-secondary-700 font-normal text-xs text-secondary-500 dark:text-white normal-case tracking-wider"
																			>
																				{column.label}
																				{getSortIcon("integrations")}
																			</button>
																		) : column.id === "status" ? (
																			<button
																				type="button"
																				onClick={() => handleSort("status")}
																				className="flex items-center gap-2 hover:text-secondary-700"
																			>
																				{column.label}
																				{getSortIcon("status")}
																			</button>
																		) : column.id === "updates" ? (
																			<button
																				type="button"
																				onClick={() => handleSort("updates")}
																				className="flex items-center gap-2 hover:text-secondary-700"
																			>
																				{column.label}
																				{getSortIcon("updates")}
																			</button>
																		) : column.id === "security_updates" ? (
																			<button
																				type="button"
																				onClick={() =>
																					handleSort("security_updates")
																				}
																				className="flex items-center gap-2 hover:text-secondary-700"
																			>
																				{column.label}
																				{getSortIcon("security_updates")}
																			</button>
																		) : column.id === "needs_reboot" ? (
																			<button
																				type="button"
																				onClick={() =>
																					handleSort("needs_reboot")
																				}
																				className="flex items-center gap-2 hover:text-secondary-700"
																			>
																				{column.label}
																				{getSortIcon("needs_reboot")}
																			</button>
																		) : column.id === "uptime" ? (
																			<button
																				type="button"
																				onClick={() => handleSort("uptime")}
																				className="flex items-center gap-2 hover:text-secondary-700 normal-case"
																			>
																				{column.label}
																				{getSortIcon("uptime")}
																			</button>
																		) : column.id === "last_update" ? (
																			<button
																				type="button"
																				onClick={() =>
																					handleSort("last_update")
																				}
																				className="flex items-center gap-2 hover:text-secondary-700"
																			>
																				{column.label}
																				{getSortIcon("last_update")}
																			</button>
																		) : (
																			column.label
																		)}
																	</th>
																))}
															</tr>
														</thead>
														<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
															{groupHosts.map((host) => {
																const isInactive =
																	(host.effectiveStatus || host.status) ===
																	"inactive";
																const isSelected = selectedHostsSet.has(
																	host.id,
																);

																let rowClasses =
																	"hover:bg-secondary-50 dark:hover:bg-secondary-700";

																if (isSelected) {
																	rowClasses +=
																		" bg-primary-50 dark:bg-primary-600";
																} else if (isInactive) {
																	rowClasses += " bg-red-50 dark:bg-red-900/20";
																}

																return (
																	<tr key={host.id} className={rowClasses}>
																		{visibleColumns.map((column) => (
																			<td
																				key={column.id}
																				className="px-3 sm:px-4 py-2 whitespace-nowrap text-center"
																			>
																				{renderCellContent(column, host)}
																			</td>
																		))}
																	</tr>
																);
															})}
														</tbody>
													</table>
												</div>
											</div>
										),
									)}
								</div>
							</div>
						)}
					</div>
					{!hostsPage.legacy && (
						<div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-3 mt-4 pt-4 border-t border-secondary-200 dark:border-secondary-600">
							<div className="flex flex-col sm:flex-row sm:items-center gap-3 sm:gap-4">
								<div className="flex items-center gap-2">
									<span className="text-sm text-secondary-700 dark:text-white">
										Rows per page:
									</span>
									<select
										value={pageSize}
										onChange={(e) =>
											setPageSizeParam(Number.parseInt(e.target.value, 10))
										}
										className="text-sm border border-secondary-300 dark:border-secondary-600 rounded px-2 py-1 bg-white dark:bg-secondary-700 text-secondary-900 dark:text-white min-h-[36px]"
									>
										{HOSTS_PAGE_SIZE_OPTIONS.map((size) => (
											<option key={size} value={size}>
												{size}
											</option>
										))}
									</select>
								</div>
								<span className="text-sm text-secondary-700 dark:text-white">
									{pageStart}-{pageEnd} of {totalHosts}
								</span>
							</div>
							<div className="flex items-center gap-2">
								<button
									type="button"
									onClick={() => setPageParam(page - 1)}
									disabled={page <= 1}
									className="p-2 rounded border border-secondary-300 dark:border-secondary-600 hover:bg-secondary-100 dark:hover:bg-secondary-600 disabled:opacity-50 disabled:cursor-not-allowed"
									aria-label="Previous hosts page"
								>
									<ChevronLeft className="h-4 w-4" />
								</button>
								<span className="text-sm text-secondary-700 dark:text-white">
									Page {page} of {totalPages}
								</span>
								<button
									type="button"
									onClick={() => setPageParam(page + 1)}
									disabled={page >= totalPages}
									className="p-2 rounded border border-secondary-300 dark:border-secondary-600 hover:bg-secondary-100 dark:hover:bg-secondary-600 disabled:opacity-50 disabled:cursor-not-allowed"
									aria-label="Next hosts page"
								>
									<ChevronRight className="h-4 w-4" />
								</button>
							</div>
						</div>
					)}
				</div>
			</div>

			{/* Modals */}
			<AddHostWizard
				isOpen={showAddModal}
				onClose={() => setShowAddModal(false)}
				onSuccess={() => queryClient.invalidateQueries({ queryKey: ["hosts"] })}
			/>

			{/* Bulk Assign Modal */}
			{showBulkAssignModal && (
				<BulkAssignModal
					selectedHosts={selectedHosts}
					hosts={hosts}
					onClose={() => {
						bulkUpdateGroupMutation.reset();
						setShowBulkAssignModal(false);
					}}
					onAssign={handleBulkAssign}
					isLoading={bulkUpdateGroupMutation.isPending}
					error={bulkUpdateGroupMutation.error}
				/>
			)}

			{/* Bulk Delete Modal */}
			{showBulkDeleteModal && (
				<BulkDeleteModal
					selectedHosts={selectedHosts}
					hosts={hosts}
					onClose={() => setShowBulkDeleteModal(false)}
					onDelete={handleBulkDelete}
					isLoading={bulkDeleteMutation.isPending}
				/>
			)}

			{/* Bulk Patch Wizard (patch_all across the selected hosts) */}
			{bulkPatchHosts && (
				<PatchWizard
					isOpen
					onClose={() => setBulkPatchHosts(null)}
					mode="trigger"
					patchType="patch_all"
					lockHosts
					presetHosts={bulkPatchHosts}
					onSuccess={handleBulkPatchSuccess}
				/>
			)}

			{/* Bulk Reboot Confirm Modal */}
			{showBulkRebootModal && (
				<div className="fixed inset-0 bg-black/50 flex items-center justify-center z-50">
					<div className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-md w-full mx-4 overflow-hidden">
						<div className="p-6">
							<div className="flex items-start gap-4">
								<div className="flex-shrink-0 w-10 h-10 rounded-full bg-orange-100 dark:bg-orange-900/30 flex items-center justify-center">
									<Power className="h-5 w-5 text-orange-600 dark:text-orange-400" />
								</div>
								<div className="flex-1">
									<h3 className="text-lg font-semibold text-secondary-900 dark:text-white mb-2">
										Reboot {selectedRebootCandidates.length} host
										{selectedRebootCandidates.length !== 1 ? "s" : ""}?
									</h3>
									<p className="text-sm text-secondary-600 dark:text-white/80 mb-3">
										Each agent will run <code>shutdown -r +1</code> (one minute
										warning). The hosts will be unreachable for a few minutes.
										Only hosts flagged as needing a reboot are included.
									</p>
									{selectedRebootSkipped > 0 && (
										<p className="text-xs text-amber-600 dark:text-amber-400 mb-3">
											{selectedRebootSkipped} selected host
											{selectedRebootSkipped !== 1 ? "s" : ""} not flagged as
											needing reboot, will be skipped.
										</p>
									)}
									<div className="max-h-40 overflow-y-auto text-xs font-mono text-secondary-700 dark:text-white/70 border border-secondary-200 dark:border-secondary-600 rounded p-2 mb-4">
										{selectedRebootCandidates.map((h) => (
											<div key={h.id}>
												{h.friendly_name || h.hostname || h.id}
											</div>
										))}
									</div>
								</div>
							</div>
							<div className="flex justify-end gap-2">
								<button
									type="button"
									onClick={() => setShowBulkRebootModal(false)}
									disabled={bulkRebootMutation.isPending}
									className="btn-outline px-4 py-2"
								>
									Cancel
								</button>
								<button
									type="button"
									onClick={() =>
										bulkRebootMutation.mutate(
											selectedRebootCandidates.map((h) => h.id),
										)
									}
									disabled={bulkRebootMutation.isPending}
									className="btn-danger px-4 py-2"
								>
									{bulkRebootMutation.isPending
										? "Queueing..."
										: `Reboot ${selectedRebootCandidates.length}`}
								</button>
							</div>
						</div>
					</div>
				</div>
			)}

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

			{/* Auto-Update Confirmation Dialog */}
			{autoUpdateDialog.show && (
				<ModalPortal>
					<div className="fixed inset-0 bg-black/50 flex items-center justify-center z-[120]">
						<div className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-md w-full mx-4 overflow-hidden">
							<div className="p-6">
								<div className="flex items-start gap-4">
									<div className="flex-shrink-0 w-10 h-10 rounded-full bg-amber-100 dark:bg-amber-900/30 flex items-center justify-center">
										<AlertTriangle className="h-5 w-5 text-amber-600 dark:text-amber-400" />
									</div>
									<div className="flex-1">
										<h3 className="text-lg font-semibold text-secondary-900 dark:text-white">
											Global Auto-Updates Disabled
										</h3>
										<p className="mt-2 text-sm text-secondary-600 dark:text-white">
											The master auto-update setting is currently{" "}
											<strong>disabled</strong> in Settings &gt; Agent Updates.
										</p>
										<p className="mt-2 text-sm text-secondary-600 dark:text-white">
											Enabling auto-update for{" "}
											<strong>{autoUpdateDialog.hostName}</strong> won't take
											effect until global auto-updates are enabled.
										</p>
									</div>
								</div>
							</div>
							<div className="bg-secondary-50 dark:bg-secondary-700/50 px-6 py-4 flex flex-col sm:flex-row gap-3 sm:justify-end">
								<button
									type="button"
									onClick={() =>
										setAutoUpdateDialog({
											show: false,
											hostId: null,
											hostName: null,
										})
									}
									className="px-4 py-2 text-sm font-medium text-secondary-700 dark:text-secondary-200 bg-white dark:bg-secondary-600 border border-secondary-300 dark:border-secondary-500 rounded-md hover:bg-secondary-50 dark:hover:bg-secondary-500 transition-colors"
								>
									Cancel
								</button>
								<button
									type="button"
									onClick={handleEnableHostOnly}
									className="px-4 py-2 text-sm font-medium text-secondary-700 dark:text-secondary-200 bg-white dark:bg-secondary-600 border border-secondary-300 dark:border-secondary-500 rounded-md hover:bg-secondary-50 dark:hover:bg-secondary-500 transition-colors"
								>
									Enable Host Only
								</button>
								<button
									type="button"
									onClick={handleEnableBoth}
									disabled={enableGlobalAutoUpdateMutation.isPending}
									className="px-4 py-2 text-sm font-medium text-white bg-primary-600 rounded-md hover:bg-primary-700 transition-colors disabled:opacity-50 disabled:cursor-not-allowed"
								>
									{enableGlobalAutoUpdateMutation.isPending
										? "Enabling..."
										: "Enable Both"}
								</button>
							</div>
						</div>
					</div>
				</ModalPortal>
			)}
		</div>
	);
};

// Bulk Assign Modal Component
const BulkAssignModal = ({
	selectedHosts,
	hosts,
	onClose,
	onAssign,
	isLoading,
	error,
}) => {
	// Group id -> checked, only for the groups the user clicked.
	const [choices, setChoices] = useState({});
	const memberCounts = useMemo(
		() => countGroupMembers(hosts, selectedHosts),
		[hosts, selectedHosts],
	);
	const selectedLoaded = hosts.filter((host) =>
		selectedHosts.includes(host.id),
	);
	const loadedCount = selectedLoaded.length;
	const checkState = (groupId) =>
		groupCheckState(
			groupId,
			memberCounts,
			selectedHosts.length,
			choices,
			loadedCount,
		);

	// Fetch host groups for selection
	const { data: hostGroups } = useQuery({
		queryKey: ["hostGroups"],
		queryFn: () => hostGroupsAPI.list().then((res) => res.data),
	});

	const handleSubmit = (e) => {
		e.preventDefault();
		onAssign(
			bulkGroupChanges(
				memberCounts,
				selectedHosts.length,
				choices,
				loadedCount,
			),
		);
	};

	// A mixed group becomes checked on the first click.
	const toggleGroup = (groupId) => {
		const checked = checkState(groupId) !== true;
		setChoices((prev) => ({ ...prev, [groupId]: checked }));
	};

	const modal = (
		<div className="fixed inset-0 bg-black bg-opacity-50 flex items-center justify-center z-[120]">
			<div className="bg-white dark:bg-secondary-800 rounded-lg p-6 w-full max-w-md">
				<div className="flex justify-between items-center mb-4">
					<h3 className="text-lg font-semibold text-secondary-900 dark:text-white">
						Assign to Host Groups
					</h3>
					<button
						type="button"
						onClick={onClose}
						className="text-secondary-400 hover:text-secondary-600 dark:text-white dark:hover:text-secondary-100"
					>
						<X className="h-5 w-5" />
					</button>
				</div>

				<div className="mb-4">
					<p className="text-sm text-secondary-600 dark:text-white mb-2">
						Assigning {selectedHosts.length} host
						{selectedHosts.length !== 1 ? "s" : ""}:
					</p>
					<div className="max-h-32 overflow-y-auto bg-secondary-50 dark:bg-secondary-700 rounded-md p-3">
						{selectedLoaded.map((host) => (
							<div
								key={host.id}
								className="text-sm text-secondary-700 dark:text-white"
							>
								• {host.friendly_name}
							</div>
						))}
						{loadedCount < selectedHosts.length && (
							<div className="text-sm text-secondary-700 dark:text-white">
								and {selectedHosts.length - loadedCount} not on this page
							</div>
						)}
					</div>
				</div>

				<form onSubmit={handleSubmit} className="space-y-4">
					<div>
						<span className="block text-sm font-medium text-secondary-700 dark:text-secondary-200 mb-3">
							Host Groups
						</span>
						<div className="space-y-2 max-h-48 overflow-y-auto">
							{/* Host Group Options */}
							{hostGroups?.map((group) => (
								<label
									key={group.id}
									className={`flex items-center gap-3 p-3 border-2 rounded-lg transition-all duration-200 cursor-pointer ${
										checkState(group.id) !== false
											? "border-primary-500 bg-primary-50 dark:bg-primary-900/30"
											: "border-secondary-300 dark:border-secondary-600 bg-white dark:bg-secondary-700 hover:border-secondary-400 dark:hover:border-secondary-500"
									}`}
								>
									<input
										type="checkbox"
										checked={checkState(group.id) === true}
										ref={(el) => {
											if (el)
												el.indeterminate = checkState(group.id) === "mixed";
										}}
										onChange={() => toggleGroup(group.id)}
										className="w-4 h-4 text-primary-600 bg-gray-100 border-gray-300 rounded focus:ring-primary-500 dark:focus:ring-primary-600 dark:ring-offset-gray-800 focus:ring-2 dark:bg-gray-700 dark:border-gray-600"
									/>
									<div className="flex items-center gap-2 flex-1">
										{group.color && (
											<div
												className="w-3 h-3 rounded-full border border-secondary-300 dark:border-secondary-500 flex-shrink-0"
												style={{ backgroundColor: group.color }}
											></div>
										)}
										<div className="text-sm font-medium text-secondary-700 dark:text-secondary-200">
											{group.name}
										</div>
									</div>
								</label>
							))}
						</div>
						<p className="mt-2 text-sm text-secondary-500 dark:text-white">
							Checked groups are added to every selected host and unchecked ones
							removed. A partly checked group is in some of the hosts, or may be
							when some are not on this page, and stays as it is unless you
							click it.
						</p>
					</div>

					{error && (
						<p
							role="alert"
							className="text-sm text-danger-600 dark:text-danger-400"
						>
							{error.response?.data?.error || "Failed to update host groups"}
						</p>
					)}

					<div className="flex justify-end gap-3 pt-4">
						<button
							type="button"
							onClick={onClose}
							className="btn-outline"
							disabled={isLoading}
						>
							Cancel
						</button>
						<button type="submit" className="btn-primary" disabled={isLoading}>
							{isLoading ? "Assigning..." : "Assign to Groups"}
						</button>
					</div>
				</form>
			</div>
		</div>
	);

	return <ModalPortal>{modal}</ModalPortal>;
};

// Bulk Delete Modal Component
const BulkDeleteModal = ({
	selectedHosts,
	hosts,
	onClose,
	onDelete,
	isLoading,
}) => {
	const selectedHostNames = hosts
		.filter((host) => selectedHosts.includes(host.id))
		.map((host) => host.friendly_name || host.hostname || host.id);

	const handleSubmit = (e) => {
		e.preventDefault();
		onDelete();
	};

	const modal = (
		<div className="fixed inset-0 bg-black bg-opacity-50 flex items-center justify-center z-[120]">
			<div className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-md w-full mx-4">
				<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600">
					<div className="flex items-center justify-between">
						<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
							Delete Hosts
						</h3>
						<button
							type="button"
							onClick={onClose}
							className="text-secondary-400 hover:text-secondary-600 dark:text-white dark:hover:text-secondary-300"
							disabled={isLoading}
						>
							<X className="h-5 w-5" />
						</button>
					</div>
				</div>

				<div className="px-6 py-4">
					<div className="mb-4">
						<div className="flex items-center gap-2 mb-3">
							<AlertTriangle className="h-5 w-5 text-danger-600" />
							<h4 className="text-sm font-medium text-danger-800 dark:text-danger-200">
								Warning: This action cannot be undone
							</h4>
						</div>
						<p className="text-sm text-secondary-600 dark:text-white mb-4">
							You are about to permanently delete {selectedHosts.length} host
							{selectedHosts.length !== 1 ? "s" : ""}. This will remove all host
							data, including package information, update history, and API
							credentials.
						</p>
					</div>

					<div className="mb-4">
						<p className="text-sm text-secondary-600 dark:text-white mb-2">
							Hosts to be deleted:
						</p>
						<div className="max-h-32 overflow-y-auto bg-secondary-50 dark:bg-secondary-700 rounded-md p-3">
							{selectedHostNames.map((friendlyName) => (
								<div
									key={friendlyName}
									className="text-sm text-secondary-700 dark:text-white"
								>
									• {friendlyName}
								</div>
							))}
						</div>
					</div>

					<form onSubmit={handleSubmit} className="space-y-4">
						<div className="flex justify-end gap-3 pt-4">
							<button
								type="button"
								onClick={onClose}
								className="btn-outline"
								disabled={isLoading}
							>
								Cancel
							</button>
							<button type="submit" className="btn-danger" disabled={isLoading}>
								{isLoading
									? "Deleting..."
									: `Delete ${selectedHosts.length} Host${selectedHosts.length !== 1 ? "s" : ""}`}
							</button>
						</div>
					</form>
				</div>
			</div>
		</div>
	);

	return <ModalPortal>{modal}</ModalPortal>;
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
		<div className="fixed inset-0 bg-black bg-opacity-50 flex items-center justify-center z-[120] p-4">
			<div className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-lg w-full max-h-[85vh] flex flex-col">
				{/* Header */}
				<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex-shrink-0">
					<div className="flex items-center justify-between">
						<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
							Column Settings
						</h3>
						<button
							type="button"
							onClick={onClose}
							className="text-secondary-400 hover:text-secondary-600 dark:text-white dark:hover:text-secondary-300"
						>
							<X className="h-5 w-5" />
						</button>
					</div>
					<p className="text-sm text-secondary-600 dark:text-white mt-2">
						Drag to reorder columns or toggle visibility
					</p>
				</div>

				{/* Scrollable content */}
				<div className="px-6 py-4 flex-1 overflow-y-auto">
					<div className="space-y-1">
						{columnConfig.map((column, index) => (
							<button
								key={column.id}
								type="button"
								draggable
								aria-label={`Drag to reorder ${column.label} column`}
								onDragStart={(e) => handleDragStart(e, index)}
								onDragOver={handleDragOver}
								onDrop={(e) => handleDrop(e, index)}
								onDragEnd={handleDragEnd}
								onKeyDown={(e) => {
									if (e.key === "Enter" || e.key === " ") {
										e.preventDefault();
										// Focus handling for keyboard users
									}
								}}
								className={`flex items-center justify-between p-2.5 border rounded-lg cursor-move w-full transition-colors ${
									draggedIndex === index
										? "opacity-50"
										: "hover:bg-secondary-50 dark:hover:bg-secondary-700"
								} border-secondary-200 dark:border-secondary-600`}
							>
								<div className="flex items-center gap-2.5">
									<GripVertical className="h-4 w-4 text-secondary-400 dark:text-white flex-shrink-0" />
									<span className="text-sm font-medium text-secondary-900 dark:text-white truncate">
										{column.label}
									</span>
								</div>
								<button
									type="button"
									onClick={(e) => {
										e.stopPropagation();
										onToggleVisibility(column.id);
									}}
									className={`p-1 rounded transition-colors flex-shrink-0 min-w-[44px] min-h-[44px] flex items-center justify-center ${
										column.visible
											? "text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300"
											: "text-secondary-400 hover:text-secondary-600 dark:text-white dark:hover:text-secondary-300"
									}`}
									aria-label={
										column.visible
											? `Hide ${column.label} column`
											: `Show ${column.label} column`
									}
								>
									{column.visible ? (
										<EyeIcon className="h-4 w-4" />
									) : (
										<EyeOffIcon className="h-4 w-4" />
									)}
								</button>
							</button>
						))}
					</div>
				</div>

				{/* Footer */}
				<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex-shrink-0">
					<div className="flex justify-between">
						<button type="button" onClick={onReset} className="btn-outline">
							Reset to Default
						</button>
						<button type="button" onClick={onClose} className="btn-primary">
							Done
						</button>
					</div>
				</div>
			</div>
		</div>
	);

	return <ModalPortal>{modal}</ModalPortal>;
};

export default Hosts;

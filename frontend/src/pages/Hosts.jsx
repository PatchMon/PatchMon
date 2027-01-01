import {
	keepPreviousData,
	useMutation,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import {
	AlertTriangle,
	CheckCircle,
	ChevronDown,
	ChevronLeft,
	ChevronRight,
	Clock,
	Columns,
	Download,
	Eye as EyeIcon,
	EyeOff as EyeOffIcon,
	Filter,
	FolderPlus,
	GripVertical,
	Plus,
	Power,
	RefreshCw,
	Search,
	Send,
	Server,
	Trash2,
	Wifi,
	WifiOff,
	Wrench,
	X,
} from "lucide-react";
import {
	useCallback,
	useEffect,
	useId,
	useMemo,
	useRef,
	useState,
} from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import AddHostWizard from "../components/AddHostWizard";
import BulkActionBar from "../components/BulkActionBar";
import ErrorPanel from "../components/ErrorPanel";
import CountUp from "../components/glass/CountUp";
import OpenSnapshotsWarning from "../components/host/OpenSnapshotsWarning";
import BulkApplyModal from "../components/hosts/BulkApplyModal";
import { useCanFavouriteHosts } from "../components/hosts/FavouriteStar";
import HostsGroupSection from "../components/hosts/HostsGroupSection";
import { useFavouriteHosts } from "../components/hosts/useFavouriteHosts";
import LoadError from "../components/LoadError";
import CollapsibleSearch from "../components/layout/CollapsibleSearch";
import PageHeader, { HeaderIconButton } from "../components/layout/PageHeader";
import PageStats from "../components/layout/PageStats";
import PatchWizard from "../components/PatchWizard";
import RebootHostsModal from "../components/reboot/RebootHostsModal";
import ModalPortal from "../components/ui/ModalPortal";
import ScrollFades from "../components/ui/ScrollFades";
import StatPill from "../components/ui/StatPill";
import { useDialogFocus } from "../components/ui/useDialogFocus";
import { useAuth } from "../contexts/AuthContext";
import { useToast } from "../contexts/ToastContext";
import {
	CLIENT_STATUS_TEXT,
	isClientHostColumn,
	openColumnFilters,
} from "../ee/msp/client/clientHosts";
import { useClientMode } from "../ee/msp/useClientMode";
import { useAllHosts } from "../hooks/useAllHosts";
import {
	HOSTS_COLUMN_BLANK,
	HOSTS_SORT_FIELDS,
	useHostsUrlFilters,
} from "../hooks/useHostsUrlFilters";
import {
	liveFilterRefetchInterval,
	useLiveFilterRefresh,
} from "../hooks/useLiveFilterRefresh";
import { usePageRefresh } from "../hooks/usePageRefresh";
import { useReadinessNotice } from "../hooks/useReadinessNotice";
import { useStableCallback } from "../hooks/useStableCallback";
import { useTick } from "../hooks/useTick";
import {
	HOSTS_CHUNK_SIZE,
	hostCountsQuery,
	hostFilterOptionsQuery,
} from "../queries/pageQueries";
import {
	adminHostsAPI,
	alertsAPI,
	dashboardAPI,
	hostGroupsAPI,
	settingsAPI,
	userPreferencesAPI,
} from "../utils/api";
import {
	downloadCsv,
	fetchAllHostsForExport,
	hostsExportFilename,
	hostsToCsv,
} from "../utils/hostsExport";
import { KIND_FILTERS, UNNAMED_HYPERVISOR } from "../utils/hypervisorText";
import { failedToLoad, isUnknown } from "../utils/loadErrors";
import { getOSDisplayName } from "../utils/osIcons.jsx";
import { patchRunsToast } from "../utils/patchingApi";
import { invalidateHostScope } from "../utils/queryScopes";
import { rebootHostRecord } from "../utils/rebootApi";
import { fetchWsStatusBatches } from "../utils/wsStatus";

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
export const HOSTS_PAGE_SIZE_ALL = "all";
const HOSTS_DEFAULT_PAGE_SIZE = 50;
const HOSTS_PAGE_SIZE_STORAGE_KEY = "hosts-page-size";

const COLUMN_FILTERS = {
	host: { kind: "text", param: "fName" },
	hostname: { kind: "text", param: "fHostname", allowBlank: true },
	ip: { kind: "text", param: "fIp", allowBlank: true },
	notes: { kind: "text", param: "fNotes", allowBlank: true },
	group: { kind: "list", param: "fGroup", facet: "group" },
	os: { kind: "list", param: "fOs", facet: "os" },
	os_version: { kind: "list", param: "fOsVersion", facet: "os_version" },
	agent_version: {
		kind: "list",
		param: "fAgentVersion",
		facet: "agent_version",
	},
	config_version: {
		kind: "list",
		param: "fConfigVersion",
		facet: "config_version",
	},
	ssg_version: { kind: "list", param: "fSsgVersion", facet: "ssg_version" },
	auto_update: { kind: "list", param: "fAutoUpdate", facet: "auto_update" },
	needs_reboot: { kind: "list", param: "fNeedsReboot", facet: "needs_reboot" },
	integrations: {
		kind: "list",
		param: "fIntegrations",
		facet: "integrations",
	},
};

const FIXED_VALUE_LABELS = {
	auto_update: { true: "On", false: "Off" },
	needs_reboot: { true: "Required", false: "Not required" },
	integrations: { docker: "Docker", compliance: "Compliance", none: "None" },
};

const REPORTING_OPTIONS = [
	{ value: "all", label: "All" },
	{ value: "reporting", label: "Reporting" },
	{ value: "overdue", label: "Overdue" },
	{ value: "stale", label: "Stale" },
	{ value: "awaiting", label: "Awaiting report" },
];

const CONNECTION_OPTIONS = [
	{ value: "all", label: "All" },
	{ value: "connected", label: "Connected" },
	{ value: "offline", label: "Offline" },
];

const ROW_INTERACTIVE_SELECTOR =
	'a, button, input, select, textarea, label, summary, [role="switch"], [role="button"], [role="menuitem"], [role="option"], [role="tooltip"], [contenteditable="true"]';

export const normalisePageSize = (value) => {
	if (
		typeof value === "string" &&
		value.trim().toLowerCase() === HOSTS_PAGE_SIZE_ALL
	) {
		return HOSTS_PAGE_SIZE_ALL;
	}
	const parsed = Number.parseInt(value, 10);
	return HOSTS_PAGE_SIZE_OPTIONS.includes(parsed)
		? parsed
		: HOSTS_DEFAULT_PAGE_SIZE;
};

const Hosts = () => {
	const hostGroupFilterId = useId();
	const statusFilterId = useId();
	const connectionFilterId = useId();
	const osFilterId = useId();
	const osVersionFilterId = useId();
	const clientMode = useClientMode();
	const hypervisorFilterId = useId();
	const guestKindFilterId = useId();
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
	const [showBulkPatchWizard, setShowBulkPatchWizard] = useState(false);
	const [showBulkRebootModal, setShowBulkRebootModal] = useState(false);
	const [rowRebootHost, setRowRebootHost] = useState(null);
	const { canManageHosts, canManagePatching, canRebootHosts } = useAuth();
	const canSelectHosts =
		canManageHosts() || canManagePatching() || canRebootHosts();
	const [showBulkApplyModal, setShowBulkApplyModal] = useState(false);
	const [bulkFetchReportMessage, setBulkFetchReportMessage] = useState({
		text: "",
		type: "success", // "success" or "error"
	});
	const [searchParams, setSearchParams] = useSearchParams();
	const navigate = useNavigate();
	const canFavourite = useCanFavouriteHosts();
	const {
		isFavourite,
		loaded: favouritesLoaded,
		full: favouritesFull,
		toggle: toggleFavourite,
	} = useFavouriteHosts();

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
		hypervisorFilter,
		guestKindFilter,
		groupBy,
		hideStale,
		columnFilters: urlColumnFilters,
		updateFilters,
	} = useHostsUrlFilters();
	const columnFiltersKey = JSON.stringify(urlColumnFilters);
	const columnFilters = useMemo(() => {
		const filters = JSON.parse(columnFiltersKey);
		return clientMode ? openColumnFilters(filters, COLUMN_FILTERS) : filters;
	}, [columnFiltersKey, clientMode]);
	const toast = useToast();
	const [isExporting, setIsExporting] = useState(false);
	const [showFilters, setShowFilters] = useState(false);
	const filtersRef = useRef(null);
	const filtersButtonRef = useRef(null);
	const filtersPanelRef = useRef(null);
	const chipRowRef = useRef(null);
	const pendingChipFocus = useRef(null);

	const closeFilters = (returnFocus = true) => {
		setShowFilters(false);
		if (returnFocus) filtersButtonRef.current?.focus();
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

	const removeChip = (chip, index) => {
		pendingChipFocus.current = { key: chip.key, index };
		chip.clear();
	};

	const [showColumnSettings, setShowColumnSettings] = useState(false);
	const pageSizeSetting = normalisePageSize(
		searchParams.get("pageSize") ||
			localStorage.getItem(HOSTS_PAGE_SIZE_STORAGE_KEY),
	);
	const isAllMode = pageSizeSetting === HOSTS_PAGE_SIZE_ALL;
	const pageSize = isAllMode ? HOSTS_CHUNK_SIZE : pageSizeSetting;
	const page = isAllMode
		? 1
		: Math.max(1, Number.parseInt(searchParams.get("page"), 10) || 1);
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

		if (changed("showFilters") && current.showFilters === "true") {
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
		() =>
			[
				{ id: "select", label: "Select", visible: true, order: 0 },
				{ id: "host", label: "Name", visible: true, order: 1 },
				{ id: "ws_status", label: "WebSocket", visible: true, order: 2 },
				{ id: "status", label: "Reporting", visible: true, order: 3 },
				{ id: "updates", label: "Updates", visible: true, order: 4 },
				{
					id: "security_updates",
					label: "Security",
					visible: true,
					order: 5,
				},
				{ id: "needs_reboot", label: "Reboot", visible: true, order: 6 },
				{
					id: "last_patched",
					label: "Last patched",
					visible: true,
					order: 6,
					after: "needs_reboot",
				},
				{
					id: "last_patch_status",
					label: "Last patch status",
					visible: true,
					order: 6,
					after: "needs_reboot",
				},
				{ id: "group", label: "Group", visible: true, order: 7 },
				{ id: "os", label: "OS", visible: true, order: 8 },
				{ id: "last_update", label: "Last update", visible: true, order: 9 },
				{ id: "agent_version", label: "Agent", visible: true, order: 10 },
				{ id: "integrations", label: "Integrations", visible: true, order: 11 },
				{ id: "os_version", label: "OS version", visible: false, order: 12 },
				{ id: "hostname", label: "Hostname", visible: false, order: 13 },
				{ id: "ip", label: "IP address", visible: false, order: 14 },
				{
					id: "config_version",
					label: "Config version",
					visible: false,
					order: 15,
				},
				{
					id: "auto_update",
					label: "Auto-update",
					visible: false,
					order: 16,
				},
				{ id: "uptime", label: "Uptime", visible: false, order: 17 },
				{ id: "ssg_version", label: "SSG version", visible: false, order: 18 },
				{ id: "notes", label: "Notes", visible: false, order: 19 },
				{ id: "hypervisor", label: "Hypervisor", visible: false, order: 20 },
				{ id: "guest_id", label: "VMID", visible: false, order: 20 },
				{ id: "actions", label: "Actions", visible: true, order: 21 },
			].filter((column) => !clientMode || isClientHostColumn(column)),
		[clientMode],
	);

	// Column configuration: server-backed so it persists across browsers
	const [columnConfig, setColumnConfig] = useState(default_column_config);

	const queryClient = useQueryClient();

	// Fetch user preferences (includes hosts_column_config from server)
	const preferencesQuery = useQuery({
		queryKey: ["userPreferences"],
		queryFn: () => userPreferencesAPI.get().then((res) => res.data),
		staleTime: 2 * 60 * 1000,
	});
	const { data: user_preferences, isFetched: user_preferences_fetched } =
		preferencesQuery;
	const savedColumnsUnknown = isUnknown(preferencesQuery);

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
		column_config_initialized.current = user_preferences !== undefined;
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
			const anchor = saved_config.find((col) => col.id === defaultCol.after);
			return typeof anchor?.order === "number"
				? { ...defaultCol, order: anchor.order }
				: defaultCol;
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
		if (user_preferences && !server_config?.length) {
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

	// Legacy `?filter=offline` deep links are rewritten to `?filter=stale`.
	const urlFilter = searchParams.get("filter") || "";
	useEffect(() => {
		if (urlFilter !== "offline") return;
		const next = new URLSearchParams(searchParams);
		next.set("filter", "stale");
		navigate(`/hosts?${next.toString()}`, { replace: true });
	}, [urlFilter, searchParams, navigate]);
	const hostsFilterParams = useMemo(() => {
		const params = {};
		if (debouncedSearch) params.search = debouncedSearch;
		if (groupFilter && groupFilter !== "all") params.group = groupFilter;
		if (statusFilter && statusFilter !== "all") params.reporting = statusFilter;
		if (connectionFilter && connectionFilter !== "all")
			params.connection = connectionFilter;
		if (osFilter && osFilter !== "all") params.os = osFilter;
		if (osVersionFilter && osVersionFilter !== "all")
			params.osVersion = osVersionFilter;
		if (hypervisorFilter !== "all") params.hypervisor = hypervisorFilter;
		if (guestKindFilter !== "all") params.guest_kind = guestKindFilter;
		if (urlFilter) params.filter = urlFilter;
		if (urlFilter === "selected") {
			const selected = searchParams.get("selected");
			if (selected) params.selected = selected;
		}
		if (searchParams.get("reboot") === "true") params.reboot = "true";
		if (hideStale) params.hideStale = "true";
		Object.assign(params, columnFilters);
		params.sort = HOSTS_SORT_FIELDS[sortField] || "last_update";
		params.order = sortDirection;
		params.lastPatch = "true";
		return params;
	}, [
		columnFilters,
		debouncedSearch,
		groupFilter,
		statusFilter,
		connectionFilter,
		osFilter,
		osVersionFilter,
		hypervisorFilter,
		guestKindFilter,
		urlFilter,
		searchParams,
		hideStale,
		sortField,
		sortDirection,
	]);

	const hostsQueryParams = useMemo(
		() => ({ ...hostsFilterParams, limit: pageSize, offset }),
		[hostsFilterParams, pageSize, offset],
	);

	const chunkedAll = isAllMode;
	const liveFilterActive = Boolean(
		hostsFilterParams.reporting || hostsFilterParams.connection,
	);
	const allHosts = useAllHosts(
		hostsFilterParams,
		chunkedAll,
		liveFilterRefetchInterval(liveFilterActive, true),
	);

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
		enabled: !chunkedAll,
		refetchInterval: liveFilterRefetchInterval(liveFilterActive, false),
	});

	// The stat cards and the filter dropdowns come from their own queries, so a
	// button bound only to the table left them showing counts that disagreed
	// with the rows underneath.
	const { refresh: refreshHosts, isRefreshing } =
		usePageRefresh(HOSTS_REFRESH_KEYS);

	const activeResponse = chunkedAll
		? (allHosts.response ?? hostsResponse)
		: hostsResponse;
	const activeIsLoading = chunkedAll ? allHosts.isLoading : isLoading;
	const activeError = chunkedAll ? allHosts.error : error;
	const activeRefetch = chunkedAll ? allHosts.refetch : refetch;

	const hostsPage = useMemo(() => {
		if (Array.isArray(activeResponse)) {
			return {
				items: activeResponse,
				total: activeResponse.length,
				limit: activeResponse.length || pageSize,
				offset: 0,
				legacy: true,
			};
		}
		return {
			items: activeResponse?.items || [],
			total: activeResponse?.total || 0,
			limit: activeResponse?.limit || pageSize,
			offset: activeResponse?.offset || offset,
			legacy: false,
		};
	}, [activeResponse, offset, pageSize]);

	const hosts = hostsPage.items;
	const hostRecordCache = useRef(new Map());
	const selectedHostRecords = useMemo(() => {
		for (const h of hosts || []) hostRecordCache.current.set(h.id, h);
		return selectedHosts.map((id) => {
			const h = hostRecordCache.current.get(id);
			return h ? rebootHostRecord(h) : { id };
		});
	}, [hosts, selectedHosts]);
	const serverTotalHosts = hostsPage.total;

	const paginationResetSignature = JSON.stringify({
		search: debouncedSearch,
		group: groupFilter,
		status: statusFilter,
		connection: connectionFilter,
		os: osFilter,
		osVersion: osVersionFilter,
		hypervisor: hypervisorFilter,
		guestKind: guestKindFilter,
		filter: urlFilter,
		selected: searchParams.get("selected") || "",
		reboot: searchParams.get("reboot") || "",
		hideStale,
		columns: columnFiltersKey,
		sortField,
		sortDirection,
		pageSize: pageSizeSetting,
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

	const groupsQuery = useQuery({
		queryKey: ["hostGroups"],
		queryFn: () => hostGroupsAPI.list().then((res) => res.data),
	});
	const { data: hostGroups } = groupsQuery;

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
				if (
					!clientMode &&
					(error.response?.status === 403 || error.response?.status === 401)
				) {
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

	const { data: hostFilterOptions } = useQuery(hostFilterOptionsQuery);

	const countsQuery = useQuery(hostCountsQuery);
	const { data: hostCounts } = countsQuery;
	const countsFailed = failedToLoad(countsQuery);

	const wsSummaryQuery = useQuery({
		queryKey: ["wsStatusSummary"],
		queryFn: () => dashboardAPI.getWsStatusSummary().then((res) => res.data),
		enabled: !clientMode,
		refetchInterval: 10000,
		staleTime: 10000,
	});

	const { data: wsStatusSummary } = wsSummaryQuery;
	const connectedFailed = failedToLoad(wsSummaryQuery);

	const hostsListQueryKey = useMemo(
		() => (chunkedAll ? null : ["hosts", hostsQueryParams]),
		[chunkedAll, hostsQueryParams],
	);
	useLiveFilterRefresh({
		active: liveFilterActive,
		connectedCount: wsStatusSummary?.connected,
		listQueryKey: hostsListQueryKey,
	});

	// host_down alert config drives the WS pill amber→red threshold (seconds).
	// Falls back to 30s when no config is available.
	const { data: hostDownAlertConfig } = useQuery({
		queryKey: ["alert-config", "host_down"],
		queryFn: () =>
			alertsAPI.getAlertConfigByType("host_down").then((res) => res.data.data),
		enabled: !clientMode,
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
	const autoUpdateDialogRef = useRef(null);
	useDialogFocus(autoUpdateDialogRef, {
		isOpen: autoUpdateDialog.show,
		onClose: () =>
			setAutoUpdateDialog({ show: false, hostId: null, hostName: null }),
	});

	const [wsStatusMap, setWsStatusMap] = useState({});
	const [windowApiIds, setWindowApiIds] = useState([]);
	const windowIdsByGroupRef = useRef(new Map());
	const windowFlushTimerRef = useRef(null);

	const handleWindowIds = useCallback((groupName, ids) => {
		if (ids === null) {
			windowIdsByGroupRef.current.delete(groupName);
		} else {
			windowIdsByGroupRef.current.set(groupName, ids);
		}
		clearTimeout(windowFlushTimerRef.current);
		windowFlushTimerRef.current = setTimeout(() => {
			const merged = Array.from(
				new Set(Array.from(windowIdsByGroupRef.current.values()).flat()),
			);
			setWindowApiIds((prev) =>
				prev.length === merged.length && prev.every((id, i) => id === merged[i])
					? prev
					: merged,
			);
		}, 150);
	}, []);

	useEffect(() => () => clearTimeout(windowFlushTimerRef.current), []);

	const wsApiIds = useMemo(() => {
		if (chunkedAll) return windowApiIds;
		return (hosts || [])
			.filter((host) => host.api_id)
			.map((host) => host.api_id);
	}, [chunkedAll, windowApiIds, hosts]);

	useEffect(() => {
		if (wsApiIds.length === 0) return;
		let cancelled = false;
		const applyStatus = (statusMap) => {
			if (cancelled) return;
			setWsStatusMap(
				chunkedAll ? (prev) => ({ ...prev, ...statusMap }) : statusMap,
			);
		};

		fetchWsStatusBatches(wsApiIds)
			.then(applyStatus)
			.catch(() => {});

		const pollInterval = setInterval(() => {
			fetchWsStatusBatches(wsApiIds)
				.then(applyStatus)
				.catch(() => {});
		}, 10000);

		return () => {
			cancelled = true;
			clearInterval(pollInterval);
		};
	}, [wsApiIds, chunkedAll]);

	const noticeReadiness = useReadinessNotice();
	const bulkUpdateGroupMutation = useMutation({
		mutationFn: ({ hostIds, groupIds }) =>
			adminHostsAPI.bulkAddGroups(hostIds, groupIds),
		onSuccess: (_data, { hostIds }) => {
			noticeReadiness({ host_ids: hostIds });
			queryClient.invalidateQueries({ queryKey: ["hosts"] });
			setSelectedHosts([]);
			setShowBulkAssignModal(false);
		},
		onError: (error) =>
			toast.error(error.response?.data?.error || "Could not add the groups"),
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
		onSuccess: (_data, { hostId }) => {
			noticeReadiness({ host_ids: [hostId] });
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
		onError: (error) =>
			toast.error(error.response?.data?.error || "Could not delete the hosts"),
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

	const handleSelectHost = useStableCallback((hostId) => {
		setSelectedHosts((prev) =>
			prev.includes(hostId)
				? prev.filter((id) => id !== hostId)
				: [...prev, hostId],
		);
	});

	const handleRowClick = useStableCallback((event) => {
		const row = event.target.closest("[data-host-row]");
		if (!row) return;
		if (event.shiftKey || event.altKey) return;
		const toggleModifier = event.ctrlKey || event.metaKey;
		if (!canSelectHosts) return;
		if (!toggleModifier && selectedHosts.length === 0) return;
		if (event.target.closest(ROW_INTERACTIVE_SELECTOR)) return;
		if (event.target.closest("[data-row-ignore]")) return;
		if (window.getSelection?.()?.toString()) return;
		handleSelectHost(row.dataset.hostRow);
	});

	const handleSelectAll = useStableCallback((hostsToSelect) => {
		const hostIdsToSelect = hostsToSelect.map((host) => host.id);
		const allSelected = hostIdsToSelect.every((id) => selectedHostsSet.has(id));
		if (allSelected) {
			const removing = new Set(hostIdsToSelect);
			setSelectedHosts((prev) => prev.filter((id) => !removing.has(id)));
		} else {
			setSelectedHosts((prev) => {
				const seen = new Set(prev);
				const next = [...prev];
				for (const id of hostIdsToSelect) {
					if (!seen.has(id)) {
						seen.add(id);
						next.push(id);
					}
				}
				return next;
			});
		}
	});

	const handleBulkAssign = (groupIds) => {
		bulkUpdateGroupMutation.mutate({ hostIds: selectedHosts, groupIds });
	};

	const handleBulkDelete = () => {
		bulkDeleteMutation.mutate(selectedHosts);
	};

	const handleBulkFetchReport = () => {
		bulkFetchReportMutation.mutate(selectedHosts);
	};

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
				case "last_patched":
					aValue = a.last_patched_at || "";
					bValue = b.last_patched_at || "";
					break;
				case "last_patch_status":
					aValue = a.last_patch_run?.status || "";
					bValue = b.last_patch_run?.status || "";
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

	const visibleHosts = filteredAndSortedHosts;
	const totalHosts = serverTotalHosts;
	const totalPages = isAllMode
		? 1
		: Math.max(1, Math.ceil(totalHosts / pageSize));
	const pageStart = visibleHosts.length === 0 ? 0 : hostsPage.offset + 1;
	const pageEnd = pageStart === 0 ? 0 : pageStart + visibleHosts.length - 1;

	// Clamp out-of-range deep links (`?page=999`) and pages that empty out after
	// a delete, but only once the totals are known so a legitimate deep link is
	// not stamped down to page 1 during the first fetch.
	useEffect(() => {
		if (!activeResponse) return;
		if (page <= totalPages) return;
		const next = new URLSearchParams(searchParams);
		if (totalPages <= 1) {
			next.delete("page");
		} else {
			next.set("page", String(totalPages));
		}
		setSearchParams(next, { replace: true });
	}, [activeResponse, page, totalPages, searchParams, setSearchParams]);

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
		if (savedColumnsUnknown) return;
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

	const columns = useMemo(
		() =>
			columnConfig
				.filter((col) => col.visible && (col.id !== "select" || canSelectHosts))
				.sort((a, b) => a.order - b.order),
		[columnConfig, canSelectHosts],
	);

	const facetParams = useMemo(() => {
		const {
			sort: _sort,
			order: _order,
			lastPatch: _lastPatch,
			...rest
		} = hostsFilterParams;
		return rest;
	}, [hostsFilterParams]);

	const columnValueLabel = useCallback(
		(columnId, value) => {
			if (value === HOSTS_COLUMN_BLANK) return "(Blanks)";
			if (columnId === "group") {
				if (value === "~none") return "No group";
				return hostGroups?.find((g) => g.id === value)?.name ?? value;
			}
			if (columnId === "os") return getOSDisplayName(value);
			return FIXED_VALUE_LABELS[columnId]?.[value] ?? value;
		},
		[hostGroups],
	);

	const hypervisorOptions = useMemo(() => {
		const known = (hostFilterOptions?.hypervisors || [])
			.filter((h) => h.node_host_id)
			.map((h) => ({
				value: h.node_host_id,
				label: h.node_name || UNNAMED_HYPERVISOR,
			}));
		const listed =
			hypervisorFilter === "all" ||
			known.some((h) => h.value === hypervisorFilter);
		return [
			{ value: "all", label: "All" },
			...known,
			...(listed
				? []
				: [{ value: hypervisorFilter, label: "Unknown hypervisor" }]),
		];
	}, [hostFilterOptions, hypervisorFilter]);

	const filterFor = useCallback(
		(columnId) => {
			if (columnId === "status") {
				return {
					kind: "choice",
					options: REPORTING_OPTIONS,
					value: statusFilter || "all",
					active: Boolean(statusFilter && statusFilter !== "all"),
					facet: "reporting",
					param: "reporting",
					onChange: (value) =>
						updateFilters(
							value === "all" ? { status: "", filter: "" } : { status: value },
						),
					onClear: () => updateFilters({ status: "", filter: "" }),
				};
			}
			if (columnId === "ws_status") {
				return {
					kind: "choice",
					options: CONNECTION_OPTIONS,
					value: connectionFilter || "all",
					active: Boolean(connectionFilter && connectionFilter !== "all"),
					facet: "connection",
					param: "connection",
					onChange: (value) => updateFilters({ connection: value }),
					onClear: () => updateFilters({ connection: "" }),
				};
			}
			if (columnId === "hypervisor") {
				return {
					kind: "choice",
					options: hypervisorOptions,
					value: hypervisorFilter,
					active: hypervisorFilter !== "all",
					onChange: (value) => updateFilters({ hypervisor: value }),
					onClear: () => updateFilters({ hypervisor: "" }),
				};
			}
			if (columnId === "guest_id") {
				return {
					kind: "choice",
					options: KIND_FILTERS,
					value: guestKindFilter,
					active: guestKindFilter !== "all",
					onChange: (value) => updateFilters({ guest_kind: value }),
					onClear: () => updateFilters({ guest_kind: "" }),
				};
			}
			const def = COLUMN_FILTERS[columnId];
			if (!def) return null;
			const current = columnFilters[def.param];
			if (def.kind === "text") {
				return {
					kind: "text",
					allowBlank: def.allowBlank,
					value: current || "",
					active: Boolean(current),
					onChange: (value) => updateFilters({ [def.param]: value }),
					onClear: () => updateFilters({ [def.param]: "" }),
				};
			}
			return {
				kind: "list",
				facet: def.facet,
				param: def.param,
				selected: current || [],
				active: Boolean(current?.length),
				labelFor: (value) => columnValueLabel(columnId, value),
				onChange: (values) => updateFilters({ [def.param]: values }),
				onClear: () => updateFilters({ [def.param]: [] }),
			};
		},
		[
			columnFilters,
			columnValueLabel,
			connectionFilter,
			guestKindFilter,
			hypervisorFilter,
			hypervisorOptions,
			statusFilter,
			updateFilters,
		],
	);

	const handleExport = async () => {
		if (isExporting) return;
		setIsExporting(true);
		try {
			const { items, total } = await fetchAllHostsForExport(
				(params) => dashboardAPI.getHosts(params).then((res) => res.data),
				hostsFilterParams,
			);
			const needsLiveState = columns.some(
				(c) => c.id === "ws_status" || c.id === "status",
			);
			const statusMap = needsLiveState
				? await fetchWsStatusBatches(items.map((h) => h.api_id).filter(Boolean))
				: {};
			downloadCsv(
				hostsToCsv(items, columns, {
					wsStatusMap: statusMap,
					updateIntervalMinutes,
				}),
				hostsExportFilename(),
			);
			if (items.length < total) {
				toast.warning(
					`Exported the first ${items.length.toLocaleString()} of ${total.toLocaleString()} hosts.`,
				);
			} else {
				toast.success(
					`Exported ${items.length.toLocaleString()} ${items.length === 1 ? "host" : "hosts"}.`,
				);
			}
		} catch (_err) {
			toast.error("Could not export hosts. Try again.");
		} finally {
			setIsExporting(false);
		}
	};

	const globalAutoUpdate = Boolean(settings?.auto_update);
	const onRename = useStableCallback((hostId, friendlyName) =>
		updateFriendlyNameMutation.mutate({ hostId, friendlyName }),
	);
	const onGroupsChange = useStableCallback((hostId, groupIds) =>
		updateHostGroupsMutation.mutate({ hostId, groupIds }),
	);
	const onAutoUpdateToggle = useStableCallback((host, value) =>
		handleAutoUpdateToggle(host, value),
	);
	const onNavigate = useStableCallback((path) => navigate(path));
	const onRebootHost = useStableCallback((host) =>
		setRowRebootHost(rebootHostRecord(host)),
	);
	const canEditHosts = canManageHosts();
	const canReboot = canRebootHosts();
	const rowCtx = useMemo(
		() => ({
			globalAutoUpdate,
			hostGroups,
			hostDownThresholdSeconds,
			updateIntervalMinutes,
			onSelect: handleSelectHost,
			onRename: canEditHosts ? onRename : null,
			onGroupsChange: canEditHosts ? onGroupsChange : null,
			onAutoUpdateToggle: canEditHosts ? onAutoUpdateToggle : null,
			onNavigate,
			onRebootHost: canReboot ? onRebootHost : null,
			onToggleFavourite: canFavourite ? toggleFavourite : null,
			favouritesLoaded,
			favouritesFull,
			statusText: clientMode ? CLIENT_STATUS_TEXT : undefined,
		}),
		[
			globalAutoUpdate,
			hostGroups,
			hostDownThresholdSeconds,
			updateIntervalMinutes,
			handleSelectHost,
			onRename,
			onGroupsChange,
			onAutoUpdateToggle,
			onNavigate,
			onRebootHost,
			canEditHosts,
			canReboot,
			canFavourite,
			toggleFavourite,
			favouritesLoaded,
			favouritesFull,
			clientMode,
		],
	);
	const scrollerRef = useRef(null);
	useEffect(() => {
		if (paginationResetSignature && scrollerRef.current) {
			scrollerRef.current.scrollTop = 0;
		}
	}, [paginationResetSignature]);
	const tickBucketNow = Math.floor(tickNow / 60000) * 60000;
	const allLoaded = !chunkedAll || allHosts.complete;
	const loadedCount = visibleHosts.length;
	const remainingCount = Math.max(0, totalHosts - loadedCount);
	const selectAllLabel = !isAllMode
		? "Select all hosts in this group"
		: allLoaded
			? `Select all ${loadedCount.toLocaleString()} ${groupBy === "none" ? "matching hosts" : "hosts in this group"}`
			: `Select all ${loadedCount.toLocaleString()} loaded hosts (${remainingCount.toLocaleString()} still loading)`;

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
		updateFilters({ filter: "needsUpdates", status: "", reboot: "" });
	};

	const handleConnectionFilterClick = (value) => {
		resetFilters({ connection: value });
	};

	if (activeIsLoading && !activeResponse) {
		return (
			<div className="flex items-center justify-center h-64">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	}

	if (activeError && !activeResponse) {
		return (
			<ErrorPanel
				title="Could not load the hosts"
				error={activeError}
				onRetry={activeRefetch}
			/>
		);
	}

	const STATUS_LABELS = {
		reporting: "Reporting",
		overdue: "Overdue",
		stale: "Stale",
		awaiting: "Awaiting report",
	};
	const URL_FILTER_LABELS = {
		needsUpdates: "Needs updates",
		inactive: "Not reporting",
		upToDate: "Up to date",
		awaitingData: "Awaiting data",
		stale: "Stale",
		selected: "Selected hosts",
	};
	const activeFilterChips = [
		urlFilter &&
			URL_FILTER_LABELS[urlFilter] && {
				key: "filter",
				label: `Showing: ${URL_FILTER_LABELS[urlFilter]}`,
				clear: () => updateFilters({ filter: "", selected: "" }),
			},
		searchParams.get("reboot") === "true" && {
			key: "reboot",
			label: "Showing: Needs reboot",
			clear: () => updateFilters({ reboot: "" }),
		},
		groupFilter &&
			groupFilter !== "all" && {
				key: "group",
				label: `Group: ${
					groupFilter === "ungrouped"
						? "Ungrouped"
						: (hostGroups?.find((g) => g.id === groupFilter)?.name ??
							groupFilter)
				}`,
				clear: () => updateFilters({ group: "" }),
			},
		statusFilter &&
			statusFilter !== "all" &&
			(searchParams.get("status") || !URL_FILTER_LABELS[urlFilter]) && {
				key: "status",
				label: `Reporting: ${STATUS_LABELS[statusFilter] ?? statusFilter}`,
				clear: () => updateFilters({ status: "", filter: "" }),
			},
		connectionFilter &&
			connectionFilter !== "all" && {
				key: "connection",
				label: `Connection: ${connectionFilter === "connected" ? "Connected" : "Offline"}`,
				clear: () => updateFilters({ connection: "" }),
			},
		osFilter &&
			osFilter !== "all" && {
				key: "os",
				label: `OS: ${
					uniqueOsTypes.find((t) => t.toLowerCase() === osFilter) ??
					`${osFilter.charAt(0).toUpperCase()}${osFilter.slice(1)}`
				}`,
				clear: () => updateFilters({ osFilter: "", osVersionFilter: "" }),
			},
		osVersionFilter &&
			osVersionFilter !== "all" && {
				key: "osVersion",
				label: `Version: ${osVersionFilter}`,
				clear: () => updateFilters({ osVersionFilter: "" }),
			},
		hypervisorFilter !== "all" && {
			key: "hypervisor",
			label: `Hypervisor: ${hypervisorOptions.find((o) => o.value === hypervisorFilter)?.label}`,
			clear: () => updateFilters({ hypervisor: "" }),
		},
		guestKindFilter !== "all" && {
			key: "guest_kind",
			label: `Guest type: ${KIND_FILTERS.find((o) => o.value === guestKindFilter)?.label}`,
			clear: () => updateFilters({ guest_kind: "" }),
		},
		...Object.entries(COLUMN_FILTERS)
			.filter(([, def]) => columnFilters[def.param])
			.map(([columnId, def]) => {
				const value = columnFilters[def.param];
				const columnLabel =
					default_column_config.find((c) => c.id === columnId)?.label ??
					columnId;
				let summary;
				if (def.kind === "text") {
					summary =
						value === HOSTS_COLUMN_BLANK ? "(Blanks)" : `contains "${value}"`;
				} else {
					const names = value.map((v) => columnValueLabel(columnId, v));
					summary =
						names.length > 3
							? `${names.slice(0, 3).join(", ")} +${names.length - 3} more`
							: names.join(", ");
				}
				return {
					key: def.param,
					label: `${columnLabel}: ${summary}`,
					clear: () =>
						updateFilters({ [def.param]: def.kind === "text" ? "" : [] }),
				};
			}),
	].filter(Boolean);

	const filtersPanel = (
		<>
			<div className="space-y-3">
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
						className="w-full border border-secondary-300 dark:border-secondary-600 rounded-lg px-3 py-2 focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white min-h-[44px] sm:min-h-0"
					>
						<option value="all">All Groups</option>
						<option value="ungrouped">Ungrouped</option>
						{hostGroups?.map((group) => (
							<option key={group.id} value={group.id}>
								{group.name}
							</option>
						))}
					</select>
					<LoadError query={groupsQuery} what="the host groups" compact />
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
						onChange={(e) => updateFilters({ status: e.target.value })}
						className="w-full border border-secondary-300 dark:border-secondary-600 rounded-lg px-3 py-2 focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white min-h-[44px] sm:min-h-0"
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
						onChange={(e) => updateFilters({ connection: e.target.value })}
						className="w-full border border-secondary-300 dark:border-secondary-600 rounded-lg px-3 py-2 focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white min-h-[44px] sm:min-h-0"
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
						className="w-full border border-secondary-300 dark:border-secondary-600 rounded-lg px-3 py-2 focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white min-h-[44px] sm:min-h-0"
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
								className="w-full border border-secondary-300 dark:border-secondary-600 rounded-lg px-3 py-2 focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white min-h-[44px] sm:min-h-0"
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
				{(hypervisorOptions.length > 1 || guestKindFilter !== "all") && (
					<>
						<div>
							<label
								htmlFor={hypervisorFilterId}
								className="block text-sm font-medium text-secondary-700 dark:text-secondary-200 mb-1"
							>
								Hypervisor
							</label>
							<select
								id={hypervisorFilterId}
								value={hypervisorFilter}
								onChange={(e) => updateFilters({ hypervisor: e.target.value })}
								className="w-full border border-secondary-300 dark:border-secondary-600 rounded-lg px-3 py-2 focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white min-h-[44px] sm:min-h-0"
							>
								{hypervisorOptions.map((o) => (
									<option key={o.value} value={o.value}>
										{o.label}
									</option>
								))}
							</select>
						</div>
						<div>
							<label
								htmlFor={guestKindFilterId}
								className="block text-sm font-medium text-secondary-700 dark:text-secondary-200 mb-1"
							>
								Guest type
							</label>
							<select
								id={guestKindFilterId}
								value={guestKindFilter}
								onChange={(e) => updateFilters({ guest_kind: e.target.value })}
								className="w-full border border-secondary-300 dark:border-secondary-600 rounded-lg px-3 py-2 focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white min-h-[44px] sm:min-h-0"
							>
								{KIND_FILTERS.map((o) => (
									<option key={o.value} value={o.value}>
										{o.label}
									</option>
								))}
							</select>
						</div>
					</>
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
		</>
	);

	const hostsToolbar = (
		<div className="flex w-full min-w-0 flex-wrap md:flex-nowrap items-center gap-2">
			<CollapsibleSearch
				value={searchTerm}
				onChange={setSearchTerm}
				placeholder="Search hosts, IP addresses, or OS..."
				label="Search hosts"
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
							aria-label="Host filters"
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
				<div className="relative">
					<select
						value={groupBy}
						onChange={(e) => updateFilters({ groupBy: e.target.value })}
						className="appearance-none bg-white dark:bg-secondary-800 border-2 border-secondary-300 dark:border-secondary-600 rounded-lg px-2 py-2 pr-6 text-xs sm:text-sm focus:ring-2 focus:ring-primary-500 focus:border-primary-500 text-secondary-900 dark:text-white hover:border-secondary-400 dark:hover:border-secondary-500 transition-colors min-w-[100px] sm:min-w-[120px] min-h-[44px] md:min-h-0 md:h-[38px] md:py-0"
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
					aria-label="Hide Stale"
					aria-pressed={hideStale}
					className={`btn-outline flex items-center gap-1.5 sm:gap-2 px-2 xl:px-4 min-h-[44px] md:min-h-0 md:h-[38px] text-xs sm:text-sm ${hideStale ? "bg-primary-50 border-primary-300" : ""}`}
				>
					<AlertTriangle className="h-4 w-4 flex-shrink-0" />
					<span className="hidden xl:inline">Hide Stale</span>
				</button>
				{!clientMode && (
					<button
						type="button"
						onClick={handleExport}
						disabled={isExporting}
						aria-label="Export hosts as CSV"
						title="Export the hosts matching your filters, with the visible columns, as CSV"
						className="btn-outline flex items-center gap-1.5 sm:gap-2 px-2 xl:px-4 min-h-[44px] md:min-h-0 md:h-[38px] text-xs sm:text-sm disabled:opacity-60 disabled:cursor-wait"
					>
						{isExporting ? (
							<RefreshCw className="h-4 w-4 flex-shrink-0 animate-spin" />
						) : (
							<Download className="h-4 w-4 flex-shrink-0" />
						)}
						<span className="hidden xl:inline">Export</span>
					</button>
				)}
			</div>
		</div>
	);

	return (
		<div
			className={`min-h-0 flex flex-col md:h-[calc(100vh-var(--app-main-inset))] md:overflow-hidden ${selectedHosts.length > 0 ? "pb-24 sm:pb-20" : ""}`}
		>
			<PageHeader
				title="Hosts"
				toolbar={hostsToolbar}
				actions={
					<>
						{canManageHosts() && (
							<button
								type="button"
								onClick={() => setShowAddModal(true)}
								className="btn-primary flex items-center gap-2 whitespace-nowrap"
							>
								<Plus className="h-4 w-4" />
								Add Host
							</button>
						)}
						<HeaderIconButton
							icon={RefreshCw}
							label="Refresh hosts data"
							onClick={() => refreshHosts()}
							disabled={isRefreshing}
							spinning={isRefreshing}
						/>
					</>
				}
			/>

			<PageStats count={clientMode ? 3 : 5}>
				<StatPill
					icon={Server}
					iconClass="text-primary-600"
					label="Total Hosts"
					short="Hosts"
					value={<CountUp value={hostCounts?.total ?? totalHosts} />}
					onClick={handleTotalHostsClick}
				/>
				<StatPill
					icon={Clock}
					iconClass="text-warning-600"
					label="Needs Updates"
					short="Updates"
					value={
						<CountUp
							value={
								countsFailed
									? "-"
									: (hostCounts?.needsUpdates ??
										hosts.filter((h) => h.updatesCount > 0).length)
							}
						/>
					}
					onClick={handleNeedsUpdatesClick}
				/>
				<StatPill
					icon={Power}
					iconClass="text-orange-600"
					label="Needs Reboots"
					short="Reboots"
					value={
						<CountUp
							value={
								countsFailed
									? "-"
									: (hostCounts?.needsReboot ??
										hosts.filter((h) => h.needs_reboot === true).length)
							}
						/>
					}
					onClick={() => {
						setSearchTerm("");
						navigate("/hosts?reboot=true", { replace: true });
					}}
				/>
				{!clientMode && (
					<StatPill
						icon={Wifi}
						iconClass="text-success-600"
						label="Online"
						value={
							<CountUp
								value={
									connectedFailed ? "-" : (wsStatusSummary?.connected ?? 0)
								}
							/>
						}
						valueClass="text-success-700 dark:text-success-300"
						onClick={() => handleConnectionFilterClick("connected")}
						title="Filter hosts that are connected"
					/>
				)}
				{!clientMode && (
					<StatPill
						icon={WifiOff}
						iconClass="text-danger-600"
						label="Offline"
						value={
							<CountUp
								value={
									countsFailed || connectedFailed
										? "-"
										: Math.max(
												(hostCounts?.total ?? 0) -
													(wsStatusSummary?.connected ?? 0),
												0,
											)
								}
							/>
						}
						valueClass="text-danger-700 dark:text-danger-300"
						onClick={() => handleConnectionFilterClick("offline")}
						title="Filter hosts that are offline"
					/>
				)}
			</PageStats>

			{/* Hosts List */}
			<div className="card flex-1 flex flex-col md:overflow-hidden min-h-0">
				<div className="px-4 py-4 sm:p-4 flex-1 flex flex-col md:overflow-hidden min-h-0">
					<div
						className={`flex flex-col sm:flex-row sm:items-center sm:justify-end gap-3 ${bulkFetchReportMessage.text ? "mb-4" : ""}`}
					>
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
					</div>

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
						{(hostCounts?.total ?? hosts?.length ?? 0) === 0 &&
						activeFilterChips.length === 0 &&
						!searchTerm ? (
							<div className="text-center py-12">
								<Server className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
								<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-2">
									No hosts yet
								</h3>
								<p className="text-secondary-600 dark:text-secondary-300 mb-6">
									{canManageHosts()
										? "Add a host to get the install command for its agent."
										: clientMode
											? "Your provider has not shared any hosts with you yet."
											: "Ask someone who can manage hosts to add one."}
								</p>
								{canManageHosts() && (
									<button
										type="button"
										onClick={() => setShowAddModal(true)}
										className="btn-primary flex items-center gap-2 mx-auto min-h-[44px] md:min-h-0"
									>
										<Plus className="h-4 w-4" />
										Add Host
									</button>
								)}
							</div>
						) : !hosts || hosts.length === 0 || visibleHosts.length === 0 ? (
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
							<div className="relative md:h-full">
								<div
									ref={scrollerRef}
									data-hosts-scroller=""
									className="md:h-full overflow-auto rounded-xl"
								>
									<div
										className="group/hosts space-y-6 md:w-fit md:min-w-full"
										data-selecting={selectedHosts.length > 0 ? "true" : "false"}
										onClick={handleRowClick}
									>
										{Object.entries(groupedHosts).map(
											([groupName, groupHosts]) => (
												<HostsGroupSection
													key={groupName}
													groupName={groupName}
													groupHosts={groupHosts}
													showHeader={groupBy !== "none"}
													windowed={isAllMode}
													scrollerRef={scrollerRef}
													columns={columns}
													selectedHostsSet={selectedHostsSet}
													wsStatusMap={wsStatusMap}
													tickNow={tickBucketNow}
													rowCtx={rowCtx}
													isFavourite={isFavourite}
													sortField={sortField}
													sortDirection={sortDirection}
													onSort={handleSort}
													onSelectAll={handleSelectAll}
													selectAllLabel={selectAllLabel}
													onWindowIds={chunkedAll ? handleWindowIds : undefined}
													resetKey={paginationResetSignature}
													filterFor={filterFor}
													facetParams={facetParams}
												/>
											),
										)}
									</div>
								</div>
								<ScrollFades scrollerRef={scrollerRef} />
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
										value={pageSizeSetting}
										onChange={(e) =>
											setPageSizeParam(normalisePageSize(e.target.value))
										}
										className="text-sm border border-secondary-300 dark:border-secondary-600 rounded px-2 py-1 bg-white dark:bg-secondary-700 text-secondary-900 dark:text-white min-h-[36px]"
									>
										{HOSTS_PAGE_SIZE_OPTIONS.map((size) => (
											<option key={size} value={size}>
												{size}
											</option>
										))}
										<option value={HOSTS_PAGE_SIZE_ALL}>All</option>
									</select>
								</div>
								{isAllMode ? (
									<span
										role="status"
										aria-live="polite"
										className="flex items-center gap-2 text-sm text-secondary-700 dark:text-white"
									>
										{chunkedAll && allHosts.isFetchNextPageError ? (
											<>
												Loaded {allHosts.loaded.toLocaleString()} of{" "}
												{allHosts.total.toLocaleString()}, loading stopped
												<button
													type="button"
													onClick={() => allHosts.retry()}
													className="btn-outline min-h-[36px] text-xs"
												>
													Retry
												</button>
											</>
										) : chunkedAll && !allHosts.complete ? (
											<>
												<RefreshCw className="h-4 w-4 animate-spin" />
												{allHosts.total > 0
													? `Loaded ${allHosts.loaded.toLocaleString()} of ${allHosts.total.toLocaleString()}`
													: "Loading hosts"}
											</>
										) : (
											`${totalHosts.toLocaleString()} ${totalHosts === 1 ? "host" : "hosts"}`
										)}
									</span>
								) : (
									<span className="text-sm text-secondary-700 dark:text-white">
										{pageStart}-{pageEnd} of {totalHosts}
									</span>
								)}
							</div>
							{!isAllMode && (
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
							)}
						</div>
					)}
				</div>
			</div>

			{/* Modals */}
			<BulkActionBar
				open={canSelectHosts && selectedHosts.length > 0}
				summary={`${selectedHosts.length} ${selectedHosts.length === 1 ? "host" : "hosts"} selected`}
				onClear={() => setSelectedHosts([])}
				label="Bulk host actions"
				spacer={false}
			>
				{canManageHosts() && (
					<>
						<button
							type="button"
							onClick={handleBulkFetchReport}
							disabled={bulkFetchReportMutation.isPending}
							aria-label="Fetch Reports (selected hosts)"
							className="btn-outline flex items-center gap-1.5 px-3 min-h-[44px] sm:min-h-[36px] text-sm"
						>
							<Download
								className={`h-4 w-4 flex-shrink-0 ${
									bulkFetchReportMutation.isPending ? "animate-spin" : ""
								}`}
							/>
							<span className="hidden sm:inline">Fetch Reports</span>
						</button>
						<button
							type="button"
							onClick={() => setShowBulkAssignModal(true)}
							aria-label="Assign to Group (selected hosts)"
							className="btn-outline flex items-center gap-1.5 px-3 min-h-[44px] sm:min-h-[36px] text-sm"
						>
							<FolderPlus className="h-4 w-4 flex-shrink-0" />
							<span className="hidden sm:inline">Assign to Group</span>
						</button>
					</>
				)}
				{canManagePatching() && (
					<button
						type="button"
						onClick={() => setShowBulkPatchWizard(true)}
						aria-label="Patch selected hosts"
						className="btn-outline flex items-center gap-1.5 px-3 min-h-[44px] sm:min-h-[36px] text-sm"
					>
						<Wrench className="h-4 w-4 flex-shrink-0" />
						<span className="hidden sm:inline">Patch selected</span>
					</button>
				)}
				{canManageHosts() && (
					<button
						type="button"
						onClick={() => setShowBulkApplyModal(true)}
						aria-label="Apply changes (selected hosts)"
						className="btn-outline flex items-center gap-1.5 px-3 min-h-[44px] sm:min-h-[36px] text-sm"
					>
						<Send className="h-4 w-4 flex-shrink-0" />
						<span className="hidden sm:inline 2xl:hidden">Apply changes</span>
						<span className="hidden 2xl:inline">Apply pending changes</span>
					</button>
				)}
				{canRebootHosts() && (
					<button
						type="button"
						onClick={() => setShowBulkRebootModal(true)}
						aria-label="Reboot selected hosts"
						className="btn-outline flex items-center gap-1.5 px-3 min-h-[44px] sm:min-h-[36px] text-sm"
					>
						<Power className="h-4 w-4 flex-shrink-0" />
						<span className="hidden sm:inline">Reboot selected</span>
					</button>
				)}
				{canManageHosts() && (
					<button
						type="button"
						onClick={() => setShowBulkDeleteModal(true)}
						aria-label="Delete (selected hosts)"
						className="btn-danger flex items-center gap-1.5 px-3 min-h-[44px] sm:min-h-[36px] text-sm"
					>
						<Trash2 className="h-4 w-4 flex-shrink-0" />
						<span className="hidden sm:inline">Delete</span>
					</button>
				)}
			</BulkActionBar>

			<AddHostWizard
				isOpen={showAddModal && !clientMode}
				onClose={() => setShowAddModal(false)}
				onSuccess={() => queryClient.invalidateQueries({ queryKey: ["hosts"] })}
			/>

			{/* Bulk Assign Modal */}
			{showBulkAssignModal && (
				<BulkAssignModal
					selectedHosts={selectedHosts}
					hosts={hosts}
					onClose={() => setShowBulkAssignModal(false)}
					onAssign={handleBulkAssign}
					isLoading={bulkUpdateGroupMutation.isPending}
				/>
			)}

			{showBulkPatchWizard && (
				<PatchWizard
					isOpen={showBulkPatchWizard}
					onClose={() => setShowBulkPatchWizard(false)}
					mode="trigger"
					patchType="patch_all"
					lockHosts
					presetHosts={selectedHostRecords}
					onSuccess={(mode, info) => {
						setShowBulkPatchWizard(false);
						queryClient.invalidateQueries({ queryKey: ["patching-dashboard"] });
						queryClient.invalidateQueries({ queryKey: ["patching-runs"] });
						const runs = info?.runs || [];
						if (runs.length === 0) return;
						setSelectedHosts([]);
						if (mode === "approval") {
							toast.success(
								`Submitted ${runs.length} ${runs.length === 1 ? "run" : "runs"} for approval`,
							);
							return;
						}
						const t = patchRunsToast(runs);
						toast[t.type](t.message);
					}}
				/>
			)}

			<BulkApplyModal
				isOpen={showBulkApplyModal}
				onClose={() => setShowBulkApplyModal(false)}
				hostIds={selectedHosts}
				hostNames={
					new Map(
						selectedHostRecords.map((h) => [
							h.id,
							h.friendly_name || h.hostname || h.id,
						]),
					)
				}
			/>

			<RebootHostsModal
				isOpen={showBulkRebootModal}
				onClose={() => setShowBulkRebootModal(false)}
				hosts={selectedHostRecords}
				canReboot={canRebootHosts()}
				onDone={(result) => {
					if (result.skipped.length === 0) setSelectedHosts([]);
				}}
			/>

			<RebootHostsModal
				isOpen={!!rowRebootHost}
				onClose={() => setRowRebootHost(null)}
				hosts={rowRebootHost ? [rowRebootHost] : []}
				canReboot={canRebootHosts()}
				connected={
					rowRebootHost
						? wsStatusMap?.[rowRebootHost.api_id]?.connected
						: undefined
				}
			/>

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

			{/* Column Settings Modal */}
			{showColumnSettings && (
				<ColumnSettingsModal
					columnConfig={columnConfig}
					onClose={() => setShowColumnSettings(false)}
					onToggleVisibility={toggleColumnVisibility}
					onReorder={reorderColumns}
					onReset={resetColumns}
					preferencesQuery={preferencesQuery}
				/>
			)}

			{/* Auto-Update Confirmation Dialog */}
			{autoUpdateDialog.show && (
				<ModalPortal>
					<div className="fixed inset-0 bg-black/50 flex items-center justify-center z-[120]">
						<div
							ref={autoUpdateDialogRef}
							role="dialog"
							aria-modal="true"
							aria-labelledby="hosts-auto-update-dialog-title"
							className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-md w-full mx-4 overflow-hidden"
						>
							<div className="p-6">
								<div className="flex items-start gap-4">
									<div className="flex-shrink-0 w-10 h-10 rounded-full bg-amber-100 dark:bg-amber-900/30 flex items-center justify-center">
										<AlertTriangle className="h-5 w-5 text-amber-600 dark:text-amber-400" />
									</div>
									<div className="flex-1">
										<h3
											id="hosts-auto-update-dialog-title"
											className="text-lg font-semibold text-secondary-900 dark:text-white"
										>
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
									className="btn-outline"
								>
									Cancel
								</button>
								<button
									type="button"
									onClick={handleEnableHostOnly}
									className="btn-outline"
								>
									Enable Host Only
								</button>
								<button
									type="button"
									onClick={handleEnableBoth}
									disabled={enableGlobalAutoUpdateMutation.isPending}
									className="btn-primary disabled:opacity-50 disabled:cursor-not-allowed"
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
}) => {
	const [selectedGroupIds, setSelectedGroupIds] = useState([]);
	const panelRef = useRef(null);
	useDialogFocus(panelRef, { isOpen: true, onClose });

	const groupsQuery = useQuery({
		queryKey: ["hostGroups"],
		queryFn: () => hostGroupsAPI.list().then((res) => res.data),
	});
	const { data: hostGroups } = groupsQuery;

	const selectedHostsLookup = new Set(selectedHosts);
	const selectedHostNames = hosts
		.filter((host) => selectedHostsLookup.has(host.id))
		.map((host) => host.friendly_name);

	const handleSubmit = (e) => {
		e.preventDefault();
		if (selectedGroupIds.length === 0) return;
		onAssign(selectedGroupIds);
	};

	const toggleGroup = (groupId) => {
		setSelectedGroupIds((prev) => {
			if (prev.includes(groupId)) {
				return prev.filter((id) => id !== groupId);
			} else {
				return [...prev, groupId];
			}
		});
	};

	const modal = (
		<div className="fixed inset-0 bg-black bg-opacity-50 flex items-center justify-center z-[120]">
			<button
				type="button"
				onClick={onClose}
				className="fixed inset-0 cursor-default"
				aria-label="Close"
				tabIndex={-1}
			/>
			<div
				ref={panelRef}
				role="dialog"
				aria-modal="true"
				aria-labelledby="bulk-assign-groups-title"
				className="bg-white dark:bg-secondary-800 rounded-lg p-6 w-full max-w-md relative z-10"
			>
				<div className="flex justify-between items-center mb-4">
					<h3
						id="bulk-assign-groups-title"
						className="text-lg font-semibold text-secondary-900 dark:text-white"
					>
						Assign to Host Groups
					</h3>
					<button
						type="button"
						onClick={onClose}
						aria-label="Close"
						className="text-secondary-400 hover:text-secondary-600 dark:text-white dark:hover:text-secondary-100"
					>
						<X className="h-5 w-5" />
					</button>
				</div>

				<div className="mb-4">
					<p className="text-sm text-secondary-600 dark:text-white mb-2">
						Adding {selectedHosts.length} host
						{selectedHosts.length !== 1 ? "s" : ""} to groups:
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
					<div>
						<span className="block text-sm font-medium text-secondary-700 dark:text-secondary-200 mb-3">
							Host Groups
						</span>
						<div className="space-y-2 max-h-48 overflow-y-auto">
							<LoadError query={groupsQuery} what="the host groups" compact />
							{hostGroups?.map((group) => (
								<label
									key={group.id}
									className={`flex items-center gap-3 p-3 border-2 rounded-lg transition-all duration-200 cursor-pointer ${
										selectedGroupIds.includes(group.id)
											? "border-primary-500 bg-primary-50 dark:bg-primary-900/30"
											: "border-secondary-300 dark:border-secondary-600 bg-white dark:bg-secondary-700 hover:border-secondary-400 dark:hover:border-secondary-500"
									}`}
								>
									<input
										type="checkbox"
										checked={selectedGroupIds.includes(group.id)}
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
						<p
							id="bulk-assign-groups-hint"
							className="mt-2 text-sm text-secondary-500 dark:text-white"
						>
							Select at least one group. The hosts are added to the groups you
							tick and keep the groups they are already in.
						</p>
					</div>

					<div className="flex justify-end gap-3 pt-4">
						<button
							type="button"
							onClick={onClose}
							className="btn-outline"
							disabled={isLoading}
						>
							Cancel
						</button>
						<button
							type="submit"
							className="btn-primary disabled:opacity-50 disabled:cursor-not-allowed"
							disabled={isLoading || selectedGroupIds.length === 0}
							aria-describedby="bulk-assign-groups-hint"
						>
							{isLoading ? "Adding..." : "Add to Groups"}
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
	const selectedHostsLookup = new Set(selectedHosts);
	const selectedHostNames = hosts
		.filter((host) => selectedHostsLookup.has(host.id))
		.map((host) => host.friendly_name || host.hostname || host.id);
	const panelRef = useRef(null);
	useDialogFocus(panelRef, {
		isOpen: true,
		onClose: () => {
			if (!isLoading) onClose();
		},
	});

	const handleSubmit = (e) => {
		e.preventDefault();
		onDelete();
	};

	const modal = (
		<div className="fixed inset-0 bg-black bg-opacity-50 flex items-center justify-center z-[120]">
			<div
				ref={panelRef}
				role="dialog"
				aria-modal="true"
				aria-labelledby="bulk-delete-hosts-title"
				className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-md w-full mx-4"
			>
				<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600">
					<div className="flex items-center justify-between">
						<h3
							id="bulk-delete-hosts-title"
							className="text-lg font-medium text-secondary-900 dark:text-white"
						>
							Delete Hosts
						</h3>
						<button
							type="button"
							onClick={onClose}
							aria-label="Close"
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

					<OpenSnapshotsWarning hostIds={selectedHosts} />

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
	preferencesQuery,
}) => {
	const locked = isUnknown(preferencesQuery);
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
		<div className="fixed inset-0 bg-black bg-opacity-50 flex items-center justify-center z-[120] p-4">
			<div
				ref={panelRef}
				role="dialog"
				aria-modal="true"
				aria-labelledby="hosts-column-settings-title"
				className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-lg w-full max-h-[85vh] flex flex-col"
			>
				{/* Header */}
				<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex-shrink-0">
					<div className="flex items-center justify-between">
						<h3
							id="hosts-column-settings-title"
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
					{!preferencesQuery.isError || !locked ? (
						<p className="text-sm text-secondary-600 dark:text-white mt-2">
							{locked
								? "Loading your saved columns..."
								: "Drag to reorder columns or toggle visibility"}
						</p>
					) : (
						<LoadError
							query={preferencesQuery}
							what="your saved columns"
							note="They cannot be changed until they are loaded."
							compact
						/>
					)}
				</div>

				{/* Scrollable content */}
				<div className="px-6 py-4 flex-1 overflow-y-auto">
					<div className="space-y-1">
						{columnConfig.map((column, index) => (
							<button
								key={column.id}
								type="button"
								draggable={!locked}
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
									disabled={locked}
									onClick={(e) => {
										e.stopPropagation();
										onToggleVisibility(column.id);
									}}
									className={`p-1 rounded transition-colors disabled:opacity-50 disabled:cursor-not-allowed flex-shrink-0 min-w-[44px] min-h-[44px] flex items-center justify-center ${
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
						<button
							type="button"
							onClick={onReset}
							disabled={locked}
							className="btn-outline disabled:opacity-50 disabled:cursor-not-allowed"
						>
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

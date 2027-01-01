import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { formatDistanceToNow } from "date-fns";
import {
	AlertTriangle,
	Clock,
	History,
	ListChecks,
	Play,
	RefreshCw,
	Settings,
	ShieldAlert,
	ShieldCheck,
	ShieldOff,
	StopCircle,
	Users,
	X,
} from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Link, useLocation, useSearchParams } from "react-router-dom";
import ComplianceCoverageNote from "../components/compliance/ComplianceCoverageNote";
import ComplianceSettings from "../components/compliance/ComplianceSettings";
import ComplianceStats from "../components/compliance/ComplianceStats";
import ScanHistoryTab from "../components/compliance/ScanHistoryTab";
import ScanResultsTab from "../components/compliance/ScanResultsTab";
import LoadError from "../components/LoadError";
import PageHeader, {
	HeaderIconButton,
	HeaderTabs,
} from "../components/layout/PageHeader";
import ModalPortal from "../components/ui/ModalPortal";
import TableShell from "../components/ui/TableShell";
import Toggle from "../components/ui/Toggle";
import { useDialogFocus } from "../components/ui/useDialogFocus";
import { useAuth } from "../contexts/AuthContext";
import { useToast } from "../contexts/ToastContext";
import { usePageRefresh } from "../hooks/usePageRefresh";
import { useTabParam } from "../hooks/useTabParam";
import {
	complianceActiveScansQuery,
	complianceDashboardQuery,
	hostFilterOptionsQuery,
} from "../queries/pageQueries";
import { adminHostsAPI, settingsAPI } from "../utils/api";
import { complianceAPI } from "../utils/complianceApi";
import {
	MSCP_REPORT_ONLY_NOTE,
	PROFILE_TYPES,
	profileTypeLabel,
	WINDOWS_REPORT_ONLY_NOTE,
} from "../utils/complianceProfiles";
import {
	hostComplianceStatus,
	scanWaitsForHost,
} from "../utils/complianceStatus";
import { hostIsWindows, isMacOSHost } from "../utils/hostPlatform";
import {
	deriveReportingStateByTime,
	hasNeverReported,
	isReadOnlyHost,
	READ_ONLY_LABEL,
} from "../utils/hostStatus";
import { failedToLoad } from "../utils/loadErrors";

const COMPLIANCE_TABS = [
	{ id: "hosts", label: "Hosts", icon: Users },
	{ id: "scan-results", label: "Scan Results", icon: ListChecks },
	{ id: "history", label: "History", icon: History },
	{ id: "settings", label: "Settings", icon: Settings },
];

const REFRESH_KEYS = [
	complianceDashboardQuery.queryKey,
	complianceActiveScansQuery.queryKey,
	["compliance-rules"],
	["compliance-scan-history"],
	["hosts-list"],
	hostFilterOptionsQuery.queryKey,
	["settings"],
	["server-ssg-info"],
];

const OS_SCANNER_NAMES = {
	openscap: "OpenSCAP",
	mscp: "mSCP",
	"windows-baseline": "Windows baseline",
};

const Compliance = () => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const { canManagePolicies, canManageHosts } = useAuth();
	const canTurnOnCompliance = Boolean(
		canManagePolicies?.() && canManageHosts?.(),
	);
	const location = useLocation();
	const [searchParams, setSearchParams] = useSearchParams();
	const [activeTab, setActiveTab] = useState(() => {
		const urlTab = searchParams.get("tab");
		if (urlTab && COMPLIANCE_TABS.some((t) => t.id === urlTab)) return urlTab;
		const requested = location.state?.complianceTab;
		if (requested && COMPLIANCE_TABS.some((t) => t.id === requested))
			return requested;
		return "hosts";
	});

	const [scanResultsFilters, setScanResultsFilters] = useState(null);
	useTabParam(activeTab);

	const urlTab = searchParams.get("tab");
	useEffect(() => {
		if (urlTab && COMPLIANCE_TABS.some((t) => t.id === urlTab)) {
			setActiveTab(urlTab);
		}
	}, [urlTab]);

	const urlProfileType = searchParams.get("profile_type");
	useEffect(() => {
		if (urlProfileType && PROFILE_TYPES.includes(urlProfileType)) {
			setProfileTypeFilter(urlProfileType);
		}
	}, [urlProfileType]);

	// Handle tab navigation and filters from external links (e.g. host compliance cards)
	const requestedTab = location.state?.complianceTab;
	const requestedFilters = location.state?.scanResultsFilters;
	const requestedTableFilter = location.state?.complianceTableFilter;
	useEffect(() => {
		if (requestedTab && COMPLIANCE_TABS.some((t) => t.id === requestedTab)) {
			setActiveTab(requestedTab);
			// Must also write the URL, or useTabParam's write of the previous tab wins and the two loop.
			setSearchParams(
				(prev) => {
					const next = new URLSearchParams(prev);
					next.set("tab", requestedTab);
					return next;
				},
				{ replace: true },
			);
		}
		if (requestedFilters) {
			setScanResultsFilters(requestedFilters);
		}
		if (requestedTableFilter === "never-scanned") {
			setTableFilter("never-scanned");
		}
	}, [requestedTab, requestedFilters, requestedTableFilter, setSearchParams]);
	const [showBulkScanModal, setShowBulkScanModal] = useState(false);
	const [selectedHosts, setSelectedHosts] = useState([]);
	const [bulkScanOptions, setBulkScanOptions] = useState({
		profileType: "all",
		enableRemediation: false,
	});
	const [bulkScanResult, setBulkScanResult] = useState(null);
	const bulkScanPanelRef = useRef(null);
	useDialogFocus(bulkScanPanelRef, {
		isOpen: showBulkScanModal,
		onClose: () => {
			setShowBulkScanModal(false);
			setBulkScanResult(null);
		},
	});
	const [pendingScans, setPendingScans] = useState([]); // Hosts where scan was triggered but not yet in database
	const prevActiveScanIds = useRef(new Map());
	const cancelledHostIds = useRef(new Set());
	const [profileTypeFilter, setProfileTypeFilter] = useState(() => {
		const urlProfileType = searchParams.get("profile_type");
		if (urlProfileType && PROFILE_TYPES.includes(urlProfileType))
			return urlProfileType;
		return "all";
	}); // "all", "openscap", "docker-bench", "mscp", "windows-baseline"
	const [tableFilter, setTableFilter] = useState(null); // null = compliance-enabled only, 'never-scanned' = only never-scanned hosts

	// Fetch active/running scans first so we can use it for dashboard refetch rate
	const { data: activeScansData } = useQuery(complianceActiveScansQuery);

	const hasActiveScans = (activeScansData?.activeScans?.length ?? 0) > 0;

	const { refresh, isRefreshing } = usePageRefresh(REFRESH_KEYS);
	const dashboardQuery = useQuery({
		...complianceDashboardQuery,
		refetchInterval: hasActiveScans ? 30000 : 120000,
	});

	const { data: dashboard, isLoading } = dashboardQuery;

	const hostsQuery = useQuery({
		queryKey: ["hosts-list"],
		queryFn: () => adminHostsAPI.list().then((res) => res.data),
		staleTime: 60000,
		select: (data) => ({ hosts: data.data || [] }),
	});

	const hostsData = hostsQuery.data;

	// update_interval drives the host picker's reporting dot, the same ×2
	// boundary the Hosts table and HostStatusPills use.
	const { data: complianceSettings } = useQuery({
		queryKey: ["settings", "public"],
		queryFn: () => settingsAPI.getPublic().then((res) => res.data),
		staleTime: 5 * 60 * 1000,
	});
	const updateIntervalMinutes = (() => {
		const parsed = Number.parseInt(complianceSettings?.update_interval, 10);
		return Number.isFinite(parsed) && parsed > 0 ? parsed : 60;
	})();

	// Track active scans and notify when they complete
	useEffect(() => {
		const activeScans = activeScansData?.activeScans || [];
		const current = new Map(activeScans.map((s) => [s.id, s.hostId]));
		const activeHostIds = new Set(activeScans.map((s) => s.hostId));

		let finished = false;
		let completed = false;
		for (const [prevId, prevHostId] of prevActiveScanIds.current) {
			if (current.has(prevId) || activeHostIds.has(prevHostId)) continue;
			finished = true;
			if (!cancelledHostIds.current.has(prevHostId)) completed = true;
		}
		if (finished) {
			queryClient.invalidateQueries({ queryKey: ["compliance-dashboard"] });
			if (completed) toast.success("Compliance scan completed");
		}
		for (const hostId of cancelledHostIds.current) {
			if (!activeHostIds.has(hostId)) cancelledHostIds.current.delete(hostId);
		}

		// Remove pending scans that now appear as real active scans
		setPendingScans((prev) => prev.filter((p) => !activeHostIds.has(p.hostId)));

		prevActiveScanIds.current = current;
	}, [activeScansData, queryClient, toast]);

	// Check if pending scans have completed (scan records appear in dashboard)
	useEffect(() => {
		if (pendingScans.length === 0 || !dashboard?.recent_scans) return;

		const recentScans = dashboard.recent_scans || [];
		const completedPending = [];

		for (const pending of pendingScans) {
			const pendingStart = new Date(pending.startedAt).getTime();
			const hasCompletedScan = recentScans.some((scan) => {
				const scanComplete = new Date(scan.completed_at).getTime();
				return scan.host_id === pending.hostId && scanComplete > pendingStart;
			});
			if (hasCompletedScan) {
				completedPending.push(pending.hostId);
			}
		}

		if (completedPending.length > 0) {
			setPendingScans((prev) =>
				prev.filter((p) => !completedPending.includes(p.hostId)),
			);
			if (completedPending.length === 1) {
				const completed = pendingScans.find(
					(p) => p.hostId === completedPending[0],
				);
				toast.success(`Scan completed for ${completed?.hostName || "host"}`);
			} else {
				toast.success(`${completedPending.length} scans completed`);
			}
		}
	}, [dashboard?.recent_scans, pendingScans, toast]);

	// Clear stale pending scans after 60 seconds
	useEffect(() => {
		if (pendingScans.length === 0) return;

		const interval = setInterval(() => {
			const now = Date.now();
			setPendingScans((prev) =>
				prev.filter((p) => {
					const age = now - new Date(p.startedAt).getTime();
					return age < 60000; // Remove after 60 seconds
				}),
			);
		}, 5000); // Check every 5 seconds

		return () => clearInterval(interval);
	}, [pendingScans.length]);

	// Bulk scan mutation
	const bulkScanMutation = useMutation({
		mutationFn: (data) =>
			complianceAPI.triggerBulkScan(data.hostIds, data.options),
		onSuccess: (response) => {
			setBulkScanResult(response.data);
			queryClient.invalidateQueries({ queryKey: ["compliance-active-scans"] });
			const { success, failed } = response.data.summary || {};

			// Track triggered hosts as pending scans for immediate UI feedback
			for (const t of response.data.triggered || []) {
				cancelledHostIds.current.delete(t.hostId);
			}
			if (response.data.triggered?.length > 0) {
				const newPending = response.data.triggered.map((t) => ({
					id: `pending-${t.hostId}`,
					hostId: t.hostId,
					hostName: t.hostName,
					profileType: response.data.profile_type,
					startedAt: new Date().toISOString(),
					isPending: true,
					connected: true,
				}));
				setPendingScans((prev) => [...prev, ...newPending]);
			}

			if (failed === 0) {
				toast.success(`Started ${success} compliance scan(s)`);
				// Auto-close modal after 3 seconds if all succeeded
				setTimeout(() => {
					setShowBulkScanModal(false);
					setBulkScanResult(null);
					setSelectedHosts([]);
				}, 3000);
			} else {
				toast.warning(`Started ${success} scan(s), ${failed} failed`);
			}
		},
		onError: (error) => {
			const errorMsg = error.response?.data?.error || error.message;
			toast.error(`Bulk scan failed: ${errorMsg}`);
		},
	});

	// Single-host scan trigger (for RUN column in hosts table)
	const triggerSingleScanMutation = useMutation({
		mutationFn: ({ hostId }) =>
			complianceAPI.triggerScan(hostId, { profile_type: "all" }),
		onSuccess: (response, { hostId, hostName }) => {
			const connected = response?.data?.agentConnected !== false;
			cancelledHostIds.current.delete(hostId);
			queryClient.invalidateQueries({ queryKey: ["compliance-active-scans"] });
			setPendingScans((prev) => [
				...prev,
				{
					id: `pending-${hostId}`,
					hostId,
					hostName: hostName || "Host",
					profileType: "all",
					startedAt: new Date().toISOString(),
					isPending: true,
					connected,
				},
			]);
			if (connected) {
				toast.success(`Scan started for ${hostName || "host"}`);
			} else {
				toast.info(
					`Scan queued. ${hostName || "The host"} is offline; it will start when the agent reconnects.`,
				);
			}
		},
		onError: (error, { hostName }) => {
			const errorMsg = error.response?.data?.error || error.message;
			if (error.response?.status === 409) {
				queryClient.invalidateQueries({
					queryKey: ["compliance-active-scans"],
				});
				toast.info(`${hostName || "Host"}: ${errorMsg}`);
				return;
			}
			toast.error(`Scan failed for ${hostName || "host"}: ${errorMsg}`);
		},
	});

	const cancelScanMutation = useMutation({
		mutationFn: ({ hostId }) => complianceAPI.cancelScan(hostId),
		onSuccess: (response, { hostId, hostName }) => {
			if (response?.data?.agentNotified === false) {
				toast.warning(
					`Scan cancelled for ${hostName || "host"}, but the agent could not be reached and may still finish it`,
				);
			} else {
				toast.success(`Scan cancelled for ${hostName || "host"}`);
			}
			const shownActive = [...prevActiveScanIds.current.values()].includes(
				hostId,
			);
			if (response?.data?.scansCancelled > 0 || shownActive) {
				cancelledHostIds.current.add(hostId);
			}
			setPendingScans((prev) => prev.filter((p) => p.hostId !== hostId));
			queryClient.invalidateQueries({ queryKey: ["compliance-active-scans"] });
			queryClient.invalidateQueries({ queryKey: ["compliance-dashboard"] });
			queryClient.invalidateQueries({ queryKey: ["compliance-scan-history"] });
		},
		onError: (error, { hostName }) => {
			const errorMsg = error.response?.data?.error || error.message;
			toast.error(
				`Failed to cancel scan for ${hostName || "host"}: ${errorMsg}`,
			);
		},
	});

	const header = (
		<PageHeader
			tabs={
				<HeaderTabs
					tabs={COMPLIANCE_TABS}
					active={activeTab}
					onChange={setActiveTab}
					label="Compliance sections"
				/>
			}
			actions={
				<HeaderIconButton
					icon={RefreshCw}
					label="Refresh compliance data"
					onClick={refresh}
					disabled={isRefreshing}
					spinning={isRefreshing}
				/>
			}
		/>
	);

	if (isLoading) {
		return (
			<>
				{header}
				<div className="flex items-center justify-center h-64">
					<div className="animate-spin rounded-full h-8 w-8 border-b-2 border-primary-500"></div>
				</div>
			</>
		);
	}

	if (failedToLoad(dashboardQuery)) {
		return (
			<>
				{header}
				<LoadError query={dashboardQuery} what="the compliance dashboard" />
			</>
		);
	}

	const {
		summary,
		hosts_with_latest_scan,
		worst_hosts,
		top_failing_rules,
		top_warning_rules,
		_profile_distribution,
		_severity_breakdown,
	} = dashboard || {};

	const allHostsTableRows = hosts_with_latest_scan || [];
	// Rows expose which scanners a host has enabled, not the profile type of its
	// latest scan, so the filter matches on scanner enablement. Note
	// docker_enabled is the Docker integration and is not the same thing as
	// Docker Bench scanning.
	const isMacRow = (row) =>
		row.is_macos ??
		(row.os_type
			? isMacOSHost({ os_type: row.os_type })
			: row.score_scan_type === "mscp");
	const osScannerOf = (row) => {
		if (isMacRow(row)) return "mscp";
		const windows = row.os_type
			? hostIsWindows(row)
			: row.score_scan_type === "windows-baseline";
		return windows ? "windows-baseline" : "openscap";
	};
	const matchesProfileType = (row) => {
		if (profileTypeFilter === "docker-bench")
			return row.compliance_docker_bench_enabled;
		if (profileTypeFilter !== "all")
			return (
				row.compliance_openscap_enabled &&
				osScannerOf(row) === profileTypeFilter
			);
		return true;
	};
	const hostsTableRows = (
		tableFilter === "never-scanned"
			? allHostsTableRows.filter((row) => row.last_scan_date == null)
			: allHostsTableRows.filter(
					(row) =>
						row.compliance_enabled || row.compliance_docker_bench_enabled,
				)
	).filter(matchesProfileType);

	// Combine real active scans with pending scans for display
	const realActiveScans = activeScansData?.activeScans || [];
	const activeScans = [...pendingScans, ...realActiveScans];

	const _filteredWorstHosts =
		worst_hosts?.filter((host) => {
			if (profileTypeFilter === "all") return true;
			return host.compliance_profiles?.type === profileTypeFilter;
		}) || [];

	const _filteredTopFailingRules =
		top_failing_rules?.filter((rule) => {
			if (profileTypeFilter === "all") return true;
			return rule.profile_type === profileTypeFilter;
		}) || [];

	const _filteredTopWarningRules =
		top_warning_rules?.filter((rule) => {
			if (profileTypeFilter === "all") return true;
			return rule.profile_type === profileTypeFilter;
		}) || [];

	// Get display name for current filter
	const getFilterDisplayName = () => {
		return profileTypeFilter === "all"
			? "All Scans"
			: profileTypeLabel(profileTypeFilter);
	};

	const clearProfileTypeFilter = () => {
		setProfileTypeFilter("all");
		const params = new URLSearchParams(searchParams);
		params.delete("profile_type");
		setSearchParams(params, { replace: true });
	};

	const openHostScanResults = (row, status) => {
		const bothScanners =
			row.compliance_openscap_enabled && row.compliance_docker_bench_enabled;
		setScanResultsFilters({
			status,
			host_id: row.host_id,
			profile_type: bothScanners ? row.score_scan_type || "" : "",
		});
		setActiveTab("scan-results");
	};

	const allHosts = hostsData?.hosts || [];

	const handleToggleHost = (hostId) => {
		setSelectedHosts((prev) =>
			prev.includes(hostId)
				? prev.filter((id) => id !== hostId)
				: [...prev, hostId],
		);
	};

	const handleSelectAll = () => {
		if (selectedHosts.length === allHosts.length) {
			setSelectedHosts([]);
		} else {
			setSelectedHosts(allHosts.map((h) => h.id));
		}
	};

	const handleBulkScan = () => {
		if (selectedHosts.length === 0) return;
		bulkScanMutation.mutate({
			hostIds: selectedHosts,
			options: bulkScanOptions,
		});
	};

	const offRows = allHostsTableRows.filter(
		(row) => !(row.compliance_enabled || row.compliance_docker_bench_enabled),
	);
	const defaultHostsView =
		tableFilter !== "never-scanned" && profileTypeFilter === "all";
	const showComplianceOffState =
		defaultHostsView && hostsTableRows.length === 0 && offRows.length > 0;
	const showComplianceOffNote =
		defaultHostsView && hostsTableRows.length > 0 && offRows.length > 0;
	const offHostsSentence =
		offRows.length === 1
			? "Your host does not have compliance scanning turned on."
			: `None of your ${offRows.length} hosts has compliance scanning turned on.`;

	const scanStateFor = (row) => {
		const active_scan = activeScans.find((s) => s.hostId === row.host_id);
		return {
			active_scan,
			is_scanning:
				!!active_scan ||
				(triggerSingleScanMutation.isPending &&
					triggerSingleScanMutation.variables?.hostId === row.host_id),
			is_cancelling:
				cancelScanMutation.isPending &&
				cancelScanMutation.variables?.hostId === row.host_id,
			is_waiting: scanWaitsForHost(active_scan),
		};
	};

	const rowStatusLabel = (row) =>
		row.score == null
			? "Not scanned"
			: {
					compliant: "Compliant",
					warning: "Warning",
					critical: "Critical",
				}[hostComplianceStatus(row)];

	const statusIcon = (row, size) => {
		if (row.score == null) {
			return (
				<ShieldOff
					className={`${size} text-secondary-400 dark:text-white`}
					title="Not scanned"
				/>
			);
		}
		const status = hostComplianceStatus(row);
		if (status === "compliant") {
			return (
				<ShieldCheck
					className={`${size} text-green-600 dark:text-green-400`}
					title="Compliant"
				/>
			);
		}
		if (status === "warning") {
			return (
				<AlertTriangle
					className={`${size} text-yellow-600 dark:text-yellow-400`}
					title="Warning"
				/>
			);
		}
		return (
			<ShieldAlert
				className={`${size} text-red-600 dark:text-red-400`}
				title="Critical"
			/>
		);
	};

	const lastActivityText = (row, st) => {
		if (st.is_waiting) return "Queued, host offline";
		if (st.is_scanning) {
			return st.active_scan?.isPending
				? "Starting..."
				: profileTypeLabel(st.active_scan?.profileType, "Scanning...");
		}
		if (!row.last_scan_date) return "Never scanned";
		return `${row.last_activity_title || "Scan"} · ${formatDistanceToNow(new Date(row.last_scan_date), { addSuffix: true })}`;
	};

	const modeBadge = (row) =>
		row.compliance_mode === "disabled" ? (
			<span className="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium bg-secondary-100 text-secondary-600 dark:bg-secondary-700 dark:text-white">
				Disabled
			</span>
		) : (
			<span
				className={`inline-flex items-center px-2 py-0.5 rounded text-xs font-medium ${
					row.compliance_mode === "on-demand"
						? "bg-amber-100 text-amber-800 dark:bg-amber-900/30 dark:text-amber-400"
						: "bg-blue-100 text-blue-800 dark:bg-blue-900/30 dark:text-blue-400"
				}`}
			>
				{row.compliance_mode === "on-demand" ? "On-demand" : "Scheduled"}
			</span>
		);

	const scannersText = (row) => {
		const osScanner = OS_SCANNER_NAMES[osScannerOf(row)];
		if (row.compliance_enabled && row.docker_enabled) {
			return `${osScanner}, Docker`;
		}
		if (row.compliance_enabled) return osScanner;
		return row.docker_enabled ? "Docker" : " -";
	};

	const renderRunButton = (row, st, size, iconSize) => {
		const hostName = row.friendly_name || row.hostname || "Host";
		if (st.is_scanning) {
			const title = st.is_cancelling
				? "Cancelling..."
				: st.is_waiting
					? "Cancel queued scan"
					: "Cancel running scan";
			return (
				<button
					type="button"
					onClick={() =>
						cancelScanMutation.mutate({ hostId: row.host_id, hostName })
					}
					disabled={st.is_cancelling}
					className={`inline-flex items-center justify-center ${size} border border-transparent rounded text-white bg-red-600 hover:bg-red-700 focus:outline-none focus:ring-2 focus:ring-offset-2 focus:ring-red-500 transition-colors duration-200 disabled:opacity-50 disabled:cursor-not-allowed`}
					title={title}
					aria-label={`${title} on ${hostName}`}
				>
					{st.is_cancelling ? (
						<RefreshCw className={`${iconSize} animate-spin`} />
					) : (
						<StopCircle className={iconSize} />
					)}
				</button>
			);
		}
		return (
			<button
				type="button"
				onClick={() =>
					triggerSingleScanMutation.mutate({ hostId: row.host_id, hostName })
				}
				disabled={triggerSingleScanMutation.isPending}
				className={`inline-flex items-center justify-center ${size} border border-transparent rounded text-white bg-green-600 hover:bg-green-700 focus:outline-none focus:ring-2 focus:ring-offset-2 focus:ring-green-500 transition-colors duration-200 disabled:opacity-50 disabled:cursor-not-allowed`}
				title="Run compliance scan"
				aria-label={`Run compliance scan on ${hostName}`}
			>
				<Play className={iconSize} />
			</button>
		);
	};

	const _openBulkScanModal = () => {
		setBulkScanResult(null);
		setShowBulkScanModal(true);
	};

	return (
		<div className="space-y-6">
			{header}

			<ComplianceStats
				summary={summary}
				neverScannedActive={tableFilter === "never-scanned"}
				onNeverScanned={() => {
					setTableFilter((prev) =>
						prev === "never-scanned" ? null : "never-scanned",
					);
					setActiveTab("hosts");
				}}
			/>
			<ComplianceCoverageNote
				summary={summary}
				recentScans={dashboard?.recent_scans}
			/>

			{/* ==================== HOSTS TAB ==================== */}
			{activeTab === "hosts" && (
				<div className="card p-4 md:p-6">
					{tableFilter === "never-scanned" && (
						<p className="text-sm text-primary-600 dark:text-primary-400 mb-4">
							Showing never-scanned hosts only. Click the Never scanned card
							again to clear.
						</p>
					)}
					{profileTypeFilter !== "all" && (
						<div className="flex flex-wrap items-center gap-2 mb-4">
							<p className="text-sm text-primary-600 dark:text-primary-400">
								Showing hosts with {getFilterDisplayName()} scanning enabled.
							</p>
							<button
								type="button"
								onClick={clearProfileTypeFilter}
								className="inline-flex items-center gap-1 min-h-[44px] px-2 text-sm font-medium text-primary-600 dark:text-primary-400 hover:text-primary-700 dark:hover:text-primary-300"
							>
								<X className="h-3.5 w-3.5" />
								Clear filter
							</button>
						</div>
					)}
					{showComplianceOffState ? (
						<div className="text-center py-12" data-testid="compliance-off">
							<ShieldOff className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
							<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-2">
								Compliance scanning is off
							</h3>
							<p className="text-secondary-600 dark:text-white max-w-xl mx-auto">
								{offHostsSentence} Hosts that have never been scanned are
								counted under Never scanned.{" "}
								{canTurnOnCompliance
									? "Turn on Compliance scanning in a host policy's Integrations section, then Apply it to the hosts."
									: "Someone who can manage host policies can turn it on in a host policy under Host Policies."}
							</p>
							<div className="mt-6 flex flex-wrap items-center justify-center gap-3">
								{canTurnOnCompliance && (
									<Link
										to="/policies"
										className="btn-primary inline-flex items-center gap-2 min-h-[44px] sm:min-h-0"
									>
										<ShieldCheck className="h-4 w-4" />
										Open Host Policies
									</Link>
								)}
								<button
									type="button"
									onClick={() => setTableFilter("never-scanned")}
									className="btn-outline min-h-[44px] sm:min-h-0"
								>
									Show never-scanned hosts
								</button>
							</div>
						</div>
					) : (
						<>
							{showComplianceOffNote && (
								<div
									className="mb-4 flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-secondary-600 dark:text-secondary-300"
									data-testid="compliance-off-note"
								>
									<span>
										{offRows.length}{" "}
										{offRows.length === 1 ? "host is" : "hosts are"} not listed
										because compliance scanning is off for{" "}
										{offRows.length === 1 ? "it" : "them"}.
									</span>
									<button
										type="button"
										onClick={() => setTableFilter("never-scanned")}
										className="min-h-[44px] sm:min-h-0 font-medium text-primary-600 dark:text-primary-400 hover:underline"
									>
										Show never-scanned hosts
									</button>
									{canTurnOnCompliance && (
										<Link
											to="/policies"
											className="min-h-[44px] sm:min-h-0 inline-flex items-center font-medium text-primary-600 dark:text-primary-400 hover:underline"
										>
											Turn it on in Host Policies
										</Link>
									)}
								</div>
							)}
							<div className="md:hidden space-y-3">
								{hostsTableRows.length === 0 ? (
									<p className="py-8 text-center text-secondary-500 dark:text-white">
										No hosts
									</p>
								) : (
									hostsTableRows.map((row) => {
										const st = scanStateFor(row);
										const status = rowStatusLabel(row);
										return (
											<div
												key={row.host_id}
												data-testid="compliance-host-card"
												className="card p-4 space-y-3"
											>
												<div className="flex items-start justify-between gap-3">
													<div className="min-w-0 flex-1">
														<Link
															to={`/compliance/hosts/${row.host_id}`}
															className="block text-base font-semibold text-secondary-900 dark:text-white hover:underline truncate"
														>
															{row.friendly_name || row.hostname || " -"}
														</Link>
														<p className="mt-1 flex items-center gap-1.5 text-sm text-secondary-600 dark:text-secondary-300">
															{statusIcon(row, "h-4 w-4")}
															<span>
																{status}
																{row.score != null
																	? ` (${Math.round(row.score)}%)`
																	: ""}
															</span>
														</p>
														<p className="mt-1 text-xs text-secondary-500 dark:text-secondary-400 truncate">
															{lastActivityText(row, st)}
														</p>
													</div>
													{renderRunButton(
														row,
														st,
														"min-w-[44px] min-h-[44px] flex-shrink-0",
														"h-5 w-5",
													)}
												</div>
												{row.passed != null && (
													<div className="grid grid-cols-3 gap-2 text-center text-sm">
														<button
															type="button"
															onClick={() => openHostScanResults(row, "pass")}
															className={`min-h-[44px] rounded-md bg-secondary-50 dark:bg-secondary-700 font-medium tabular-nums ${
																row.passed > 0
																	? "text-success-600 dark:text-success-400"
																	: "text-secondary-900 dark:text-white"
															}`}
														>
															{row.passed} passed
														</button>
														<button
															type="button"
															onClick={() => openHostScanResults(row, "fail")}
															className={`min-h-[44px] rounded-md bg-secondary-50 dark:bg-secondary-700 font-medium tabular-nums ${
																row.failed > 0
																	? "text-danger-600 dark:text-danger-400"
																	: "text-secondary-900 dark:text-white"
															}`}
														>
															{row.failed} failed
														</button>
														<button
															type="button"
															onClick={() =>
																openHostScanResults(row, "skipped")
															}
															className="min-h-[44px] rounded-md bg-secondary-50 dark:bg-secondary-700 text-secondary-600 dark:text-white font-medium tabular-nums"
														>
															{row.skipped} skipped
														</button>
													</div>
												)}
												<div className="pt-2 border-t border-secondary-200 dark:border-secondary-600 flex flex-wrap items-center gap-2 text-xs">
													{modeBadge(row)}
													<span className="text-secondary-600 dark:text-secondary-300">
														{scannersText(row)}
													</span>
												</div>
											</div>
										);
									})
								)}
							</div>
							<TableShell className="hidden md:block">
								<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
									<thead className="bg-secondary-50 dark:bg-secondary-700">
										<tr>
											<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap w-16">
												Run
											</th>
											<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
												Host name
											</th>
											<th
												className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white w-12"
												title="Compliance status"
											>
												Status
											</th>
											<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
												Last activity
											</th>
											<th className="px-4 py-2 text-right text-xs font-medium text-secondary-500 dark:text-white">
												Passed
											</th>
											<th className="px-4 py-2 text-right text-xs font-medium text-secondary-500 dark:text-white">
												Failed
											</th>
											<th className="px-4 py-2 text-right text-xs font-medium text-secondary-500 dark:text-white">
												Skipped
											</th>
											<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
												Scanner status
											</th>
											<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
												Mode
											</th>
											<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
												Scanners
											</th>
										</tr>
									</thead>
									<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600 text-sm">
										{hostsTableRows.length === 0 ? (
											<tr>
												<td
													colSpan={10}
													className="px-4 py-8 text-center text-secondary-500 dark:text-white"
												>
													No hosts
												</td>
											</tr>
										) : (
											hostsTableRows.map((row) => {
												const st = scanStateFor(row);
												return (
													<tr
														key={row.host_id}
														className={
															st.is_scanning && !st.is_waiting
																? "bg-blue-950/30 dark:bg-blue-950/30 hover:bg-blue-950/40 dark:hover:bg-blue-950/40"
																: "hover:bg-secondary-50 dark:hover:bg-secondary-700"
														}
													>
														<td className="px-4 py-2 whitespace-nowrap">
															{renderRunButton(
																row,
																st,
																"w-6 h-6",
																"h-3.5 w-3.5",
															)}
														</td>
														<td className="px-4 py-2 whitespace-nowrap">
															<Link
																to={`/compliance/hosts/${row.host_id}`}
																className="text-secondary-900 dark:text-white hover:text-primary-600 dark:hover:text-primary-400 hover:underline font-medium"
															>
																{row.friendly_name || row.hostname || " -"}
															</Link>
														</td>
														<td
															className="px-4 py-2 whitespace-nowrap"
															title={
																row.score != null
																	? `${rowStatusLabel(row)}${row.score_profile_name ? ` · ${row.score_profile_name}` : ""} (${Math.round(row.score)}%)`
																	: undefined
															}
														>
															{statusIcon(row, "h-5 w-5")}
														</td>
														<td
															className="px-4 py-2 whitespace-nowrap text-secondary-700 dark:text-white"
															title={
																st.is_waiting
																	? "Host offline. The scan starts when the agent reconnects."
																	: st.is_scanning
																		? `Scan running${st.active_scan?.startedAt ? ` · started ${formatDistanceToNow(new Date(st.active_scan.startedAt), { addSuffix: true })}` : ""}`
																		: row.last_scan_date
																			? `${row.last_activity_title || "Scan"} · ${formatDistanceToNow(new Date(row.last_scan_date), { addSuffix: true })}`
																			: undefined
															}
														>
															{st.is_waiting ? (
																<span className="inline-flex items-center gap-1.5 text-warning-700 dark:text-warning-300">
																	<Clock className="h-3 w-3" />
																	<span className="text-xs font-medium">
																		Queued, host offline
																	</span>
																</span>
															) : st.is_scanning ? (
																<span className="inline-flex items-center gap-1.5 text-blue-400">
																	<RefreshCw className="h-3 w-3 animate-spin" />
																	<span className="text-xs font-medium">
																		{st.active_scan?.isPending
																			? "Starting..."
																			: profileTypeLabel(
																					st.active_scan?.profileType,
																					"Scanning...",
																				)}
																	</span>
																</span>
															) : (
																row.last_activity_title ||
																(row.last_scan_date ? "Scan" : " -")
															)}
														</td>
														<td className="px-4 py-2 text-right whitespace-nowrap">
															{row.passed != null ? (
																<button
																	type="button"
																	onClick={() =>
																		openHostScanResults(row, "pass")
																	}
																	className={`hover:underline font-medium tabular-nums ${
																		row.passed > 0
																			? "text-success-600 dark:text-success-400"
																			: "text-secondary-900 dark:text-white"
																	}`}
																	title="View passing rules for this host"
																>
																	{row.passed}
																</button>
															) : (
																" -"
															)}
														</td>
														<td className="px-4 py-2 text-right whitespace-nowrap">
															{row.failed != null ? (
																<button
																	type="button"
																	onClick={() =>
																		openHostScanResults(row, "fail")
																	}
																	className={`hover:underline font-medium tabular-nums ${
																		row.failed > 0
																			? "text-danger-600 dark:text-danger-400"
																			: "text-secondary-900 dark:text-white"
																	}`}
																	title="View failing rules for this host"
																>
																	{row.failed}
																</button>
															) : (
																" -"
															)}
														</td>
														<td className="px-4 py-2 text-right whitespace-nowrap">
															{row.skipped != null ? (
																<button
																	type="button"
																	onClick={() =>
																		openHostScanResults(row, "skipped")
																	}
																	className="text-secondary-600 dark:text-white hover:underline font-medium tabular-nums"
																	title="View skipped/N/A rules for this host"
																>
																	{row.skipped}
																</button>
															) : (
																" -"
															)}
														</td>
														<td className="px-4 py-2 whitespace-nowrap">
															<span
																className={`inline-flex items-center px-2 py-0.5 rounded text-xs font-medium ${
																	row.scanner_status === "Scanned"
																		? "bg-green-100 text-green-800 dark:bg-green-900/30 dark:text-green-400"
																		: row.scanner_status === "Enabled"
																			? "bg-blue-100 text-blue-800 dark:bg-blue-900/30 dark:text-blue-400"
																			: "bg-secondary-100 text-secondary-700 dark:bg-secondary-700 dark:text-white"
																}`}
															>
																{row.scanner_status}
															</span>
														</td>
														<td className="px-4 py-2 whitespace-nowrap">
															{modeBadge(row)}
														</td>
														<td className="px-4 py-2 whitespace-nowrap text-secondary-700 dark:text-white">
															{scannersText(row)}
														</td>
													</tr>
												);
											})
										)}
									</tbody>
								</table>
							</TableShell>
						</>
					)}
				</div>
			)}

			{/* Bulk Scan Modal */}
			{showBulkScanModal && (
				<ModalPortal>
					<div className="fixed inset-0 bg-black/50 flex items-center justify-center z-[120]">
						<div
							ref={bulkScanPanelRef}
							role="dialog"
							aria-modal="true"
							aria-labelledby="bulk-compliance-scan-title"
							className="bg-white dark:bg-secondary-800 rounded-lg border border-secondary-200 dark:border-secondary-700 w-full max-w-2xl max-h-[80vh] overflow-hidden"
						>
							{/* Modal Header */}
							<div className="flex items-center justify-between p-4 border-b border-secondary-200 dark:border-secondary-700">
								<h2
									id="bulk-compliance-scan-title"
									className="text-lg font-semibold text-secondary-900 dark:text-white"
								>
									Bulk Compliance Scan
								</h2>
								<button
									type="button"
									aria-label="Close"
									onClick={() => {
										setShowBulkScanModal(false);
										setBulkScanResult(null);
									}}
									className="text-secondary-500 hover:text-secondary-700 dark:text-white dark:hover:text-white"
								>
									<X className="h-5 w-5" />
								</button>
							</div>

							{/* Modal Body */}
							<div className="p-4 space-y-4 max-h-[60vh] overflow-y-auto">
								{/* Scan Options */}
								<div className="space-y-3">
									<h3 className="text-sm font-medium text-secondary-900 dark:text-white">
										Scan Options
									</h3>
									<div className="flex flex-wrap gap-4">
										<div className="flex-1 min-w-[200px]">
											<label className="block text-xs text-secondary-700 dark:text-white mb-1">
												Profile Type
											</label>
											<select
												value={bulkScanOptions.profileType}
												onChange={(e) =>
													setBulkScanOptions((prev) => ({
														...prev,
														profileType: e.target.value,
													}))
												}
												className="w-full px-3 py-2 bg-white dark:bg-secondary-700 border border-secondary-300 dark:border-secondary-600 rounded-lg text-secondary-900 dark:text-white text-sm"
											>
												<option value="all">All Profiles</option>
												<option value="openscap">OpenSCAP Only</option>
												<option value="docker-bench">Docker Bench Only</option>
											</select>
										</div>
										<div className="flex items-center gap-2">
											<Toggle
												id="enableRemediation"
												size="sm"
												checked={bulkScanOptions.enableRemediation}
												onChange={(checked) =>
													setBulkScanOptions((prev) => ({
														...prev,
														enableRemediation: checked,
													}))
												}
											/>
											<label
												htmlFor="enableRemediation"
												className="text-sm text-secondary-900 dark:text-white"
											>
												Enable Remediation
											</label>
										</div>
										{bulkScanOptions.enableRemediation &&
											allHosts.some(
												(h) => selectedHosts.includes(h.id) && isMacOSHost(h),
											) && (
												<p className="w-full text-xs text-secondary-600 dark:text-secondary-300">
													{MSCP_REPORT_ONLY_NOTE}
												</p>
											)}
										{bulkScanOptions.enableRemediation &&
											allHosts.some(
												(h) => selectedHosts.includes(h.id) && hostIsWindows(h),
											) && (
												<p className="w-full text-xs text-secondary-600 dark:text-secondary-300">
													{WINDOWS_REPORT_ONLY_NOTE}
												</p>
											)}
									</div>
								</div>

								{/* Host Selection */}
								<div className="space-y-3">
									<div className="flex items-center justify-between">
										<h3 className="text-sm font-medium text-secondary-900 dark:text-white">
											Select Hosts ({selectedHosts.length} of {allHosts.length})
										</h3>
										<button
											onClick={handleSelectAll}
											className="text-xs text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300"
										>
											{selectedHosts.length === allHosts.length
												? "Deselect All"
												: "Select All"}
										</button>
									</div>
									<LoadError query={hostsQuery} what="the hosts" compact />
									<div className="grid grid-cols-1 md:grid-cols-2 gap-2 max-h-[200px] overflow-y-auto">
										{allHosts.map((host) => {
											const reportingState = isReadOnlyHost(host)
												? "read_only"
												: hasNeverReported(host)
													? "awaiting"
													: deriveReportingStateByTime(
															host.last_update,
															updateIntervalMinutes,
														);
											const dotVariant =
												reportingState === "read_only"
													? {
															className: "bg-warning-500",
															label: READ_ONLY_LABEL,
														}
													: reportingState === "awaiting"
														? {
																className: "bg-secondary-400",
																label: "Awaiting first report",
															}
														: reportingState === "reporting"
															? {
																	className: "bg-success-500",
																	label: "Reporting",
																}
															: reportingState === "overdue"
																? {
																		className: "bg-warning-500",
																		label: "Overdue",
																	}
																: {
																		className: "bg-danger-500",
																		label: "Not reporting",
																	};
											return (
												<label
													key={host.id}
													className={`flex items-center gap-3 p-2 rounded-lg cursor-pointer transition-colors ${
														selectedHosts.includes(host.id)
															? "bg-primary-50 dark:bg-primary-900/30 border border-primary-300 dark:border-primary-700"
															: "bg-secondary-50 dark:bg-secondary-700/50 border border-secondary-200 dark:border-secondary-600 hover:border-secondary-300 dark:hover:border-secondary-500"
													}`}
												>
													<input
														type="checkbox"
														checked={selectedHosts.includes(host.id)}
														onChange={() => handleToggleHost(host.id)}
														className="w-4 h-4 rounded bg-white dark:bg-secondary-700 border-secondary-300 dark:border-secondary-600"
													/>
													<div className="flex-1 min-w-0">
														<p className="text-sm font-medium text-secondary-900 dark:text-white truncate">
															{host.friendly_name || host.hostname}
														</p>
														<p className="text-xs text-secondary-500 dark:text-white truncate">
															{host.hostname}
														</p>
													</div>
													<div
														className={`w-2 h-2 rounded-full flex-shrink-0 ${dotVariant.className}`}
														title={dotVariant.label}
													/>
													<span className="sr-only">{dotVariant.label}</span>
												</label>
											);
										})}
									</div>
								</div>

								{/* Results */}
								{bulkScanResult && (
									<div
										className={`p-3 rounded-lg ${bulkScanResult.summary?.failed > 0 ? "bg-warning-50 dark:bg-warning-900/30 border border-warning-300 dark:border-warning-700" : "bg-success-50 dark:bg-success-900/30 border border-success-300 dark:border-success-700"}`}
									>
										<p
											className={`text-sm font-medium ${bulkScanResult.summary?.failed > 0 ? "text-warning-800 dark:text-warning-300" : "text-success-800 dark:text-success-300"}`}
										>
											{bulkScanResult.message}
										</p>
										{bulkScanResult.failed?.length > 0 && (
											<div className="mt-2 text-xs text-warning-700 dark:text-warning-400">
												<p>Failed hosts:</p>
												<ul className="list-disc list-inside">
													{bulkScanResult.failed.map((f) => (
														<li key={`failed-${f.hostName}`}>
															{f.hostName}: {f.error}
														</li>
													))}
												</ul>
											</div>
										)}
									</div>
								)}
							</div>

							{/* Modal Footer */}
							<div className="flex items-center justify-end gap-3 p-4 border-t border-secondary-200 dark:border-secondary-700">
								<button
									onClick={() => {
										setShowBulkScanModal(false);
										setBulkScanResult(null);
									}}
									className="px-4 py-2 text-secondary-700 hover:text-secondary-900 dark:text-white dark:hover:text-white transition-colors"
								>
									Cancel
								</button>
								<button
									onClick={handleBulkScan}
									disabled={
										selectedHosts.length === 0 || bulkScanMutation.isPending
									}
									className="btn-primary gap-2 disabled:opacity-50 disabled:cursor-not-allowed"
								>
									{bulkScanMutation.isPending ? (
										<>
											<RefreshCw className="h-4 w-4 animate-spin" />
											Triggering...
										</>
									) : (
										<>
											<Play className="h-4 w-4" />
											Scan {selectedHosts.length} Host
											{selectedHosts.length !== 1 ? "s" : ""}
										</>
									)}
								</button>
							</div>
						</div>
					</div>
				</ModalPortal>
			)}

			{/* ==================== SCAN RESULTS TAB ==================== */}
			{activeTab === "scan-results" && (
				<ScanResultsTab
					profileTypeFilter={profileTypeFilter}
					scannedHosts={hosts_with_latest_scan}
					initialFilters={scanResultsFilters}
				/>
			)}

			{/* ==================== HISTORY TAB ==================== */}
			{activeTab === "history" && (
				<ScanHistoryTab scanned_hosts={hosts_with_latest_scan} />
			)}

			{/* ==================== SETTINGS TAB ==================== */}
			{activeTab === "settings" && <ComplianceSettings />}
		</div>
	);
};

export default Compliance;

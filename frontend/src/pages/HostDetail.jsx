import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	Activity,
	AlertCircle,
	AlertTriangle,
	ArrowDown,
	ArrowLeft,
	ArrowUp,
	ArrowUpDown,
	Calendar,
	CheckCircle,
	CheckCircle2,
	ChevronLeft,
	ChevronRight,
	Clock,
	Cpu,
	Database,
	Download,
	ExternalLink,
	HardDrive,
	Key,
	Loader2,
	Lock,
	MemoryStick,
	MinusCircle,
	Monitor,
	Package,
	Play,
	Power,
	RefreshCw,
	Send,
	Server,
	Shield,
	SkipForward,
	Star,
	Terminal,
	Trash2,
	Wifi,
	Wrench,
	X,
} from "lucide-react";
import React, {
	useCallback,
	useEffect,
	useMemo,
	useRef,
	useState,
} from "react";
import { Link, useLocation, useNavigate, useParams } from "react-router-dom";
import { compactScanTime } from "../components/compliance/scanTime";
import UpdateStatusBadge from "../components/docker/UpdateStatusBadge";
import ErrorPanel from "../components/ErrorPanel";
import CountUp from "../components/glass/CountUp";
import { useGlassSegmented } from "../components/glass/useGlassSegmented";
import HostStatusPills from "../components/HostStatusPills";
import ApplyPendingModal from "../components/host/ApplyPendingModal";
import {
	AgentVersionIndicators,
	ConfigVersionValue,
	HostIdentityBanners,
} from "../components/host/HostIdentity";
import HostPolicyTab from "../components/host/HostPolicyTab";
import HostRebootCard from "../components/host/HostRebootCard";
import HostStatusSentence from "../components/host/HostStatusSentence";
import HypervisorCard from "../components/host/HypervisorCard";
import InstallWarningBanner from "../components/host/InstallWarningBanner";
import ReadOnlyHostBanner from "../components/host/ReadOnlyHostBanner";
import ReportRejectedBanner from "../components/host/ReportRejectedBanner";
import UpgradeMethodField from "../components/host/UpgradeMethodField";
import FavouriteStar from "../components/hosts/FavouriteStar";
import InlineEdit from "../components/InlineEdit";
import InlineMultiGroupEdit from "../components/InlineMultiGroupEdit";
import LoadError from "../components/LoadError";
import PageHeader, {
	HeaderIconButton,
	HeaderTabs,
} from "../components/layout/PageHeader";
import { PackageListDisplay } from "../components/PackageListDisplay";
import { PatchRunStatusBadge } from "../components/PatchRunStatusBadge";
import PatchWizard from "../components/PatchWizard";
import LatestRebootStatus from "../components/reboot/LatestRebootStatus";
import RebootHostsModal from "../components/reboot/RebootHostsModal";
import SshTerminal from "../components/SshTerminal";
import UpgradeRequiredContent from "../components/UpgradeRequiredContent";
import EmphasisFrame from "../components/ui/EmphasisFrame";
import ModalPortal from "../components/ui/ModalPortal";
import StatPill, { statPillGridClass } from "../components/ui/StatPill";
import TableShell from "../components/ui/TableShell";
import Toggle from "../components/ui/Toggle";
import Tooltip from "../components/ui/Tooltip";
import { useDialogFocus } from "../components/ui/useDialogFocus";
import { useAuth } from "../contexts/AuthContext";
import { useToast } from "../contexts/ToastContext";
import { MACOS_PATCH_ALL_TITLE } from "../ee/macos/macosAgent";
import HostVulnerabilitiesTab from "../ee/vulnerabilities/HostVulnerabilitiesTab";
import { useHostDetailTab } from "../hooks/useHostDetailTab";
import { usePageRefresh } from "../hooks/usePageRefresh";
import { useReadinessNotice } from "../hooks/useReadinessNotice";
import { useTick } from "../hooks/useTick";
import { hostFilterOptionsQuery } from "../queries/pageQueries";
import {
	adminHostsAPI,
	alertsAPI,
	dashboardAPI,
	formatDate,
	formatLiveUptime,
	hostGroupsAPI,
	repositoryAPI,
	settingsAPI,
} from "../utils/api";
import { complianceAPI } from "../utils/complianceApi";
import {
	MSCP_FALLBACK_PROFILES,
	PROFILE_TYPE_WINDOWS,
	pickComplianceProfile,
	readStoredComplianceProfile,
	storeComplianceProfile,
	WINDOWS_FALLBACK_PROFILES,
	windowsScannerNotice,
} from "../utils/complianceProfiles";
import { shortImageId } from "../utils/docker";
import {
	hostIsFreeBSD,
	hostIsWindows,
	isMacOSHost,
	showsSELinuxStatus,
} from "../utils/hostPlatform";
import { effectivePolicyQueryKey } from "../utils/hostPolicy";
import { hypervisorKeys, nodeSummaryQuery } from "../utils/hypervisorApi";
import {
	failedToLoad,
	failedUnknown,
	loadState,
	nullWhenMissing,
} from "../utils/loadErrors";
import { OSIcon } from "../utils/osIcons.jsx";
import { patchingAPI, patchRunsToast } from "../utils/patchingApi";
import {
	APPLY_DELIVERY,
	applyDeliveryToast,
	pendingApplyState,
	pendingConfigAPI,
} from "../utils/pendingConfig";
import { invalidateHostScope } from "../utils/queryScopes";
import {
	REBOOT_REASON_SHORT,
	rebootAvailability,
	rebootHostRecord,
} from "../utils/rebootApi";
import { getRemoteAccessTabs } from "../utils/remoteAccessTabs";
import { ssgContentBehind } from "../utils/ssgVersion";
import AgentActivityTab from "./hostdetail/AgentActivityTab";
import CredentialsModal from "./hostdetail/CredentialsModal";
import DeleteConfirmationModal from "./hostdetail/DeleteConfirmationModal";
import GuestsTab from "./hostdetail/GuestsTab";
import HostPatchActions, {
	hostSecurityPackagesKey,
} from "./hostdetail/HostPatchActions";
import PatchingRunOutput from "./hostdetail/PatchingRunOutput";

/**
 * Format a memory size (in GiB from the agent) for display.
 * Shows 2 decimal places with the GiB unit label.
 */
const format_memory_gib = (value) => {
	if (value == null) return null;
	const num = Number(value);
	if (Number.isNaN(num)) return null;
	return `${num.toFixed(2)} GiB`;
};

/**
 * Sentence explaining that disabling compliance leaves the scanning tools on
 * the host. Only shown when the agent has reported them as present.
 */
const compliance_tools_retained_text = (tools) => {
	const list = tools.join(" and ");
	return tools.length > 1
		? `${list} remain installed on this host. Disabling only stops scanning, so remove them manually if you want them gone.`
		: `${list} remains installed on this host. Disabling only stops scanning, so remove it manually if you want it gone.`;
};

// Ordered steps for compliance scanner installation (match agent step ids)
const DEFAULT_COMPLIANCE_PROFILES = [
	{
		id: "level1_server",
		name: "CIS Level 1 Server",
		type: "openscap",
		xccdf_id: "xccdf_org.ssgproject.content_profile_cis_level1_server",
	},
	{
		id: "level2_server",
		name: "CIS Level 2 Server",
		type: "openscap",
		xccdf_id: "xccdf_org.ssgproject.content_profile_cis_level2_server",
	},
	{
		id: "docker-bench",
		name: "Docker Bench",
		type: "docker-bench",
		xccdf_id: "docker-bench",
	},
];

const INSTALL_CHECKLIST_STEPS = [
	{ id: "detect_os", label: "Detect operating system" },
	{ id: "install_openscap", label: "Install OpenSCAP packages" },
	{ id: "verify_openscap", label: "Verify installation and SSG content" },
	{ id: "docker_bench", label: "Docker Bench (optional)" },
	{ id: "complete", label: "Complete" },
];

const useMinWidth = (px) => {
	const query = `(min-width: ${px}px)`;
	const [matches, setMatches] = useState(
		() => typeof window !== "undefined" && window.matchMedia?.(query).matches,
	);
	useEffect(() => {
		const mql = window.matchMedia?.(query);
		if (!mql) return undefined;
		const onChange = () => setMatches(mql.matches);
		onChange();
		mql.addEventListener?.("change", onChange);
		return () => mql.removeEventListener?.("change", onChange);
	}, [query]);
	return Boolean(matches);
};

const HostDetail = () => {
	const { hostId } = useParams();
	const navigate = useNavigate();
	const location = useLocation();
	const queryClient = useQueryClient();
	const toast = useToast();
	const {
		canManageCompliance,
		canManageHosts,
		canManagePatching,
		canManagePolicies,
		canRebootHosts,
		canUseRemoteAccess,
		hasModule,
	} = useAuth();
	const mayManageHost = canManageHosts();
	const [showCredentialsModal, setShowCredentialsModal] = useState(false);
	const [showRebootModal, setShowRebootModal] = useState(false);

	// Get plaintext API key from navigation state (only available immediately after host creation)
	const plaintextApiKey = location.state?.apiKey;
	const [showDeleteModal, setShowDeleteModal] = useState(false);
	const [activeTab, handleTabChange] = useHostDetailTab();
	const isDesktop = useMinWidth(768);
	const [dockerSubTab, setDockerSubTab] = useState("containers");
	const [patchingRunsSortField, setPatchingRunsSortField] =
		useState("created_at");
	const [patchingRunsSortDir, setPatchingRunsSortDir] = useState("desc");
	const [patchingRunsPage, setPatchingRunsPage] = useState(1);
	const [patchingRunsPageSize, setPatchingRunsPageSize] = useState(25);
	const [patchingRunsStatusFilter, setPatchingRunsStatusFilter] = useState("");
	const [patchingExpandedRunId, setPatchingExpandedRunId] = useState(null);
	// historyPage / historyLimit feed the host detail query's update_history
	// pagination. Since the inline Package Reports card and the standalone
	// history tab were both removed in v2.0.3 (merged into Agent Activity), the
	// page never advances — but the limit/offset still serves the same purpose
	// of capping the embedded update_history payload returned by the host
	// detail endpoint.
	const historyPage = 0;
	const historyLimit = 10;
	const [notes, setNotes] = useState("");
	const [notesMessage, setNotesMessage] = useState({ text: "", type: "" });
	const [updateMessage, setUpdateMessage] = useState({ text: "", jobId: "" });
	const [reportMessage, setReportMessage] = useState({ text: "", jobId: "" });
	const [integrationRefreshMessage, setIntegrationRefreshMessage] = useState({
		text: "",
		isError: false,
	});
	const [dockerRefreshMessage, setDockerRefreshMessage] = useState({
		text: "",
		isError: false,
	});
	// Compliance install job (Host Detail Compliance tab): progress and cancel
	const [complianceInstallJob, setComplianceInstallJob] = useState(null);
	const [complianceScanFeedback, setComplianceScanFeedback] = useState(null);
	const [complianceProfileChoice, setComplianceProfileChoice] = useState({
		hostId,
		profileId: "",
	});
	const complianceInstallPollRef = useRef(null);
	const mobileIntegrationsRef = useRef(null);

	// State for auto-update confirmation dialog
	const [autoUpdateDialog, setAutoUpdateDialog] = useState(false);
	const autoUpdateDialogRef = useRef(null);
	useDialogFocus(autoUpdateDialogRef, {
		isOpen: autoUpdateDialog,
		onClose: () => setAutoUpdateDialog(false),
	});

	// 60s tick used to recompute live uptime from host.boot_time. Returning
	// Date.now() lets formatLiveUptime stay pure while the interval re-renders.
	const tickNow = useTick(60000);

	// State for Apply pending config modal
	const [showApplyConfigModal, setShowApplyConfigModal] = useState(false);
	const [showPatchConfirmModal, setShowPatchConfirmModal] = useState(false);

	// Ref to track component mount state for setTimeout cleanup
	const isMountedRef = useRef(true);
	const timeoutRefs = useRef([]);

	// Cleanup timeouts on unmount
	useEffect(() => {
		isMountedRef.current = true;
		return () => {
			isMountedRef.current = false;
			// Clear all pending timeouts
			timeoutRefs.current.forEach((timeoutId) => {
				clearTimeout(timeoutId);
			});
			timeoutRefs.current = [];
		};
	}, []);

	// Helper function to safely set timeout with cleanup tracking
	const safeSetTimeout = useCallback((callback, delay) => {
		const timeoutId = setTimeout(() => {
			if (isMountedRef.current) {
				callback();
			}
			// Remove from tracking array
			timeoutRefs.current = timeoutRefs.current.filter(
				(id) => id !== timeoutId,
			);
		}, delay);
		timeoutRefs.current.push(timeoutId);
		return timeoutId;
	}, []);

	const {
		data: host,
		isLoading,
		error,
		refetch,
	} = useQuery({
		queryKey: ["host", hostId, historyPage, historyLimit],
		queryFn: () =>
			dashboardAPI
				.getHostDetail(hostId, {
					limit: historyLimit,
					offset: historyPage * historyLimit,
				})
				.then((res) => res.data),
	});

	// The tabs on this page (packages, integrations, compliance, Docker,
	// patching) each own their query, so refreshing only the host record left
	// whichever tab was open showing stale rows.
	const hostRefreshKeys = useMemo(
		() => [
			["host", hostId],
			// Not covered by ["host", hostId] — the key is a different string, so
			// it does not prefix-match. The Activity tab polls every 30s, which
			// is what made the omission easy to miss.
			["host-activity", hostId],
			["host-repositories", hostId],
			["host-integrations", hostId],
			["compliance-latest", hostId],
			["compliance-setup-status", hostId],
			["docker", "host", hostId],
			["patching-runs", hostId],
			hostSecurityPackagesKey(hostId),
			hypervisorKeys.link(hostId),
			hypervisorKeys.guests(hostId),
			hypervisorKeys.snapshots(hostId),
			["snapshot-readiness"],
		],
		[hostId],
	);
	const { refresh: refreshHost, isRefreshing } =
		usePageRefresh(hostRefreshKeys);

	const nodeSummaryState = useQuery({
		...nodeSummaryQuery(hostId),
		enabled: !!hostId,
	});
	const { data: nodeSummary, isPending: nodeSummaryPending } = nodeSummaryState;
	const { data: hostFilterOptions } = useQuery(hostFilterOptionsQuery);
	const listedNode = hostFilterOptions?.hypervisors?.find(
		(h) => h.node_host_id === hostId,
	);
	const hypervisorPlatform = listedNode?.platform;
	const isHypervisor =
		Boolean(nodeSummary?.reported_at) ||
		(failedUnknown(nodeSummaryState) && Boolean(listedNode));
	const mobileGuestsRef = useRef(null);
	const openGuestsOnMobile =
		!isDesktop && isHypervisor && activeTab === "guests" && Boolean(host);
	useEffect(() => {
		if (openGuestsOnMobile) {
			mobileGuestsRef.current?.scrollIntoView?.({ block: "start" });
		}
	}, [openGuestsOnMobile]);

	// Fetch global settings to check if auto-update master toggle is enabled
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
						return { auto_update: false, alerts_enabled: true };
					}
				}
				// For other errors, return minimal default
				return { auto_update: false, alerts_enabled: true };
			}
		},
	});

	// WebSocket connection status using polling (secure - uses httpOnly cookies)
	const [wsStatus, setWsStatus] = useState(null);

	useEffect(() => {
		if (!host?.api_id) return;

		let isMounted = true;

		// Fetch initial status
		const fetchStatus = async () => {
			try {
				const response = await fetch(`/api/v1/ws/status/${host.api_id}`, {
					credentials: "include",
				});
				if (response.ok && isMounted) {
					const result = await response.json();
					setWsStatus(result.data);
				}
			} catch (_err) {
				// Silently handle errors
			}
		};

		fetchStatus();

		// Poll every 5 seconds for status updates
		const pollInterval = setInterval(fetchStatus, 5000);

		// Cleanup on unmount or when api_id changes
		return () => {
			isMounted = false;
			clearInterval(pollInterval);
		};
	}, [host?.api_id]);

	// Fetch repository count for this host
	const reposQuery = useQuery({
		queryKey: ["host-repositories", hostId],
		queryFn: () => repositoryAPI.getByHost(hostId).then((res) => res.data),
		staleTime: 5 * 60 * 1000, // 5 minutes - data stays fresh longer
		enabled: !!hostId,
	});

	// Fetch host groups for multi-select
	const { data: repositories, isLoading: isLoadingRepos } = reposQuery;

	const { data: hostGroups } = useQuery({
		queryKey: ["host-groups"],
		queryFn: () => hostGroupsAPI.list().then((res) => res.data),
		staleTime: 5 * 60 * 1000, // 5 minutes - data stays fresh longer
	});

	// Auto-show credentials modal for new/pending hosts (skip if just arrived from Add Host wizard)
	useEffect(() => {
		if (
			host &&
			host.status === "pending" &&
			!location.state?.fromWizard &&
			mayManageHost
		) {
			setShowCredentialsModal(true);
		}
	}, [host, location.state?.fromWizard, mayManageHost]);

	// Sync notes state with host data
	useEffect(() => {
		if (host) {
			setNotes(host.notes || "");
		}
	}, [host]);

	const isWindowsHost = hostIsWindows(host);
	const remoteAccessTabs = getRemoteAccessTabs({
		canUseRemoteAccess: canUseRemoteAccess(),
	});
	const isFreeBSDHost = hostIsFreeBSD(host);
	const showSELinux = showsSELinuxStatus(host);
	const nothingToPatch = host?.stats?.outdated_packages === 0;
	const patchAllTitle = nothingToPatch
		? "Nothing to patch"
		: !wsStatus?.connected
			? "Agent must be connected to patch"
			: isWindowsHost
				? "Install pending Windows updates and winget app upgrades on this host"
				: isFreeBSDHost
					? "Run pkg updates on this host"
					: isMacOSHost(host)
						? MACOS_PATCH_ALL_TITLE
						: "Run system package updates on this host";

	const deleteHostMutation = useMutation({
		mutationFn: (hostId) => adminHostsAPI.delete(hostId),
		onSuccess: () => {
			invalidateHostScope(queryClient);
			navigate("/hosts");
		},
	});

	// Toggle agent auto-update mutation (updates PatchMon agent script, not system packages)
	const toggleAutoUpdateMutation = useMutation({
		mutationFn: (auto_update) =>
			adminHostsAPI
				.toggleAutoUpdate(hostId, auto_update)
				.then((res) => res.data),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["host", hostId] });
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
	const handleAutoUpdateToggle = () => {
		// If currently enabled, just disable
		if (host?.auto_update) {
			toggleAutoUpdateMutation.mutate(false);
			return;
		}

		// If enabling and global is OFF, show confirmation dialog
		if (!settings?.auto_update) {
			setAutoUpdateDialog(true);
			return;
		}

		// Global is ON, just enable the host
		toggleAutoUpdateMutation.mutate(true);
	};

	// Handle dialog actions
	const handleEnableBoth = () => {
		// Enable global setting first, then host
		enableGlobalAutoUpdateMutation.mutate(undefined, {
			onSuccess: () => {
				toggleAutoUpdateMutation.mutate(true);
				setAutoUpdateDialog(false);
			},
		});
	};

	const handleEnableHostOnly = () => {
		// Just enable the host (user acknowledges it won't work)
		toggleAutoUpdateMutation.mutate(true);
		setAutoUpdateDialog(false);
	};

	// Force agent update mutation
	const forceAgentUpdateMutation = useMutation({
		mutationFn: () =>
			adminHostsAPI.forceAgentUpdate(hostId).then((res) => res.data),
		onSuccess: (data) => {
			queryClient.invalidateQueries({ queryKey: ["host", hostId] });
			queryClient.invalidateQueries({ queryKey: ["hosts"] });
			// Show success message with job ID
			if (data?.jobId) {
				setUpdateMessage({
					text: "Update queued successfully",
					jobId: data.jobId,
				});
				// Clear message after 5 seconds
				safeSetTimeout(() => setUpdateMessage({ text: "", jobId: "" }), 5000);
			}
		},
		onError: (error) => {
			const errorMsg =
				error.response?.data?.error || "Failed to send update command";
			const details = error.response?.data?.details;
			setUpdateMessage({
				text: details ? `${errorMsg}: ${details}` : errorMsg,
				jobId: "",
				isError: true,
			});
			safeSetTimeout(
				() => setUpdateMessage({ text: "", jobId: "", isError: false }),
				5000,
			);
		},
	});

	// Handler passed to the PatchWizard. The wizard owns the actual submission;
	// we only deal with post-submit UX: invalidate caches, deep-link into the
	// run detail when the single run is immediate, and show a toast otherwise.
	const handlePatchWizardSuccess = (mode, info) => {
		setShowPatchConfirmModal(false);
		queryClient.invalidateQueries({ queryKey: ["patching-dashboard"] });
		queryClient.invalidateQueries({ queryKey: ["patching-runs"] });
		const runs = info?.runs || [];
		if (mode === "approval") {
			// "Submit for approval": the runs are now sitting pending in
			// Runs & History for a second approver. Nothing more to do here.
			toast.success(
				runs.length === 1
					? "Submitted 1 run for approval"
					: `Submitted ${runs.length} runs for approval`,
			);
			return;
		}
		const immediate = runs.filter((r) => r.immediate);
		if (!info?.deferred && immediate.length === 1) {
			navigate(`/patching/runs/${immediate[0].runId}`);
			return;
		}
		const t = patchRunsToast(runs);
		toast[t.type](t.message);
	};

	// Fetch report mutation
	const fetchReportMutation = useMutation({
		mutationFn: () => adminHostsAPI.fetchReport(hostId).then((res) => res.data),
		onSuccess: (data) => {
			queryClient.invalidateQueries({ queryKey: ["host", hostId] });
			queryClient.invalidateQueries({ queryKey: ["hosts"] });
			// Show success message with job ID
			if (data?.jobId) {
				setReportMessage({
					text: "Report fetch queued successfully",
					jobId: data.jobId,
				});
				// Clear message after 5 seconds
				safeSetTimeout(() => setReportMessage({ text: "", jobId: "" }), 5000);
			}
		},
		onError: (error) => {
			setReportMessage({
				text: error.response?.data?.error || "Failed to fetch report",
				jobId: "",
			});
			safeSetTimeout(() => setReportMessage({ text: "", jobId: "" }), 5000);
		},
	});

	// Refresh integration status mutation
	const refreshIntegrationStatusMutation = useMutation({
		mutationFn: () =>
			adminHostsAPI.refreshIntegrationStatus(hostId).then((res) => res.data),
		onSuccess: () => {
			setIntegrationRefreshMessage({
				text: "Integration status refresh requested",
				isError: false,
			});
			// Refetch integrations data after a short delay to allow agent to respond
			safeSetTimeout(() => {
				refetchIntegrations();
				queryClient.invalidateQueries({
					queryKey: ["compliance-setup-status", hostId],
				});
				queryClient.invalidateQueries({
					queryKey: ["host-integration-status", hostId],
				});
				queryClient.invalidateQueries({
					queryKey: effectivePolicyQueryKey(hostId),
				});
			}, 2000);
			safeSetTimeout(
				() => setIntegrationRefreshMessage({ text: "", isError: false }),
				5000,
			);
		},
		onError: (error) => {
			setIntegrationRefreshMessage({
				text:
					error.response?.data?.error || "Failed to refresh integration status",
				isError: true,
			});
			safeSetTimeout(
				() => setIntegrationRefreshMessage({ text: "", isError: false }),
				5000,
			);
		},
	});

	const dockerImageCheckMutation = useMutation({
		mutationFn: () =>
			adminHostsAPI.checkDockerImages(hostId).then((res) => res.data),
		onSuccess: () => {
			toast.success(
				"Update check requested. Results appear once the agent reports back.",
			);
		},
		onError: (error) => {
			toast.error(
				error.response?.data?.error || "Failed to request an update check",
			);
		},
	});

	// Refresh Docker inventory mutation
	const refreshDockerMutation = useMutation({
		mutationFn: () =>
			adminHostsAPI.refreshDocker(hostId).then((res) => res.data),
		onSuccess: () => {
			setDockerRefreshMessage({
				text: "Docker refresh requested - data will update shortly",
				isError: false,
			});
			// Refetch Docker data after a short delay to allow agent to respond
			safeSetTimeout(() => {
				refetchDocker();
				queryClient.invalidateQueries({ queryKey: ["docker", "host", hostId] });
			}, 3000);
			safeSetTimeout(
				() => setDockerRefreshMessage({ text: "", isError: false }),
				5000,
			);
		},
		onError: (error) => {
			setDockerRefreshMessage({
				text: error.response?.data?.error || "Failed to refresh Docker data",
				isError: true,
			});
			safeSetTimeout(
				() => setDockerRefreshMessage({ text: "", isError: false }),
				5000,
			);
		},
	});

	const updateFriendlyNameMutation = useMutation({
		mutationFn: (friendlyName) =>
			adminHostsAPI
				.updateFriendlyName(hostId, friendlyName)
				.then((res) => res.data),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["host", hostId] });
		},
	});

	const updateConnectionMutation = useMutation({
		mutationFn: (connectionInfo) =>
			adminHostsAPI
				.updateConnection(hostId, connectionInfo)
				.then((res) => res.data),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["host", hostId] });
			queryClient.invalidateQueries({ queryKey: ["hosts"] });
		},
	});

	const setPrimaryInterfaceMutation = useMutation({
		mutationFn: (interfaceName) =>
			adminHostsAPI
				.setPrimaryInterface(hostId, interfaceName)
				.then((res) => res.data),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["host", hostId] });
			queryClient.invalidateQueries({ queryKey: ["hosts"] });
		},
	});

	const noticeReadiness = useReadinessNotice();
	const updateHostGroupsMutation = useMutation({
		mutationFn: ({ hostId, groupIds }) =>
			adminHostsAPI.updateGroups(hostId, groupIds).then((res) => res.data),
		onSuccess: () => {
			noticeReadiness({ host_ids: [hostId] });
			queryClient.invalidateQueries({ queryKey: ["policies"] });
			queryClient.invalidateQueries({ queryKey: ["host", hostId] });
			queryClient.invalidateQueries({ queryKey: ["hosts"] });
		},
	});

	const updateNotesMutation = useMutation({
		mutationFn: ({ hostId, notes }) =>
			adminHostsAPI.updateNotes(hostId, notes).then((res) => res.data),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["host", hostId] });
			queryClient.invalidateQueries({ queryKey: ["hosts"] });
			setNotesMessage({ text: "Notes saved successfully!", type: "success" });
			// Clear message after 3 seconds
			safeSetTimeout(() => setNotesMessage({ text: "", type: "" }), 3000);
		},
		onError: (error) => {
			setNotesMessage({
				text: error.response?.data?.error || "Failed to save notes",
				type: "error",
			});
			// Clear message after 5 seconds for errors
			safeSetTimeout(() => setNotesMessage({ text: "", type: "" }), 5000);
		},
	});

	// Fetch integration status
	const integrationsQuery = useQuery({
		queryKey: ["host-integrations", hostId],
		queryFn: () =>
			adminHostsAPI.getIntegrations(hostId).then((res) => res.data),
		staleTime: 30 * 1000, // 30 seconds
		enabled: !!hostId, // Always fetch to control tab visibility
	});

	const { data: integrationsData, refetch: refetchIntegrations } =
		integrationsQuery;

	// Fetch latest compliance scan for quick view (after integrationsData so enabled can use it); reuse same key as ComplianceTab
	const complianceLatestQuery = useQuery({
		queryKey: ["compliance-latest", hostId, null],
		queryFn: () =>
			complianceAPI
				.getLatestScan(hostId)
				.then((res) => res.data)
				.catch(nullWhenMissing),
		staleTime: 2 * 60 * 1000, // 2 minutes
		enabled: !!hostId && !!integrationsData?.data?.integrations?.compliance,
	});

	const { data: complianceLatest } = complianceLatestQuery;

	const { data: complianceLastScan } = useQuery({
		queryKey: ["compliance-latest", hostId, "last-scan"],
		queryFn: () =>
			complianceAPI
				.getHostScans(hostId, { limit: 1 })
				.then((res) => res.data?.scans?.[0] ?? null)
				.catch(nullWhenMissing),
		staleTime: 2 * 60 * 1000,
		enabled: !!hostId && !!integrationsData?.data?.integrations?.compliance,
		retry: false,
	});

	// Poll for compliance setup status only when compliance integration is enabled
	const complianceSetupQuery = useQuery({
		queryKey: ["compliance-setup-status", hostId],
		queryFn: () =>
			adminHostsAPI
				.getIntegrationSetupStatus(hostId, "compliance")
				.then((res) => res.data),
		staleTime: 60 * 1000, // 1 min when not installing/removing
		refetchInterval: (query) => {
			// Poll every 2 seconds while status is "installing" or "removing"
			const status = query.state?.data?.status?.status;
			if (status === "installing" || status === "removing") {
				return 2000; // Poll faster during installation
			}
			return false; // Stop polling when done
		},
		// Also fetched while compliance is disabled, so the page can tell
		// whether the scanning tools are still installed on the host.
		enabled: !!hostId,
	});
	const { data: complianceSetupStatus, refetch: refetchComplianceStatus } =
		complianceSetupQuery;
	const setupFailed = failedToLoad(complianceSetupQuery);

	const { data: serverSSGInfo } = useQuery({
		queryKey: ["server-ssg-info"],
		queryFn: () => complianceAPI.getSSGInfo(),
		staleTime: 30 * 60 * 1000,
		enabled: !!hostId,
		retry: false,
	});
	const isMacHost = isMacOSHost(host);
	const complianceProfiles = useMemo(() => {
		const agentProfiles =
			complianceSetupStatus?.status?.scanner_info?.available_profiles;
		if (agentProfiles?.length > 0) return agentProfiles;
		if (isMacHost)
			return MSCP_FALLBACK_PROFILES.map((p) => ({
				...p,
				type: "mscp",
				xccdf_id: p.id,
			}));
		if (isWindowsHost)
			return WINDOWS_FALLBACK_PROFILES.map((p) => ({
				...p,
				type: PROFILE_TYPE_WINDOWS,
				xccdf_id: p.id,
			}));
		return DEFAULT_COMPLIANCE_PROFILES;
	}, [
		complianceSetupStatus?.status?.scanner_info?.available_profiles,
		isMacHost,
		isWindowsHost,
	]);
	const hostDefaultComplianceProfileId =
		integrationsData?.compliance_default_profile_id;
	const storedComplianceProfileId = useMemo(
		() => readStoredComplianceProfile(hostId),
		[hostId],
	);
	const chosenComplianceProfileId =
		complianceProfileChoice.hostId === hostId
			? complianceProfileChoice.profileId
			: "";
	const complianceProfileId = pickComplianceProfile(complianceProfiles, [
		chosenComplianceProfileId,
		storedComplianceProfileId,
		hostDefaultComplianceProfileId,
	]);
	const setComplianceProfileId = (profileId) => {
		setComplianceProfileChoice({ hostId, profileId });
		storeComplianceProfile(hostId, profileId);
	};
	const selectedComplianceProfileName =
		complianceProfileId === "all"
			? "All Profiles"
			: complianceSetupStatus?.status?.scanner_info?.available_profiles?.find(
					(p) => (p.xccdf_id || p.id) === complianceProfileId,
				)?.name;

	// Compliance tools the agent has reported as present on this host.
	const installedComplianceTools = useMemo(() => {
		const scannerInfo = complianceSetupStatus?.status?.scanner_info;
		const components = complianceSetupStatus?.status?.components;
		const tools = [];
		if (
			scannerInfo?.mscp_available ||
			scannerInfo?.mscp_version ||
			components?.mscp === "ready"
		) {
			tools.push("mSCP");
		}
		if (
			scannerInfo?.windows_baseline_available ||
			components?.[PROFILE_TYPE_WINDOWS] === "ready"
		) {
			tools.push("Windows baseline");
		}
		if (scannerInfo?.openscap_available || components?.openscap === "ready") {
			tools.push("OpenSCAP");
		}
		if (
			scannerInfo?.docker_bench_available ||
			components?.["docker-bench"] === "ready"
		) {
			tools.push("Docker Bench");
		}
		return tools;
	}, [complianceSetupStatus]);

	// On entering Compliance tab: check for install job and request fresh scanner status from agent
	useEffect(() => {
		if (
			activeTab !== "compliance" ||
			!hostId ||
			!integrationsData?.data?.integrations?.compliance
		) {
			return;
		}
		let cancelled = false;

		// Request agent to report current compliance scanner status (WebSocket -> agent re-checks and POSTs)
		adminHostsAPI
			.requestComplianceStatus(hostId)
			.then(() => {
				if (cancelled || !isMountedRef.current) return;
				// Refetch after a short delay so we pick up live or cached status
				safeSetTimeout(() => refetchComplianceStatus(), 800);
				safeSetTimeout(() => refetchComplianceStatus(), 3000);
			})
			.catch(() => {});

		complianceAPI
			.getInstallJobStatus(hostId)
			.then((data) => {
				if (cancelled || !isMountedRef.current) return;
				if (data.status === "active" || data.status === "waiting") {
					setComplianceInstallJob({
						status: data.status,
						progress: data.progress ?? 0,
						message: data.message ?? "",
						install_events: data.install_events || [],
						error: data.error,
					});
				}
			})
			.catch(() => {});
		return () => {
			cancelled = true;
		};
	}, [
		activeTab,
		hostId,
		integrationsData?.data?.integrations?.compliance,
		refetchComplianceStatus,
		safeSetTimeout,
	]);

	// Poll install job status while job is active or waiting
	useEffect(() => {
		const status = complianceInstallJob?.status;
		if (
			activeTab !== "compliance" ||
			!hostId ||
			(status !== "active" && status !== "waiting")
		) {
			if (complianceInstallPollRef.current) {
				clearInterval(complianceInstallPollRef.current);
				complianceInstallPollRef.current = null;
			}
			return;
		}
		const fetchStatus = () => {
			complianceAPI
				.getInstallJobStatus(hostId)
				.then((data) => {
					if (!isMountedRef.current) return;
					setComplianceInstallJob({
						status: data.status,
						progress: data.progress ?? 0,
						message: data.message ?? "",
						install_events: data.install_events || [],
						error: data.error,
					});
					if (
						data.status === "completed" ||
						data.status === "failed" ||
						data.status === "none"
					) {
						refetchComplianceStatus();
						safeSetTimeout(() => {
							if (isMountedRef.current) setComplianceInstallJob(null);
						}, 3000);
					}
				})
				.catch(() => {});
		};
		fetchStatus();
		complianceInstallPollRef.current = setInterval(fetchStatus, 1500);
		return () => {
			if (complianceInstallPollRef.current) {
				clearInterval(complianceInstallPollRef.current);
				complianceInstallPollRef.current = null;
			}
		};
	}, [
		activeTab,
		hostId,
		complianceInstallJob?.status,
		refetchComplianceStatus,
		safeSetTimeout,
	]);

	// Fetch Docker data for this host
	const dockerQuery = useQuery({
		queryKey: ["docker", "host", hostId],
		queryFn: () =>
			dashboardAPI
				.getHostDetail(hostId, { include: "docker" })
				.then((res) => res.data?.docker),
		staleTime: 30 * 1000,
		enabled:
			!!hostId &&
			(activeTab === "docker" || integrationsData?.data?.integrations?.docker),
	});
	const {
		data: dockerData,
		isLoading: isLoadingDocker,
		refetch: refetchDocker,
	} = dockerQuery;
	const { ref: dockerSubTabRef, indicator: dockerSubTabIndicator } =
		useGlassSegmented([dockerSubTab, activeTab, !!dockerData]);

	// Fetch patch runs for this host (Patching tab)
	const runsQuery = useQuery({
		queryKey: [
			"patching-runs",
			hostId,
			patchingRunsStatusFilter,
			patchingRunsPage,
			patchingRunsPageSize,
			patchingRunsSortField,
			patchingRunsSortDir,
		],
		queryFn: () =>
			patchingAPI.getRuns({
				host_id: hostId,
				...(patchingRunsStatusFilter
					? { status: patchingRunsStatusFilter }
					: {}),
				limit: patchingRunsPageSize,
				offset: (patchingRunsPage - 1) * patchingRunsPageSize,
				sort_by: patchingRunsSortField,
				sort_dir: patchingRunsSortDir,
			}),
		staleTime: 15 * 1000,
		enabled: !!hostId && activeTab === "patching",
	});

	const patchingRunsData = runsQuery.data;

	// Fetch global alert config for host_down. The metadata.threshold (seconds)
	// drives both the host-down alert evaluator and the WS pill amber→red flip
	// in HostStatusPills. Defaults to 30s when no config exists.
	const { data: hostDownAlertConfig } = useQuery({
		queryKey: ["alert-config", "host_down"],
		queryFn: () =>
			alertsAPI.getAlertConfigByType("host_down").then((res) => res.data.data),
		staleTime: 5 * 60 * 1000, // 5 minutes
		refetchOnWindowFocus: false,
	});
	const hostDownThresholdSeconds = (() => {
		const raw = hostDownAlertConfig?.metadata?.threshold;
		const parsed = Number.parseInt(raw, 10);
		return Number.isFinite(parsed) && parsed > 0 ? parsed : 30;
	})();

	// update_interval drives the Reporting pill threshold (×1 = green→amber,
	// ×2 = amber→red). Default 60 matches the backend default.
	const updateIntervalMinutes = (() => {
		const raw = settings?.update_interval;
		const parsed = Number.parseInt(raw, 10);
		return Number.isFinite(parsed) && parsed > 0 ? parsed : 60;
	})();

	// Mutation to update host down alerts setting
	const toggleHostDownAlertsMutation = useMutation({
		mutationFn: (enabled) =>
			adminHostsAPI.toggleHostDownAlerts(hostId, enabled),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["host", hostId] });
			setUpdateMessage({
				text: "Host agent down alerts setting updated successfully",
				jobId: "",
			});
			safeSetTimeout(() => {
				if (isMountedRef.current) {
					setUpdateMessage({ text: "", jobId: "" });
				}
			}, 3000);
		},
		onError: (error) => {
			setUpdateMessage({
				text: error.response?.data?.error || "Failed to update setting",
				jobId: "",
			});
			safeSetTimeout(() => {
				if (isMountedRef.current) {
					setUpdateMessage({ text: "", jobId: "" });
				}
			}, 5000);
		},
	});

	// Refetch integrations when WebSocket status changes (e.g., after agent restart)
	useEffect(() => {
		if (wsStatus?.connected && integrationsData?.data?.connected === false) {
			// Agent just reconnected, refetch integrations to get updated connection status
			refetchIntegrations();
		}
	}, [
		wsStatus?.connected,
		integrationsData?.data?.connected,
		refetchIntegrations,
	]);

	const applyPendingConfigMutation = useMutation({
		mutationFn: () => pendingConfigAPI.applyHost(hostId),
		onSuccess: (data) => {
			queryClient.invalidateQueries({
				queryKey: ["host-integrations", hostId],
			});
			queryClient.invalidateQueries({
				queryKey: effectivePolicyQueryKey(hostId),
			});
			if (
				data?.delivery !== APPLY_DELIVERY.QUEUED &&
				data?.scannerInstallQueued
			) {
				setComplianceInstallJob({
					status: "waiting",
					progress: 0,
					message: "Waiting for the agent to restart",
					install_events: [],
					error: null,
				});
			}
			const t = applyDeliveryToast(data);
			toast[t.type](t.message);
		},
		onError: (error) => {
			refetchIntegrations();
			toast.error(
				error.response?.data?.error ||
					error.response?.data?.message ||
					`Failed to apply: ${error.message}`,
			);
		},
	});

	// Install compliance scanner (BullMQ job); starts progress polling on success
	const installComplianceScannerMutation = useMutation({
		mutationFn: () => complianceAPI.installScanner(hostId),
		onSuccess: () => {
			setComplianceInstallJob({
				status: "waiting",
				progress: 0,
				message: "Install job queued…",
				error: null,
			});
		},
		onError: (error) => {
			setIntegrationRefreshMessage({
				text: error.response?.data?.error || "Failed to start install",
				isError: true,
			});
			safeSetTimeout(() => {
				if (isMountedRef.current) {
					setIntegrationRefreshMessage({ text: "", isError: false });
				}
			}, 5000);
		},
	});

	// Run compliance scan now (always goes through BullMQ queue; max 1 per host)
	// Use host?.id when available (from API) to avoid URL/param mismatches
	const effectiveHostId = host?.id ?? hostId;
	const triggerComplianceScanMutation = useMutation({
		mutationFn: (options = {}) => {
			if (!effectiveHostId) {
				return Promise.reject(new Error("Host ID not available"));
			}
			return complianceAPI.triggerScan(effectiveHostId, {
				profile_type: options.profileType ?? "all",
				profile_id: options.profileId ?? null,
			});
		},
		onSuccess: (response) => {
			const body = response?.data;
			const job_id = body?.jobId || body?.job_id || "";
			const msg = body?.message || "Scan triggered";
			setComplianceScanFeedback({
				text: job_id ? `${msg} - Job ID: ${job_id}` : msg,
				isError: false,
			});
			safeSetTimeout(() => {
				if (isMountedRef.current) setComplianceScanFeedback(null);
			}, 10000);
			queryClient.invalidateQueries({
				queryKey: ["compliance-latest", hostId],
			});
		},
		onError: (error) => {
			setComplianceScanFeedback({
				text: error.response?.data?.error || "Failed to start scan",
				isError: true,
			});
			safeSetTimeout(() => {
				if (isMountedRef.current) setComplianceScanFeedback(null);
			}, 8000);
		},
	});

	const handleDeleteHost = async () => {
		try {
			await deleteHostMutation.mutateAsync(hostId);
		} catch (error) {
			console.error("Failed to delete host:", error);
			toast.error(error.response?.data?.error || "Failed to delete host");
		}
	};

	const windowsNotice =
		isWindowsHost && integrationsData?.data?.integrations?.compliance
			? windowsScannerNotice(complianceSetupStatus?.status)
			: null;
	const windowsScannerMissing =
		!!windowsNotice &&
		complianceSetupStatus?.status?.status === "error" &&
		complianceSetupStatus.status.components?.["docker-bench"] !== "failed";

	const complianceComponents = complianceSetupStatus?.status?.components;
	const openscapPartialOnWindows =
		isWindowsHost &&
		complianceSetupStatus?.status?.status === "partial" &&
		complianceComponents?.["docker-bench"] === "ready" &&
		Object.entries(complianceComponents).every(
			([name, status]) =>
				status !== "failed" || name === "openscap" || name === "oscap-docker",
		);

	const renderPolicyPanel = () => (
		<HostPolicyTab
			hostId={hostId}
			osType={host?.os_type}
			integrationsData={integrationsData}
			wsConnected={Boolean(wsStatus?.connected)}
			editHref={`/policies?tab=overrides&host=${encodeURIComponent(hostId)}`}
			canManageHosts={canManageHosts()}
			canEditPolicies={canManagePolicies()}
			onApply={() => setShowApplyConfigModal(true)}
			onRefreshStatus={() => refreshIntegrationStatusMutation.mutate()}
			refreshing={refreshIntegrationStatusMutation.isPending}
			refreshMessage={integrationRefreshMessage}
			complianceStatus={
				<>
					{integrationsData?.data?.integrations?.compliance &&
						complianceSetupStatus?.status?.status !== "disabled" && (
							<div className="p-3 rounded-lg border bg-secondary-100 dark:bg-secondary-800 border-secondary-300 dark:border-secondary-600">
								{/* Installing State */}
								{complianceSetupStatus?.status?.status === "installing" && (
									<div className="space-y-2">
										<div className="flex items-center gap-2">
											<Loader2 className="h-4 w-4 animate-spin text-primary-600 dark:text-primary-400" />
											<span className="text-sm font-medium text-primary-700 dark:text-primary-300">
												Installing Compliance Tools
											</span>
										</div>
										{complianceSetupStatus.status.install_events?.length > 0 ? (
											<ul className="space-y-1 mt-1">
												{complianceSetupStatus.status.install_events.map(
													(evt) => (
														<li
															key={`${evt.message ?? ""}-${evt.status}-${evt.component ?? ""}`}
															className="flex items-center gap-2 text-xs"
														>
															{evt.status === "done" && (
																<CheckCircle2 className="h-3.5 w-3.5 text-green-500 dark:text-green-400 flex-shrink-0" />
															)}
															{evt.status === "in_progress" && (
																<Loader2 className="h-3.5 w-3.5 text-blue-500 dark:text-blue-400 animate-spin flex-shrink-0" />
															)}
															{evt.status === "failed" && (
																<AlertCircle className="h-3.5 w-3.5 text-red-500 dark:text-red-400 flex-shrink-0" />
															)}
															{evt.status === "skipped" && (
																<SkipForward className="h-3.5 w-3.5 text-secondary-400 flex-shrink-0" />
															)}
															<span
																className={
																	evt.status === "done"
																		? "text-green-700 dark:text-green-400"
																		: evt.status === "in_progress"
																			? "text-blue-700 dark:text-blue-400"
																			: evt.status === "failed"
																				? "text-red-700 dark:text-red-400"
																				: "text-secondary-500 dark:text-white"
																}
															>
																{evt.message}
															</span>
														</li>
													),
												)}
											</ul>
										) : (
											<>
												<div className="w-full bg-secondary-200 dark:bg-secondary-700 rounded-full h-1.5">
													<div
														className="bg-primary-600 h-1.5 rounded-full animate-pulse"
														style={{ width: "60%" }}
													/>
												</div>
												<p className="text-xs text-secondary-600 dark:text-white">
													{complianceSetupStatus.status.message ||
														"Installing OpenSCAP packages and security content..."}
												</p>
											</>
										)}
									</div>
								)}

								{/* Removing State */}
								{complianceSetupStatus?.status?.status === "removing" && (
									<div className="space-y-2">
										<div className="flex items-center gap-2">
											<RefreshCw className="h-4 w-4 animate-spin text-warning-600 dark:text-warning-400" />
											<span className="text-sm font-medium text-warning-700 dark:text-warning-300">
												Removing Compliance Tools
											</span>
										</div>
										<div className="w-full bg-secondary-200 dark:bg-secondary-700 rounded-full h-1.5">
											<div
												className="bg-warning-500 h-1.5 rounded-full animate-pulse"
												style={{ width: "40%" }}
											/>
										</div>
										<p className="text-xs text-secondary-600 dark:text-white">
											{complianceSetupStatus.status.message ||
												"Removing OpenSCAP packages..."}
										</p>
									</div>
								)}

								{/* Ready State */}
								{complianceSetupStatus?.status?.status === "ready" && (
									<div className="flex flex-wrap items-center gap-2">
										<CheckCircle2 className="h-4 w-4 text-green-600 dark:text-green-400" />
										<span className="text-sm font-medium text-green-700 dark:text-green-300">
											Compliance Tools Ready
										</span>
										{complianceSetupStatus.status.components && (
											<div className="flex flex-wrap gap-1 ml-2">
												{Object.entries(complianceSetupStatus.status.components)
													.filter(([, status]) => status !== "unavailable")
													.map(([name, _status]) => (
														<span
															key={name}
															className="inline-flex items-center gap-1 px-2 py-0.5 rounded text-xs bg-green-100 text-green-700 dark:bg-green-900 dark:text-green-300"
														>
															<CheckCircle2 className="h-3 w-3" />
															{name}
														</span>
													))}
											</div>
										)}
									</div>
								)}

								{/* Partial State */}
								{complianceSetupStatus?.status?.status === "partial" &&
									!openscapPartialOnWindows && (
										<div className="space-y-2">
											<div className="flex items-center gap-2">
												<AlertTriangle className="h-4 w-4 text-warning-600 dark:text-warning-400" />
												<span className="text-sm font-medium text-warning-700 dark:text-warning-300">
													Partial Installation
												</span>
											</div>
											<p className="text-xs text-secondary-600 dark:text-white">
												{complianceSetupStatus.status.message ||
													"Some components failed to install. Install OpenSCAP (and optionally Docker) on this host. See the Compliance Installation guide in the documentation."}
											</p>
											{complianceSetupStatus.status.components && (
												<div className="flex flex-wrap gap-2">
													{Object.entries(
														complianceSetupStatus.status.components,
													)
														.filter(([, status]) => status !== "unavailable")
														.map(([name, status]) => (
															<span
																key={name}
																className={`inline-flex items-center gap-1 px-2 py-0.5 rounded text-xs ${
																	status === "ready"
																		? "bg-green-100 text-green-700 dark:bg-green-900 dark:text-green-300"
																		: "bg-red-100 text-red-700 dark:bg-red-900 dark:text-red-300"
																}`}
															>
																{status === "ready" ? (
																	<CheckCircle2 className="h-3 w-3" />
																) : (
																	<AlertCircle className="h-3 w-3" />
																)}
																{name}
															</span>
														))}
												</div>
											)}
										</div>
									)}

								{openscapPartialOnWindows && (
									<div className="flex items-center gap-2 mb-2">
										<CheckCircle2 className="h-4 w-4 text-green-600 dark:text-green-400" />
										<span className="text-sm font-medium text-green-700 dark:text-green-300">
											Docker Bench ready
										</span>
									</div>
								)}

								{(windowsScannerMissing || openscapPartialOnWindows) && (
									<p className="text-sm text-secondary-700 dark:text-white">
										{windowsNotice}
									</p>
								)}

								{/* Error State */}
								{complianceSetupStatus?.status?.status === "error" &&
									!windowsScannerMissing && (
										<div className="space-y-2">
											<div className="flex items-center gap-2">
												<AlertCircle className="h-4 w-4 text-danger-600 dark:text-danger-400" />
												<span className="text-sm font-medium text-danger-700 dark:text-danger-300">
													Installation Failed
												</span>
											</div>
											<p className="text-xs text-danger-600 dark:text-danger-400">
												{complianceSetupStatus?.status?.message ||
													"Setup failed - check agent logs"}
											</p>
										</div>
									)}

								{/* Not ready / missing components: show actionable message */}
								{complianceSetupStatus?.status?.status &&
									![
										"ready",
										"installing",
										"removing",
										"partial",
										"error",
										"disabled",
									].includes(complianceSetupStatus?.status?.status) && (
										<div className="space-y-2">
											<p className="text-sm text-secondary-700 dark:text-white">
												Install OpenSCAP (and optionally Docker for Docker
												Bench) on this host. Verify with{" "}
												<code className="text-xs bg-secondary-200 dark:bg-secondary-700 px-1 rounded">
													oscap --version
												</code>{" "}
												and that SCAP content is present.
											</p>
											<p className="text-xs text-secondary-500 dark:text-white">
												See the Compliance <strong>Getting started</strong> or{" "}
												<strong>Installation</strong> guide in the
												documentation.
											</p>
										</div>
									)}

								{/* Fallback: Compliance enabled but no status in cache - assume ready */}
								{!complianceSetupStatus?.status?.status &&
									integrationsData?.data?.integrations?.compliance && (
										<div className="flex items-center gap-2">
											<CheckCircle2 className="h-4 w-4 text-green-600 dark:text-green-400" />
											<span className="text-sm font-medium text-green-700 dark:text-green-300">
												Compliance Tools Ready
											</span>
										</div>
									)}
							</div>
						)}
					{!integrationsData?.data?.integrations?.compliance &&
						installedComplianceTools.length > 0 && (
							<div className="flex items-start gap-2 rounded-lg border border-warning-300 dark:border-warning-600 bg-warning-50 dark:bg-warning-900/20 p-3">
								<AlertTriangle className="h-4 w-4 mt-0.5 flex-shrink-0 text-warning-600 dark:text-warning-400" />
								<p className="text-xs text-warning-800 dark:text-warning-200">
									{compliance_tools_retained_text(installedComplianceTools)}
								</p>
							</div>
						)}
				</>
			}
			macNote={
				isMacHost ? (
					<p className="text-xs text-secondary-500 dark:text-secondary-300">
						App Store update lookup is on by default. To turn it off, set{" "}
						<code className="font-mono">lookup_enabled: false</code> under{" "}
						<code className="font-mono">app_store:</code> in
						/etc/patchmon/config.yml on the Mac.
					</p>
				) : null
			}
		/>
	);

	if (isLoading) {
		return (
			<div className="flex items-center justify-center h-64">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	}

	if (error && !host) {
		return (
			<div className="space-y-6">
				<div className="flex items-center justify-between">
					<div className="flex items-center gap-3">
						<Link
							to="/hosts"
							className="text-secondary-500 hover:text-secondary-700"
						>
							<ArrowLeft className="h-5 w-5" />
						</Link>
					</div>
				</div>

				<ErrorPanel
					title="Could not load the host"
					error={error}
					onRetry={refetch}
				/>
			</div>
		);
	}

	if (!host) {
		return (
			<div className="space-y-6">
				<div className="flex items-center justify-between">
					<div className="flex items-center gap-3">
						<Link
							to="/hosts"
							className="text-secondary-500 hover:text-secondary-700"
						>
							<ArrowLeft className="h-5 w-5" />
						</Link>
					</div>
				</div>

				<div className="card p-8 text-center">
					<Server className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
					<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-2">
						Host Not Found
					</h3>
					<p className="text-secondary-600 dark:text-white">
						The requested host could not be found.
					</p>
				</div>
			</div>
		);
	}

	// Build a host object for HostStatusPills that exposes the count fields it
	// expects (the host-detail endpoint nests them under `stats`).
	const hostForPills = {
		...host,
		updatesCount: host.stats?.outdated_packages || 0,
		securityUpdatesCount: host.stats?.security_updates || 0,
	};
	const connection = wsStatus ?? host.ws_status ?? null;

	// Prefer live uptime computed from host.boot_time (ticks every 60s); fall
	// back to the agent-formatted host.system_uptime string for older agents
	// that haven't reported boot_time yet.
	const moduleLabel = (label, moduleKey) =>
		hasModule(moduleKey) ? (
			label
		) : (
			<span className="inline-flex items-center gap-1.5">
				{label}
				<Lock className="h-3 w-3" aria-label="Not licensed" />
			</span>
		);
	const hostTabs = [
		{ id: "host", label: "Host Info" },
		{ id: "network", label: "Network" },
		{ id: "system", label: "System" },
		{ id: "activity", label: "Agent Activity" },
		{ id: "notes", label: "Notes" },
		{ id: "policy", label: "Policy" },
		isHypervisor && {
			id: "guests",
			label:
				nodeSummary?.total > 0 ? `Guests (${nodeSummary.total})` : "Guests",
		},
		settings?.alerts_enabled !== false && {
			id: "reporting",
			label: "Reporting",
		},
		integrationsData?.data?.integrations?.docker && {
			id: "docker",
			label: "Docker",
		},
		{ id: "patching", label: "Patching" },
		integrationsData?.data?.integrations?.compliance && {
			id: "compliance",
			label: "Compliance",
		},
		{
			id: "vulnerabilities",
			label: moduleLabel("Vulnerabilities", "pmvas"),
		},
		remoteAccessTabs.terminal && {
			id: "terminal",
			label: "Terminal",
		},
	].filter(Boolean);

	const credentialsAction = host?.machine_id ? (
		<HeaderIconButton
			icon={Key}
			label="View host credentials"
			onClick={() => setShowCredentialsModal(true)}
		/>
	) : (
		<button
			type="button"
			onClick={() => setShowCredentialsModal(true)}
			aria-label="Deploy agent"
			className="btn-outline flex items-center gap-2 whitespace-nowrap min-h-[44px] md:min-h-0"
		>
			<Key className="h-4 w-4" />
			<span className="hidden lg:inline">Deploy Agent</span>
		</button>
	);
	const deleteAction = (
		<HeaderIconButton
			icon={Trash2}
			label="Delete host"
			onClick={() => setShowDeleteModal(true)}
			className="text-danger-600 hover:text-danger-700 dark:text-danger-400 dark:hover:text-danger-300"
		/>
	);

	const canReboot = canRebootHosts();
	const rebootState = rebootAvailability(host, {
		canReboot,
		connected: connection ? Boolean(connection.connected) : undefined,
	});
	const rebootAction = (
		<HeaderIconButton
			icon={Power}
			label={
				rebootState.available
					? "Reboot host"
					: `Reboot host: ${REBOOT_REASON_SHORT[rebootState.reason] || "unavailable"}`
			}
			onClick={() => setShowRebootModal(true)}
			className={rebootState.available ? "" : "opacity-50"}
		/>
	);
	const applyState = pendingApplyState(integrationsData);

	const liveUptime = formatLiveUptime(host.boot_time, tickNow);
	const displayUptime = liveUptime || host.system_uptime || null;

	return (
		<div className="min-h-[calc(100vh-var(--app-main-inset))] flex flex-col">
			<PageHeader
				title={host.friendly_name}
				tabs={
					isDesktop ? (
						<HeaderTabs
							tabs={hostTabs}
							active={activeTab}
							onChange={handleTabChange}
							label="Host sections"
						/>
					) : null
				}
				actions={
					<>
						{canManagePatching() && (
							<EmphasisFrame active={host.stats?.outdated_packages > 0}>
								<Tooltip content={patchAllTitle} side="bottom" variant="label">
									<button
										type="button"
										onClick={() => setShowPatchConfirmModal(true)}
										disabled={!wsStatus?.connected || nothingToPatch}
										aria-label={`Patch all: ${patchAllTitle}`}
										className="btn-outline gap-2 px-0 sm:px-3 h-[38px] min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 disabled:opacity-50 disabled:cursor-not-allowed"
									>
										<Wrench className="h-4 w-4" />
										<span className="hidden sm:inline">Patch all</span>
									</button>
								</Tooltip>
							</EmphasisFrame>
						)}
						{applyState.pending && canManageHosts() && (
							<Tooltip
								content={
									applyState.queued
										? "Apply is queued until the agent next checks in, or its patch run or reboot has finished. Click to review the pending changes."
										: wsStatus?.connected
											? "Apply pending configuration to agent"
											: "The agent is offline. Apply queues the changes for its next check-in."
								}
								side="bottom"
							>
								<button
									type="button"
									onClick={() => setShowApplyConfigModal(true)}
									aria-label={
										applyState.queued
											? "Apply pending configuration (queued)"
											: "Apply pending configuration to agent"
									}
									className="btn-outline flex items-center gap-2 whitespace-nowrap min-h-[44px] md:min-h-0 border-warning-300 dark:border-warning-600 text-warning-700 dark:text-warning-300 hover:bg-warning-50 dark:hover:bg-warning-900/20"
								>
									{applyState.queued ? (
										<Clock className="h-4 w-4" />
									) : (
										<Send className="h-4 w-4" />
									)}
									<span className="hidden lg:inline">
										{applyState.queued ? "Apply queued" : "Apply"}
									</span>
								</button>
							</Tooltip>
						)}
						{canManageHosts() && (
							<HeaderIconButton
								icon={Download}
								label={
									wsStatus?.connected
										? "Fetch report from agent"
										: "Fetch report (agent not connected)"
								}
								onClick={() => fetchReportMutation.mutate()}
								disabled={fetchReportMutation.isPending || !wsStatus?.connected}
								spinning={fetchReportMutation.isPending}
							/>
						)}
						{canReboot && rebootAction}
						{isDesktop && canManageHosts() && credentialsAction}
						<HeaderIconButton
							icon={RefreshCw}
							label="Refresh host data"
							onClick={() => refreshHost()}
							disabled={isRefreshing}
							spinning={isRefreshing}
						/>
						{isDesktop && canManageHosts() && (
							<>
								<span
									aria-hidden="true"
									className="mx-1 h-6 w-px self-center bg-secondary-300 dark:bg-secondary-600"
								/>
								{deleteAction}
							</>
						)}
					</>
				}
			/>

			<div className="flex items-center gap-x-3 gap-y-2 flex-wrap mb-4">
				<Link
					to="/hosts"
					aria-label="Back to hosts"
					className="inline-flex items-center justify-center min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 text-secondary-500 hover:text-secondary-700 dark:text-white dark:hover:text-secondary-200"
				>
					<ArrowLeft className="h-5 w-5" />
				</Link>
				<h1 className="text-lg font-semibold text-secondary-900 dark:text-white">
					{host.friendly_name}
				</h1>
				<FavouriteStar
					hostId={hostId}
					hostName={host.friendly_name || host.hostname}
				/>
				<HostStatusSentence
					hostId={hostId}
					host={hostForPills}
					wsStatus={connection}
					hostDownThresholdSeconds={hostDownThresholdSeconds}
					updateIntervalMinutes={updateIntervalMinutes}
				/>
				<HostStatusPills
					host={hostForPills}
					wsStatus={connection}
					hostDownThresholdSeconds={hostDownThresholdSeconds}
					updateIntervalMinutes={updateIntervalMinutes}
					onRebootClick={canReboot ? () => setShowRebootModal(true) : undefined}
					rebootUnavailableNote={
						rebootState.available ? undefined : rebootState.message
					}
				/>
				<LatestRebootStatus hostId={hostId} />
				{host.awaiting_post_patch_report_run_id && (
					<Link
						to={`/patching/runs/${host.awaiting_post_patch_report_run_id}`}
						className="inline-flex items-center gap-1 px-2 py-0.5 rounded text-xs font-medium bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200 hover:bg-blue-200 dark:hover:bg-blue-800 transition-colors"
						title="Patches were applied, awaiting a fresh inventory report from the agent"
					>
						<RefreshCw className="h-3 w-3 animate-spin" />
						Awaiting inventory report
					</Link>
				)}
				{displayUptime && (
					<span className="inline-flex items-center gap-1 text-xs text-secondary-600 dark:text-white">
						<Clock className="h-3.5 w-3.5" />
						<span className="font-medium">Uptime:</span>
						{displayUptime}
					</span>
				)}
				{!isDesktop && canManageHosts() && (
					<div className="ml-auto flex items-center gap-2">
						{credentialsAction}
						{deleteAction}
					</div>
				)}
				{reportMessage.text && (
					<span className="text-xs text-secondary-600 dark:text-white">
						{reportMessage.text}
						{reportMessage.jobId && (
							<span className="ml-1 font-mono text-secondary-500">
								(Job #{reportMessage.jobId})
							</span>
						)}
					</span>
				)}
			</div>

			<HostIdentityBanners
				host={host}
				canManage={canManageHosts()}
				onRegenerateCredentials={() => setShowCredentialsModal(true)}
			/>

			<InstallWarningBanner host={host} />

			<ReportRejectedBanner host={host} />

			<ReadOnlyHostBanner host={host} />

			<div className={`motion-stagger mb-6 ${statPillGridClass(4)}`}>
				<StatPill
					icon={Package}
					iconClass="text-primary-600"
					label="Total Installed"
					short="Installed"
					value={<CountUp value={host.stats.total_packages} />}
					onClick={() => navigate(`/packages?host=${hostId}`)}
					title="View all packages for this host"
				/>
				<StatPill
					icon={Clock}
					iconClass="text-warning-600"
					label="Outdated Packages"
					short="Outdated"
					value={<CountUp value={host.stats.outdated_packages} />}
					onClick={() => navigate(`/packages?host=${hostId}&filter=outdated`)}
					title="View outdated packages for this host"
				/>
				<StatPill
					icon={Shield}
					iconClass="text-danger-600"
					label="Security Updates"
					short="Security"
					value={<CountUp value={host.stats.security_updates} />}
					onClick={() => navigate(`/packages?host=${hostId}&filter=security`)}
					title="View security packages for this host"
				/>
				<StatPill
					icon={Database}
					iconClass="text-blue-600"
					label="Repos"
					value={
						<CountUp
							value={
								isLoadingRepos
									? "..."
									: failedToLoad(reposQuery)
										? "-"
										: repositories?.length || 0
							}
						/>
					}
					onClick={() => navigate(`/repositories?host=${hostId}`)}
					title="View repositories for this host"
				/>
			</div>

			{/* Main Content - Full Width */}
			<div className="flex-1 md:overflow-hidden">
				{/* Mobile View - All sections as cards stacked vertically */}
				<div className="md:hidden space-y-4 pb-4">
					{canManagePatching() && (
						<HostPatchActions
							host={host}
							hostId={hostId}
							connected={Boolean(wsStatus?.connected)}
							onPatchAll={() => setShowPatchConfirmModal(true)}
							onPatchSuccess={handlePatchWizardSuccess}
						/>
					)}
					{/* Host Info Card */}
					<div className="card p-4">
						<h3 className="text-lg font-semibold text-secondary-900 dark:text-white mb-4 flex items-center gap-2">
							<Server className="h-5 w-5 text-primary-600" />
							Host Information
						</h3>
						<div className="space-y-4">
							<div className="space-y-3">
								<div>
									<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
										Friendly Name
									</p>
									<InlineEdit
										value={host.friendly_name}
										onSave={(newName) =>
											updateFriendlyNameMutation.mutate(newName)
										}
										disabled={!canManageHosts()}
										placeholder="Enter friendly name..."
										maxLength={100}
										validate={(value) => {
											if (!value.trim()) return "Friendly name is required";
											if (value.trim().length < 1)
												return "Friendly name must be at least 1 character";
											if (value.trim().length > 100)
												return "Friendly name must be less than 100 characters";
											return null;
										}}
										className="w-full text-sm"
									/>
								</div>

								{host.hostname && (
									<div>
										<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
											System Hostname
										</p>
										<p className="font-medium text-secondary-900 dark:text-white font-mono text-sm">
											{host.hostname}
										</p>
									</div>
								)}

								{host.machine_id && (
									<div>
										<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
											Machine ID
										</p>
										<p className="font-medium text-secondary-900 dark:text-white font-mono text-sm break-all">
											{host.machine_id}
										</p>
									</div>
								)}

								<div>
									<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
										Host Groups
									</p>
									{(() => {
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
												options={hostGroups}
												placeholder="Select groups..."
												disabled={!canManageHosts()}
												className="w-full"
											/>
										);
									})()}
								</div>

								<div>
									<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
										Policy
									</p>
									<button
										type="button"
										onClick={() =>
											mobileIntegrationsRef.current?.scrollIntoView({
												behavior: "smooth",
												block: "start",
											})
										}
										className="inline-flex items-center min-h-[44px] text-sm text-primary-600 dark:text-primary-400 hover:underline"
									>
										See the host's policy
									</button>
								</div>

								<div>
									<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
										Operating System
									</p>
									<div className="flex items-center gap-2">
										<OSIcon osType={host.os_type} className="h-4 w-4" />
										<p className="font-medium text-secondary-900 dark:text-white text-sm">
											{host.os_type} {host.os_version}
										</p>
									</div>
								</div>

								<UpgradeMethodField host={host} />

								<div>
									<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
										Agent Version
									</p>
									<div className="flex items-center gap-1.5 font-medium text-secondary-900 dark:text-white text-sm">
										<span>{host.agent_version || "Unknown"}</span>
										<AgentVersionIndicators host={host} />
									</div>
								</div>

								<div>
									<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
										Config Version
									</p>
									<div className="font-medium text-secondary-900 dark:text-white text-sm">
										<ConfigVersionValue host={host} />
									</div>
								</div>

								<div>
									<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
										Agent Auto-update
									</p>
									<div className="flex items-center gap-2">
										<Toggle
											size="sm"
											checked={Boolean(host.auto_update)}
											onChange={() => handleAutoUpdateToggle()}
											disabled={!canManageHosts()}
											loading={toggleAutoUpdateMutation.isPending}
											ariaLabel="Agent auto-update"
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
								</div>

								{canManageHosts() && (
									<div>
										<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
											Force Agent Version Upgrade
										</p>
										<button
											type="button"
											onClick={() => forceAgentUpdateMutation.mutate()}
											disabled={
												forceAgentUpdateMutation.isPending ||
												!wsStatus?.connected
											}
											title={
												!wsStatus?.connected
													? "Agent is not connected"
													: "Force agent to update now"
											}
											className="flex items-center gap-1.5 px-3 py-1.5 text-xs font-medium text-primary-600 dark:text-primary-400 bg-primary-50 dark:bg-primary-900/20 border border-primary-200 dark:border-primary-800 rounded-md hover:bg-primary-100 dark:hover:bg-primary-900/40 transition-colors disabled:opacity-50 disabled:cursor-not-allowed"
										>
											<RefreshCw
												className={`h-3 w-3 ${
													forceAgentUpdateMutation.isPending
														? "animate-spin"
														: ""
												}`}
											/>
											{forceAgentUpdateMutation.isPending
												? "Updating..."
												: wsStatus?.connected
													? "Update Now"
													: "Offline"}
										</button>
										{updateMessage.text && (
											<p className="text-xs mt-1.5 text-secondary-600 dark:text-white">
												{updateMessage.text}
												{updateMessage.jobId && (
													<span className="ml-1 font-mono text-secondary-500">
														(Job #{updateMessage.jobId})
													</span>
												)}
											</p>
										)}
									</div>
								)}
							</div>
						</div>
					</div>

					<HostRebootCard
						framed
						hostId={hostId}
						host={host}
						rebootState={rebootState}
						canReboot={canReboot}
						onReboot={() => setShowRebootModal(true)}
					/>

					{!isDesktop && !nodeSummaryPending && (
						<HypervisorCard
							framed
							hostId={hostId}
							host={host}
							isHypervisor={isHypervisor}
						/>
					)}

					{!isDesktop && isHypervisor && (
						<div ref={mobileGuestsRef} className="card p-4 scroll-mt-20">
							<h3 className="text-lg font-semibold text-secondary-900 dark:text-white mb-4">
								Guests
							</h3>
							<GuestsTab
								hostId={hostId}
								host={host}
								platform={hypervisorPlatform}
							/>
						</div>
					)}

					{/* Network Card */}
					{(host.dns_servers || host.network_interfaces) && (
						<div className="card p-4">
							<h3 className="text-lg font-semibold text-secondary-900 dark:text-white mb-4 flex items-center gap-2">
								<Wifi className="h-5 w-5 text-primary-600" />
								Network
							</h3>
							<div className="space-y-4">
								{host.dns_servers &&
									Array.isArray(host.dns_servers) &&
									host.dns_servers.length > 0 && (
										<div>
											<p className="text-xs text-secondary-500 dark:text-white mb-2">
												DNS Servers
											</p>
											<div className="space-y-1">
												{host.dns_servers.map((dns) => (
													<div
														key={dns}
														className="bg-secondary-50 dark:bg-secondary-700 p-2 rounded border border-secondary-200 dark:border-secondary-600"
													>
														<p className="font-medium text-secondary-900 dark:text-white font-mono text-sm">
															{dns}
														</p>
													</div>
												))}
											</div>
										</div>
									)}

								{host.network_interfaces &&
									Array.isArray(host.network_interfaces) &&
									host.network_interfaces.length > 0 && (
										<div>
											<p className="text-xs text-secondary-500 dark:text-white mb-3">
												Network Interfaces
											</p>
											<div className="grid grid-cols-1 md:grid-cols-2 gap-4">
												{host.network_interfaces.map((iface) => (
													<div
														key={iface.name}
														className="border border-secondary-200 dark:border-secondary-700 rounded-lg p-3 bg-secondary-50 dark:bg-secondary-900/50"
													>
														{/* Interface Header */}
														<div className="flex items-center justify-between mb-3">
															<div className="flex items-center gap-2">
																<p className="font-semibold text-secondary-900 dark:text-white text-sm">
																	{iface.name}
																</p>
																{iface.type && (
																	<span className="text-xs text-secondary-500 dark:text-white bg-secondary-200 dark:bg-secondary-700 px-2 py-0.5 rounded">
																		{iface.type}
																	</span>
																)}
																{iface.status && (
																	<span
																		className={`text-xs font-medium px-2 py-0.5 rounded ${
																			iface.status === "up"
																				? "bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200"
																				: "bg-red-100 text-red-800 dark:bg-red-900 dark:text-red-200"
																		}`}
																	>
																		{iface.status === "up" ? "UP" : "DOWN"}
																	</span>
																)}
															</div>
															{canManageHosts() && (
																<button
																	type="button"
																	onClick={() =>
																		setPrimaryInterfaceMutation.mutate(
																			host?.primary_interface === iface.name
																				? null
																				: iface.name,
																		)
																	}
																	disabled={
																		setPrimaryInterfaceMutation.isPending
																	}
																	className="p-1 rounded hover:bg-secondary-200 dark:hover:bg-secondary-700 transition-colors"
																	title={
																		host?.primary_interface === iface.name
																			? "Clear main interface"
																			: "Set as main interface"
																	}
																>
																	<Star
																		className={`h-4 w-4 ${
																			host?.primary_interface === iface.name
																				? "fill-amber-400 text-amber-500"
																				: "text-secondary-400 hover:text-amber-500"
																		}`}
																	/>
																</button>
															)}
														</div>

														{/* Interface Details */}
														<div className="grid grid-cols-1 md:grid-cols-2 gap-3 text-xs mb-3">
															{iface.macAddress && (
																<div>
																	<p className="text-secondary-500 dark:text-white mb-0.5">
																		MAC Address
																	</p>
																	<p className="font-mono text-secondary-900 dark:text-white">
																		{iface.macAddress}
																	</p>
																</div>
															)}
															{iface.mtu && (
																<div>
																	<p className="text-secondary-500 dark:text-white mb-0.5">
																		MTU
																	</p>
																	<p className="text-secondary-900 dark:text-white">
																		{iface.mtu}
																	</p>
																</div>
															)}
															{iface.linkSpeed && iface.linkSpeed > 0 && (
																<div>
																	<p className="text-secondary-500 dark:text-white mb-0.5">
																		Link Speed
																	</p>
																	<p className="text-secondary-900 dark:text-white">
																		{iface.linkSpeed} Mbps
																		{iface.duplex &&
																			` (${iface.duplex} duplex)`}
																	</p>
																</div>
															)}
														</div>

														{/* Addresses */}
														{iface.addresses &&
															Array.isArray(iface.addresses) &&
															iface.addresses.length > 0 && (
																<div className="space-y-2 pt-2 border-t border-secondary-200 dark:border-secondary-700">
																	<p className="text-xs font-medium text-secondary-500 dark:text-white mb-2">
																		IP Addresses
																	</p>
																	<div className="space-y-2">
																		{iface.addresses.map((addr) => (
																			<div
																				key={`${addr.address}-${addr.family}`}
																				className="bg-white dark:bg-secondary-800 rounded p-2 border border-secondary-200 dark:border-secondary-700"
																			>
																				<div className="flex items-center gap-2 mb-1">
																					<span
																						className={`inline-flex items-center px-1.5 py-0.5 rounded text-xs font-medium ${
																							addr.family === "inet6"
																								? "bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200"
																								: "bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200"
																						}`}
																					>
																						{addr.family === "inet6"
																							? "inet6"
																							: "inet"}
																					</span>
																					<span className="font-mono text-sm font-semibold text-secondary-900 dark:text-white">
																						{addr.address}
																						{addr.netmask && (
																							<span className="text-secondary-500 dark:text-white ml-1">
																								{addr.netmask}
																							</span>
																						)}
																					</span>
																				</div>
																				{addr.gateway && (
																					<div className="text-xs text-secondary-600 dark:text-white ml-1">
																						Gateway:{" "}
																						<span className="font-mono">
																							{addr.gateway}
																						</span>
																					</div>
																				)}
																			</div>
																		))}
																	</div>
																</div>
															)}
													</div>
												))}
											</div>
										</div>
									)}
							</div>
						</div>
					)}

					{/* System Card */}
					<div className="card p-4">
						<h3 className="text-lg font-semibold text-secondary-900 dark:text-white mb-4 flex items-center gap-2">
							<Terminal className="h-5 w-5 text-primary-600" />
							System
						</h3>
						<div className="space-y-4">
							{/* System Information */}
							{(host.kernel_version || showSELinux || host.architecture) && (
								<div>
									<h4 className="text-sm font-medium text-secondary-900 dark:text-white mb-3 flex items-center gap-2">
										<Terminal className="h-4 w-4 text-primary-600 dark:text-primary-400" />
										System Information
									</h4>
									<div className="space-y-3">
										{host.architecture && (
											<div>
												<p className="text-xs text-secondary-500 dark:text-white">
													Architecture
												</p>
												<p className="font-medium text-secondary-900 dark:text-white text-sm">
													{host.architecture}
												</p>
											</div>
										)}

										{host.kernel_version && (
											<div>
												<p className="text-xs text-secondary-500 dark:text-white">
													Running Kernel
												</p>
												<p className="font-medium text-secondary-900 dark:text-white font-mono text-sm break-all">
													{host.kernel_version}
												</p>
											</div>
										)}

										{host.installed_kernel_version && (
											<div>
												<p className="text-xs text-secondary-500 dark:text-white">
													Installed Kernel
												</p>
												<p className="font-medium text-secondary-900 dark:text-white font-mono text-sm break-all">
													{host.installed_kernel_version}
												</p>
											</div>
										)}

										{showSELinux && (
											<div>
												<p className="text-xs text-secondary-500 dark:text-white">
													SELinux Status
												</p>
												<span
													className={`inline-flex items-center px-2 py-1 rounded text-xs font-medium ${
														host.selinux_status === "enabled"
															? "bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200"
															: host.selinux_status === "permissive"
																? "bg-yellow-100 text-yellow-800 dark:bg-yellow-900 dark:text-yellow-200"
																: "bg-gray-100 text-gray-800 dark:bg-gray-700 dark:text-gray-200"
													}`}
												>
													{host.selinux_status}
												</span>
											</div>
										)}
									</div>
								</div>
							)}

							{/* Resource Information */}
							{(host.boot_time ||
								host.system_uptime ||
								host.cpu_model ||
								host.cpu_cores ||
								host.ram_installed ||
								host.swap_size !== undefined ||
								(host.load_average &&
									Array.isArray(host.load_average) &&
									host.load_average.length > 0 &&
									host.load_average.some((load) => load != null)) ||
								(host.disk_details &&
									Array.isArray(host.disk_details) &&
									host.disk_details.length > 0)) && (
								<div className="pt-4 border-t border-secondary-200 dark:border-secondary-600">
									<h4 className="text-sm font-medium text-secondary-900 dark:text-white mb-3 flex items-center gap-2">
										<Monitor className="h-4 w-4 text-primary-600 dark:text-primary-400" />
										Resource Information
									</h4>
									<div className="space-y-3">
										{displayUptime && (
											<div>
												<p className="text-xs text-secondary-500 dark:text-white">
													System Uptime
												</p>
												<p className="font-medium text-secondary-900 dark:text-white text-sm">
													{displayUptime}
												</p>
											</div>
										)}

										{host.cpu_model && (
											<div>
												<p className="text-xs text-secondary-500 dark:text-white">
													CPU Model
												</p>
												<p className="font-medium text-secondary-900 dark:text-white text-sm">
													{host.cpu_model}
												</p>
											</div>
										)}

										{host.cpu_cores && (
											<div>
												<p className="text-xs text-secondary-500 dark:text-white">
													CPU Cores
												</p>
												<p className="font-medium text-secondary-900 dark:text-white text-sm">
													{host.cpu_cores}
												</p>
											</div>
										)}

										{host.ram_installed != null && (
											<div>
												<p className="text-xs text-secondary-500 dark:text-white">
													RAM Installed
												</p>
												<p className="font-medium text-secondary-900 dark:text-white text-sm">
													{format_memory_gib(host.ram_installed)}
												</p>
											</div>
										)}

										{host.swap_size !== undefined &&
											host.swap_size !== null && (
												<div>
													<p className="text-xs text-secondary-500 dark:text-white">
														Swap Size
													</p>
													<p className="font-medium text-secondary-900 dark:text-white text-sm">
														{format_memory_gib(host.swap_size)}
													</p>
												</div>
											)}

										{host.load_average &&
											Array.isArray(host.load_average) &&
											host.load_average.length > 0 &&
											host.load_average.some((load) => load != null) && (
												<div>
													<p className="text-xs text-secondary-500 dark:text-white">
														Load Average
													</p>
													<p className="font-medium text-secondary-900 dark:text-white text-sm">
														{host.load_average
															.map((load, slot) => ({ load, slot }))
															.filter(({ load }) => load != null)
															.map(({ load, slot }, index) => (
																<span key={`load-${slot}`}>
																	{typeof load === "number"
																		? load.toFixed(2)
																		: String(load)}
																	{index <
																		host.load_average.filter(
																			(load) => load != null,
																		).length -
																			1 && ", "}
																</span>
															))}
													</p>
												</div>
											)}

										{host.disk_details &&
											Array.isArray(host.disk_details) &&
											host.disk_details.length > 0 && (
												<div className="pt-3 border-t border-secondary-200 dark:border-secondary-600">
													<h5 className="text-sm font-medium text-secondary-900 dark:text-white mb-3 flex items-center gap-2">
														<HardDrive className="h-4 w-4 text-primary-600 dark:text-primary-400" />
														Disk Usage
													</h5>
													<div className="space-y-3 max-h-80 overflow-y-auto pr-2">
														{host.disk_details.map((disk, index) => (
															<div
																key={`${disk.name ?? ""}-${disk.mountpoint ?? index}`}
																className="bg-secondary-50 dark:bg-secondary-700 p-3 rounded-lg"
															>
																<div className="flex items-center gap-2 mb-2">
																	<HardDrive className="h-4 w-4 text-secondary-500" />
																	<span className="font-medium text-secondary-900 dark:text-white text-sm">
																		{disk.name || `Disk ${index + 1}`}
																	</span>
																</div>
																{disk.size && (
																	<p className="text-xs text-secondary-600 dark:text-white mb-1">
																		Size: {disk.size}
																	</p>
																)}
																{disk.mountpoint && (
																	<p className="text-xs text-secondary-600 dark:text-white mb-1">
																		Mount: {disk.mountpoint}
																	</p>
																)}
																{disk.usage &&
																	typeof disk.usage === "number" && (
																		<div className="mt-2">
																			<div className="flex justify-between text-xs text-secondary-600 dark:text-white mb-1">
																				<span>Usage</span>
																				<span>{disk.usage}%</span>
																			</div>
																			<div className="w-full bg-secondary-200 dark:bg-secondary-600 rounded-full h-2">
																				<div
																					className="bg-primary-600 dark:bg-primary-400 h-2 rounded-full transition-all duration-300"
																					style={{
																						width: `${Math.min(Math.max(disk.usage, 0), 100)}%`,
																					}}
																				></div>
																			</div>
																		</div>
																	)}
															</div>
														))}
													</div>
												</div>
											)}
									</div>
								</div>
							)}

							{/* No Data State */}
							{!host.kernel_version &&
								!showSELinux &&
								!host.architecture &&
								!host.boot_time &&
								!host.system_uptime &&
								!host.cpu_model &&
								!host.cpu_cores &&
								!host.ram_installed &&
								host.swap_size === undefined &&
								(!host.load_average ||
									!Array.isArray(host.load_average) ||
									host.load_average.length === 0 ||
									!host.load_average.some((load) => load != null)) &&
								(!host.disk_details ||
									!Array.isArray(host.disk_details) ||
									host.disk_details.length === 0) && (
									<div className="text-center py-8">
										<Terminal className="h-8 w-8 text-secondary-400 mx-auto mb-2" />
										<p className="text-sm text-secondary-500 dark:text-white">
											No system information available
										</p>
									</div>
								)}
						</div>
					</div>

					{/* Package Reports + Agent Queue inline cards removed in v2.0.3.
					    Both surfaces are now consolidated into the Agent Activity tab. */}

					{/* Notes Card */}
					<div className="card p-4">
						<h3 className="text-lg font-semibold text-secondary-900 dark:text-white mb-4">
							Notes
						</h3>
						<div className="space-y-4">
							{notesMessage.text && (
								<div
									className={`rounded-md p-4 ${
										notesMessage.type === "success"
											? "bg-green-50 dark:bg-green-900 border border-green-200 dark:border-green-700"
											: "bg-red-50 dark:bg-red-900 border border-red-200 dark:border-red-700"
									}`}
								>
									<div className="flex">
										{notesMessage.type === "success" ? (
											<CheckCircle className="h-5 w-5 text-green-400 dark:text-green-300" />
										) : (
											<AlertCircle className="h-5 w-5 text-red-400 dark:text-red-300" />
										)}
										<div className="ml-3">
											<p
												className={`text-sm font-medium ${
													notesMessage.type === "success"
														? "text-green-800 dark:text-green-200"
														: "text-red-800 dark:text-red-200"
												}`}
											>
												{notesMessage.text}
											</p>
										</div>
									</div>
								</div>
							)}

							<div className="bg-secondary-50 dark:bg-secondary-700 rounded-lg p-4">
								<textarea
									value={notes}
									onChange={(e) => setNotes(e.target.value)}
									readOnly={!canManageHosts()}
									placeholder="Add notes about this host..."
									className="w-full h-32 p-3 border border-secondary-200 dark:border-secondary-600 rounded-lg bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white placeholder-secondary-500 dark:placeholder-secondary-400 focus:ring-2 focus:ring-primary-500 focus:border-primary-500 resize-none"
									maxLength={1000}
								/>
								<div className="flex justify-between items-center mt-3">
									<p className="text-xs text-secondary-500 dark:text-white">
										{notes.length}/1000
									</p>
									{canManageHosts() && (
										<button
											type="button"
											onClick={() => {
												updateNotesMutation.mutate({
													hostId: host.id,
													notes: notes,
												});
											}}
											disabled={updateNotesMutation.isPending}
											className="btn-primary px-3 py-1.5 text-xs disabled:opacity-50 disabled:cursor-not-allowed"
										>
											{updateNotesMutation.isPending
												? "Saving..."
												: "Save Notes"}
										</button>
									)}
								</div>
							</div>
						</div>
					</div>

					{/* Integrations Card */}
					<div ref={mobileIntegrationsRef} className="scroll-mt-20">
						<h3 className="text-lg font-semibold text-secondary-900 dark:text-white mb-4">
							Policy
						</h3>
						{renderPolicyPanel()}
					</div>

					{/* Reporting Card */}
					{settings?.alerts_enabled !== false && (
						<div className="card p-4">
							<h3 className="text-lg font-semibold text-secondary-900 dark:text-white mb-4 flex items-center gap-2">
								<AlertTriangle className="h-5 w-5 text-primary-600" />
								Reporting
							</h3>
							<div className="space-y-4">
								<p className="text-xs text-secondary-600 dark:text-white">
									Control whether this host triggers alert entries when it goes
									offline. When disabled, no alerts will be created for this
									host even if the global setting is enabled.
								</p>

								{/* Settings - Side by Side on larger mobile, stacked on small */}
								<div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
									{/* Current Setting */}
									<div>
										<label className="text-xs font-medium text-secondary-500 dark:text-white mb-2 block">
											Current Setting
										</label>
										<div className="text-sm text-secondary-900 dark:text-white">
											{host?.host_down_alerts_enabled === null ? (
												<span className="inline-flex items-center px-2 py-1 rounded bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200">
													Inherit from global settings
												</span>
											) : host?.host_down_alerts_enabled === true ? (
												<span className="inline-flex items-center px-2 py-1 rounded bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200">
													Enabled
												</span>
											) : (
												<span className="inline-flex items-center px-2 py-1 rounded bg-gray-100 text-gray-800 dark:bg-gray-700 dark:text-gray-200">
													Disabled
												</span>
											)}
										</div>
									</div>

									{/* Global Setting Reference */}
									{hostDownAlertConfig && (
										<div>
											<label className="text-xs font-medium text-secondary-500 dark:text-white mb-2 block">
												Global Setting
											</label>
											<div className="text-sm text-secondary-600 dark:text-white">
												{settings?.alerts_enabled === false ? (
													<span className="inline-flex items-center px-2 py-1 rounded bg-gray-100 text-gray-800 dark:bg-gray-700 dark:text-gray-200">
														Disabled (Master Switch Off)
													</span>
												) : hostDownAlertConfig.is_enabled ? (
													<span className="inline-flex items-center px-2 py-1 rounded bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200">
														Enabled
													</span>
												) : (
													<span className="inline-flex items-center px-2 py-1 rounded bg-gray-100 text-gray-800 dark:bg-gray-700 dark:text-gray-200">
														Disabled
													</span>
												)}
												{host?.host_down_alerts_enabled === null &&
													settings?.alerts_enabled !== false && (
														<span className="ml-2 text-xs text-secondary-500 dark:text-white block mt-1">
															(currently inherited)
														</span>
													)}
											</div>
										</div>
									)}
								</div>

								{/* Action Buttons */}
								{canManageHosts() && (
									<div className="flex flex-wrap gap-2">
										<button
											type="button"
											onClick={() => {
												if (host?.host_down_alerts_enabled !== null) {
													toggleHostDownAlertsMutation.mutate(null);
												}
											}}
											aria-pressed={host?.host_down_alerts_enabled === null}
											disabled={toggleHostDownAlertsMutation.isPending}
											className={`px-3 py-1.5 ${
												host?.host_down_alerts_enabled === null
													? "btn-primary cursor-default"
													: "btn-outline"
											} disabled:opacity-50 disabled:cursor-not-allowed`}
										>
											Inherit
										</button>
										<button
											type="button"
											onClick={() => {
												if (host?.host_down_alerts_enabled !== true) {
													toggleHostDownAlertsMutation.mutate(true);
												}
											}}
											aria-pressed={host?.host_down_alerts_enabled === true}
											disabled={toggleHostDownAlertsMutation.isPending}
											className={`px-3 py-1.5 ${
												host?.host_down_alerts_enabled === true
													? "btn-success cursor-default"
													: "btn-outline"
											} disabled:opacity-50 disabled:cursor-not-allowed`}
										>
											Enable
										</button>
										<button
											type="button"
											onClick={() => {
												if (host?.host_down_alerts_enabled !== false) {
													toggleHostDownAlertsMutation.mutate(false);
												}
											}}
											aria-pressed={host?.host_down_alerts_enabled === false}
											disabled={toggleHostDownAlertsMutation.isPending}
											className={`px-3 py-1.5 ${
												host?.host_down_alerts_enabled === false
													? "btn-danger cursor-default"
													: "btn-outline"
											} disabled:opacity-50 disabled:cursor-not-allowed`}
										>
											Disable
										</button>
									</div>
								)}

								{/* Success/Error Message */}
								{updateMessage.text && (
									<div
										className={`text-sm ${
											updateMessage.text.includes("successfully")
												? "text-green-600 dark:text-green-400"
												: "text-red-600 dark:text-red-400"
										}`}
									>
										{updateMessage.text}
									</div>
								)}
							</div>
						</div>
					)}
				</div>

				{/* Desktop View - Tab Interface */}
				<div className="hidden md:block card">
					<div className="p-4">
						{/* Host Information */}
						{activeTab === "host" && (
							<div className="space-y-4">
								<div className="grid grid-cols-1 md:grid-cols-2 gap-4">
									<div>
										<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
											Friendly Name
										</p>
										<InlineEdit
											value={host.friendly_name}
											onSave={(newName) =>
												updateFriendlyNameMutation.mutate(newName)
											}
											disabled={!canManageHosts()}
											placeholder="Enter friendly name..."
											maxLength={100}
											validate={(value) => {
												if (!value.trim()) return "Friendly name is required";
												if (value.trim().length < 1)
													return "Friendly name must be at least 1 character";
												if (value.trim().length > 100)
													return "Friendly name must be less than 100 characters";
												return null;
											}}
											className="w-full text-sm"
										/>
									</div>

									<div>
										<p className="text-xs text-secondary-500 dark:text-white mb-1.5 flex items-center gap-2">
											IP Address
											{host?.primary_interface && (
												<span className="text-xs text-amber-600 dark:text-amber-400">
													(from {host.primary_interface})
												</span>
											)}
										</p>
										<InlineEdit
											value={host.ip || ""}
											onSave={(newIp) => {
												if (!newIp.trim()) {
													updateConnectionMutation.mutate({ ip: null });
												} else {
													updateConnectionMutation.mutate({ ip: newIp.trim() });
												}
											}}
											placeholder="No IP set (click to add)"
											disabled={!canManageHosts() || !!host?.primary_interface}
											validate={(value) => {
												if (
													value.trim() &&
													!/^(\d{1,3}\.){3}\d{1,3}$/.test(value.trim()) &&
													!/^(?=.*:.*:)[0-9a-fA-F:]+(\d{1,3}(\.\d{1,3}){3})?$/.test(
														value.trim(),
													)
												) {
													return "Invalid IP address format";
												}
												return null;
											}}
											className="w-full text-sm font-mono"
										/>
									</div>

									<div>
										<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
											Hostname
										</p>
										<InlineEdit
											value={host.hostname || ""}
											onSave={(newHostname) => {
												if (!newHostname.trim()) {
													updateConnectionMutation.mutate({ hostname: null });
												} else {
													updateConnectionMutation.mutate({
														hostname: newHostname.trim(),
													});
												}
											}}
											disabled={!canManageHosts()}
											placeholder="No hostname set (click to add)"
											maxLength={255}
											className="w-full text-sm font-mono"
										/>
									</div>

									{host.machine_id && (
										<div>
											<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
												Machine ID
											</p>
											<p className="font-medium text-secondary-900 dark:text-white font-mono text-sm break-all">
												{host.machine_id}
											</p>
										</div>
									)}

									<div>
										<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
											Host Groups
										</p>
										{/* Extract group IDs from the new many-to-many structure */}
										{(() => {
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
													options={hostGroups}
													placeholder="Select groups..."
													disabled={!canManageHosts()}
													className="w-full"
												/>
											);
										})()}
									</div>

									<div>
										<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
											Policy
										</p>
										<button
											type="button"
											onClick={() => handleTabChange("policy")}
											className="text-sm text-primary-600 dark:text-primary-400 hover:underline"
										>
											See in Policy tab
										</button>
									</div>

									<div>
										<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
											Operating System
										</p>
										<div className="flex items-center gap-2">
											<OSIcon osType={host.os_type} className="h-4 w-4" />
											<p className="font-medium text-secondary-900 dark:text-white text-sm">
												{host.os_type} {host.os_version}
											</p>
										</div>
									</div>

									<UpgradeMethodField host={host} />

									<div>
										<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
											Agent Version
										</p>
										<div className="flex items-center gap-1.5 font-medium text-secondary-900 dark:text-white text-sm">
											<span>{host.agent_version || "Unknown"}</span>
											<AgentVersionIndicators host={host} />
										</div>
									</div>

									<div>
										<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
											Config Version
										</p>
										<div className="font-medium text-secondary-900 dark:text-white text-sm">
											<ConfigVersionValue host={host} />
										</div>
									</div>

									<div>
										<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
											Agent Auto-update
										</p>
										<div className="flex items-center gap-2">
											<Toggle
												size="sm"
												checked={Boolean(host.auto_update)}
												onChange={() => handleAutoUpdateToggle()}
												disabled={!canManageHosts()}
												loading={toggleAutoUpdateMutation.isPending}
												ariaLabel="Agent auto-update"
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
									</div>

									{canManageHosts() && (
										<div>
											<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
												Force Agent Version Upgrade
											</p>
											<button
												type="button"
												onClick={() => forceAgentUpdateMutation.mutate()}
												disabled={
													forceAgentUpdateMutation.isPending ||
													!wsStatus?.connected
												}
												title={
													!wsStatus?.connected
														? "Agent is not connected"
														: "Force agent to update now"
												}
												className="flex items-center gap-1.5 px-3 py-1.5 text-xs font-medium text-primary-600 dark:text-primary-400 bg-primary-50 dark:bg-primary-900/20 border border-primary-200 dark:border-primary-800 rounded-md hover:bg-primary-100 dark:hover:bg-primary-900/40 transition-colors disabled:opacity-50 disabled:cursor-not-allowed"
											>
												<RefreshCw
													className={`h-3 w-3 ${
														forceAgentUpdateMutation.isPending
															? "animate-spin"
															: ""
													}`}
												/>
												{forceAgentUpdateMutation.isPending
													? "Updating..."
													: wsStatus?.connected
														? "Update Now"
														: "Offline"}
											</button>
											{updateMessage.text && (
												<p className="text-xs mt-1.5 text-secondary-600 dark:text-white">
													{updateMessage.text}
													{updateMessage.jobId && (
														<span className="ml-1 font-mono text-secondary-500">
															(Job #{updateMessage.jobId})
														</span>
													)}
												</p>
											)}
										</div>
									)}
								</div>
								<HostRebootCard
									hostId={hostId}
									host={host}
									rebootState={rebootState}
									canReboot={canReboot}
									onReboot={() => setShowRebootModal(true)}
								/>
								{isDesktop && !nodeSummaryPending && (
									<HypervisorCard
										hostId={hostId}
										host={host}
										isHypervisor={isHypervisor}
									/>
								)}
							</div>
						)}

						{isDesktop && activeTab === "guests" && (
							<GuestsTab
								hostId={hostId}
								host={host}
								platform={hypervisorPlatform}
							/>
						)}

						{/* Network Information */}
						{activeTab === "network" &&
							(host.dns_servers || host.network_interfaces) && (
								<div className="space-y-6">
									{/* DNS Servers */}
									{host.dns_servers &&
										Array.isArray(host.dns_servers) &&
										host.dns_servers.length > 0 && (
											<div>
												<h4 className="text-sm font-medium text-secondary-900 dark:text-white mb-3 flex items-center gap-2">
													<Wifi className="h-4 w-4 text-primary-600 dark:text-primary-400" />
													DNS Servers
												</h4>
												<div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-3">
													{host.dns_servers.map((dns) => (
														<div
															key={dns}
															className="bg-secondary-50 dark:bg-secondary-700 p-3 rounded-lg border border-secondary-200 dark:border-secondary-600"
														>
															<p className="font-mono text-sm font-medium text-secondary-900 dark:text-white">
																{dns}
															</p>
														</div>
													))}
												</div>
											</div>
										)}

									{/* Network Interfaces */}
									{host.network_interfaces &&
										Array.isArray(host.network_interfaces) &&
										host.network_interfaces.length > 0 && (
											<div>
												<h4 className="text-sm font-medium text-secondary-900 dark:text-white mb-4 flex items-center gap-2">
													<Wifi className="h-4 w-4 text-primary-600 dark:text-primary-400" />
													Network Interfaces
												</h4>
												<div className="grid grid-cols-1 md:grid-cols-2 gap-4">
													{host.network_interfaces.map((iface) => (
														<div
															key={iface.name}
															className="border border-secondary-200 dark:border-secondary-700 rounded-lg p-4 bg-secondary-50 dark:bg-secondary-900/50"
														>
															{/* Interface Header */}
															<div className="flex items-center justify-between mb-3">
																<div className="flex items-center gap-2">
																	<p className="font-semibold text-secondary-900 dark:text-white text-sm">
																		{iface.name}
																	</p>
																	{iface.type && (
																		<span className="text-xs text-secondary-500 dark:text-white bg-secondary-200 dark:bg-secondary-700 px-2 py-0.5 rounded">
																			{iface.type}
																		</span>
																	)}
																	{iface.status && (
																		<span
																			className={`text-xs font-medium px-2 py-0.5 rounded ${
																				iface.status === "up"
																					? "bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200"
																					: "bg-red-100 text-red-800 dark:bg-red-900 dark:text-red-200"
																			}`}
																		>
																			{iface.status === "up" ? "UP" : "DOWN"}
																		</span>
																	)}
																</div>
																{canManageHosts() && (
																	<button
																		type="button"
																		onClick={() =>
																			setPrimaryInterfaceMutation.mutate(
																				host?.primary_interface === iface.name
																					? null
																					: iface.name,
																			)
																		}
																		disabled={
																			setPrimaryInterfaceMutation.isPending
																		}
																		className="p-1 rounded hover:bg-secondary-200 dark:hover:bg-secondary-700 transition-colors"
																		title={
																			host?.primary_interface === iface.name
																				? "Clear main interface"
																				: "Set as main interface"
																		}
																	>
																		<Star
																			className={`h-4 w-4 ${
																				host?.primary_interface === iface.name
																					? "fill-amber-400 text-amber-500"
																					: "text-secondary-400 hover:text-amber-500"
																			}`}
																		/>
																	</button>
																)}
															</div>

															{/* Interface Details */}
															<div className="grid grid-cols-1 md:grid-cols-2 gap-3 text-xs mb-3">
																{iface.macAddress && (
																	<div>
																		<p className="text-secondary-500 dark:text-white mb-0.5">
																			MAC Address
																		</p>
																		<p className="font-mono text-secondary-900 dark:text-white">
																			{iface.macAddress}
																		</p>
																	</div>
																)}
																{iface.mtu && (
																	<div>
																		<p className="text-secondary-500 dark:text-white mb-0.5">
																			MTU
																		</p>
																		<p className="text-secondary-900 dark:text-white">
																			{iface.mtu}
																		</p>
																	</div>
																)}
																{iface.linkSpeed && iface.linkSpeed > 0 && (
																	<div>
																		<p className="text-secondary-500 dark:text-white mb-0.5">
																			Link Speed
																		</p>
																		<p className="text-secondary-900 dark:text-white">
																			{iface.linkSpeed} Mbps
																			{iface.duplex &&
																				` (${iface.duplex} duplex)`}
																		</p>
																	</div>
																)}
															</div>

															{/* Addresses */}
															{iface.addresses &&
																Array.isArray(iface.addresses) &&
																iface.addresses.length > 0 && (
																	<div className="space-y-2 pt-3 border-t border-secondary-200 dark:border-secondary-700">
																		<p className="text-xs font-medium text-secondary-500 dark:text-white mb-2">
																			IP Addresses
																		</p>
																		<div className="space-y-2">
																			{iface.addresses.map((addr) => (
																				<div
																					key={`${addr.address}-${addr.family}`}
																					className="bg-white dark:bg-secondary-800 rounded p-2 border border-secondary-200 dark:border-secondary-700"
																				>
																					<div className="flex items-center gap-2 mb-1">
																						<span
																							className={`inline-flex items-center px-1.5 py-0.5 rounded text-xs font-medium ${
																								addr.family === "inet6"
																									? "bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200"
																									: "bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200"
																							}`}
																						>
																							{addr.family === "inet6"
																								? "inet6"
																								: "inet"}
																						</span>
																						<span className="font-mono text-sm font-semibold text-secondary-900 dark:text-white">
																							{addr.address}
																							{addr.netmask && (
																								<span className="text-secondary-500 dark:text-white ml-1">
																									{addr.netmask}
																								</span>
																							)}
																						</span>
																					</div>
																					{addr.gateway && (
																						<div className="text-xs text-secondary-600 dark:text-white ml-1">
																							Gateway:{" "}
																							<span className="font-mono">
																								{addr.gateway}
																							</span>
																						</div>
																					)}
																				</div>
																			))}
																		</div>
																	</div>
																)}
														</div>
													))}
												</div>
											</div>
										)}
								</div>
							)}

						{/* System Information */}
						{activeTab === "system" && (
							<div className="space-y-6">
								{/* Basic System Information */}
								{(host.kernel_version ||
									showSELinux ||
									host.architecture ||
									host.package_manager) && (
									<div>
										<h4 className="text-sm font-medium text-secondary-900 dark:text-white mb-3 flex items-center gap-2">
											<Terminal className="h-4 w-4 text-primary-600 dark:text-primary-400" />
											System Information
										</h4>
										<div className="grid grid-cols-1 md:grid-cols-3 gap-4">
											{host.architecture && (
												<div>
													<p className="text-xs text-secondary-500 dark:text-white">
														Architecture
													</p>
													<p className="font-medium text-secondary-900 dark:text-white text-sm">
														{host.architecture}
													</p>
												</div>
											)}

											{host.kernel_version && (
												<div>
													<p className="text-xs text-secondary-500 dark:text-white">
														Running Kernel
													</p>
													<p className="font-medium text-secondary-900 dark:text-white font-mono text-sm break-all">
														{host.kernel_version}
													</p>
												</div>
											)}

											{host.installed_kernel_version && (
												<div>
													<p className="text-xs text-secondary-500 dark:text-white">
														Installed Kernel
													</p>
													<p className="font-medium text-secondary-900 dark:text-white font-mono text-sm break-all">
														{host.installed_kernel_version}
													</p>
												</div>
											)}

											{showSELinux && (
												<div>
													<p className="text-xs text-secondary-500 dark:text-white">
														SELinux Status
													</p>
													<span
														className={`inline-flex items-center px-2 py-1 rounded text-xs font-medium ${
															host.selinux_status === "enabled"
																? "bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200"
																: host.selinux_status === "permissive"
																	? "bg-yellow-100 text-yellow-800 dark:bg-yellow-900 dark:text-yellow-200"
																	: "bg-gray-100 text-gray-800 dark:bg-gray-700 dark:text-gray-200"
														}`}
													>
														{host.selinux_status}
													</span>
												</div>
											)}

											{host.package_manager && (
												<div>
													<p className="text-xs text-secondary-500 dark:text-white">
														Package Manager
													</p>
													<p className="font-medium text-secondary-900 dark:text-white text-sm">
														{host.package_manager}
													</p>
												</div>
											)}
										</div>
									</div>
								)}

								{/* Resource Information */}
								{(host.boot_time ||
									host.system_uptime ||
									host.cpu_model ||
									host.cpu_cores ||
									host.ram_installed ||
									host.swap_size !== undefined ||
									(host.load_average &&
										Array.isArray(host.load_average) &&
										host.load_average.length > 0 &&
										host.load_average.some((load) => load != null)) ||
									(host.disk_details &&
										Array.isArray(host.disk_details) &&
										host.disk_details.length > 0)) && (
									<div className="pt-4 border-t border-secondary-200 dark:border-secondary-600">
										<h4 className="text-sm font-medium text-secondary-900 dark:text-white mb-3 flex items-center gap-2">
											<Monitor className="h-4 w-4 text-primary-600 dark:text-primary-400" />
											Resource Information
										</h4>

										{/* System Overview */}
										<div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-4 gap-4 mb-6">
											{/* System Uptime */}
											{displayUptime && (
												<div className="bg-secondary-50 dark:bg-secondary-700 p-4 rounded-lg">
													<div className="flex items-center gap-2 mb-2">
														<Clock className="h-4 w-4 text-primary-600 dark:text-primary-400" />
														<p className="text-xs text-secondary-500 dark:text-white">
															System Uptime
														</p>
													</div>
													<p className="font-medium text-secondary-900 dark:text-white text-sm">
														{displayUptime}
													</p>
												</div>
											)}

											{/* CPU Model */}
											{host.cpu_model && (
												<div className="bg-secondary-50 dark:bg-secondary-700 p-4 rounded-lg">
													<div className="flex items-center gap-2 mb-2">
														<Cpu className="h-4 w-4 text-primary-600 dark:text-primary-400" />
														<p className="text-xs text-secondary-500 dark:text-white">
															CPU Model
														</p>
													</div>
													<p className="font-medium text-secondary-900 dark:text-white text-sm">
														{host.cpu_model}
													</p>
												</div>
											)}

											{/* CPU Cores */}
											{host.cpu_cores && (
												<div className="bg-secondary-50 dark:bg-secondary-700 p-4 rounded-lg">
													<div className="flex items-center gap-2 mb-2">
														<Cpu className="h-4 w-4 text-primary-600 dark:text-primary-400" />
														<p className="text-xs text-secondary-500 dark:text-white">
															CPU Cores
														</p>
													</div>
													<p className="font-medium text-secondary-900 dark:text-white text-sm">
														{host.cpu_cores}
													</p>
												</div>
											)}

											{/* RAM Installed */}
											{host.ram_installed != null && (
												<div className="bg-secondary-50 dark:bg-secondary-700 p-4 rounded-lg">
													<div className="flex items-center gap-2 mb-2">
														<MemoryStick className="h-4 w-4 text-primary-600 dark:text-primary-400" />
														<p className="text-xs text-secondary-500 dark:text-white">
															RAM Installed
														</p>
													</div>
													<p className="font-medium text-secondary-900 dark:text-white text-sm">
														{format_memory_gib(host.ram_installed)}
													</p>
												</div>
											)}

											{/* Swap Size */}
											{host.swap_size !== undefined &&
												host.swap_size !== null && (
													<div className="bg-secondary-50 dark:bg-secondary-700 p-4 rounded-lg">
														<div className="flex items-center gap-2 mb-2">
															<MemoryStick className="h-4 w-4 text-primary-600 dark:text-primary-400" />
															<p className="text-xs text-secondary-500 dark:text-white">
																Swap Size
															</p>
														</div>
														<p className="font-medium text-secondary-900 dark:text-white text-sm">
															{format_memory_gib(host.swap_size)}
														</p>
													</div>
												)}

											{/* Load Average */}
											{host.load_average &&
												Array.isArray(host.load_average) &&
												host.load_average.length > 0 &&
												host.load_average.some((load) => load != null) && (
													<div className="bg-secondary-50 dark:bg-secondary-700 p-4 rounded-lg">
														<div className="flex items-center gap-2 mb-2">
															<Activity className="h-4 w-4 text-primary-600 dark:text-primary-400" />
															<p className="text-xs text-secondary-500 dark:text-white">
																Load Average
															</p>
														</div>
														<p className="font-medium text-secondary-900 dark:text-white text-sm">
															{host.load_average
																.map((load, slot) => ({ load, slot }))
																.filter(({ load }) => load != null)
																.map(({ load, slot }, index) => (
																	<span key={`load-${slot}`}>
																		{typeof load === "number"
																			? load.toFixed(2)
																			: String(load)}
																		{index <
																			host.load_average.filter(
																				(load) => load != null,
																			).length -
																				1 && ", "}
																	</span>
																))}
														</p>
													</div>
												)}
										</div>

										{/* Disk Information */}
										{host.disk_details &&
											Array.isArray(host.disk_details) &&
											host.disk_details.length > 0 && (
												<div className="pt-4 border-t border-secondary-200 dark:border-secondary-600">
													<h5 className="text-sm font-medium text-secondary-900 dark:text-white mb-3 flex items-center gap-2">
														<HardDrive className="h-4 w-4 text-primary-600 dark:text-primary-400" />
														Disk Usage
													</h5>
													<div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-3 max-h-80 overflow-y-auto pr-2">
														{host.disk_details.map((disk, index) => (
															<div
																key={`${disk.name ?? ""}-${disk.mountpoint ?? index}`}
																className="bg-secondary-50 dark:bg-secondary-700 p-3 rounded-lg"
															>
																<div className="flex items-center gap-2 mb-2">
																	<HardDrive className="h-4 w-4 text-secondary-500" />
																	<span className="font-medium text-secondary-900 dark:text-white text-sm">
																		{disk.name || `Disk ${index + 1}`}
																	</span>
																</div>
																{disk.size && (
																	<p className="text-xs text-secondary-600 dark:text-white mb-1">
																		Size: {disk.size}
																	</p>
																)}
																{disk.mountpoint && (
																	<p className="text-xs text-secondary-600 dark:text-white mb-1">
																		Mount: {disk.mountpoint}
																	</p>
																)}
																{disk.usage &&
																	typeof disk.usage === "number" && (
																		<div className="mt-2">
																			<div className="flex justify-between text-xs text-secondary-600 dark:text-white mb-1">
																				<span>Usage</span>
																				<span>{disk.usage}%</span>
																			</div>
																			<div className="w-full bg-secondary-200 dark:bg-secondary-600 rounded-full h-2">
																				<div
																					className="bg-primary-600 dark:bg-primary-400 h-2 rounded-full transition-all duration-300"
																					style={{
																						width: `${Math.min(Math.max(disk.usage, 0), 100)}%`,
																					}}
																				></div>
																			</div>
																		</div>
																	)}
															</div>
														))}
													</div>
												</div>
											)}
									</div>
								)}

								{/* No Data State */}
								{!host.kernel_version &&
									!showSELinux &&
									!host.architecture &&
									!host.boot_time &&
									!host.system_uptime &&
									!host.cpu_model &&
									!host.cpu_cores &&
									!host.ram_installed &&
									host.swap_size === undefined &&
									(!host.load_average ||
										!Array.isArray(host.load_average) ||
										host.load_average.length === 0 ||
										!host.load_average.some((load) => load != null)) &&
									(!host.disk_details ||
										!Array.isArray(host.disk_details) ||
										host.disk_details.length === 0) && (
										<div className="text-center py-8">
											<Terminal className="h-8 w-8 text-secondary-400 mx-auto mb-2" />
											<p className="text-sm text-secondary-500 dark:text-white">
												No system information available
											</p>
											<p className="text-xs text-secondary-400 dark:text-white mt-1">
												System information will appear once the agent collects
												data from this host
											</p>
										</div>
									)}
							</div>
						)}

						{activeTab === "network" &&
							!(
								host.ip ||
								host.gateway_ip ||
								host.dns_servers ||
								host.network_interfaces
							) && (
								<div className="text-center py-8">
									<Wifi className="h-8 w-8 text-secondary-400 mx-auto mb-2" />
									<p className="text-sm text-secondary-500 dark:text-white">
										No network information available
									</p>
								</div>
							)}

						{activeTab === "vulnerabilities" &&
							(hasModule("pmvas") ? (
								<HostVulnerabilitiesTab
									hostId={hostId}
									hostName={host?.friendly_name || host?.hostname}
								/>
							) : (
								<UpgradeRequiredContent module="pmvas" variant="inline" />
							))}

						{/* Agent Activity (merged Package Reports + Agent Queue) */}
						{activeTab === "activity" && (
							<AgentActivityTab hostId={hostId} canReboot={canReboot} />
						)}

						{/* Terminal - Always mounted and open to preserve connection, hidden when not active. */}
						{host && remoteAccessTabs.terminal && (
							<div className={activeTab === "terminal" ? "" : "hidden"}>
								<SshTerminal
									host={host}
									isOpen={true}
									onClose={() => handleTabChange("host")}
									embedded={true}
								/>
							</div>
						)}

						{/* Notes */}
						{activeTab === "notes" && (
							<div className="space-y-4">
								<div className="flex items-center justify-between">
									<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
										Host Notes
									</h3>
								</div>

								{/* Success/Error Message */}
								{notesMessage.text && (
									<div
										className={`rounded-md p-4 ${
											notesMessage.type === "success"
												? "bg-green-50 dark:bg-green-900 border border-green-200 dark:border-green-700"
												: "bg-red-50 dark:bg-red-900 border border-red-200 dark:border-red-700"
										}`}
									>
										<div className="flex">
											{notesMessage.type === "success" ? (
												<CheckCircle className="h-5 w-5 text-green-400 dark:text-green-300" />
											) : (
												<AlertCircle className="h-5 w-5 text-red-400 dark:text-red-300" />
											)}
											<div className="ml-3">
												<p
													className={`text-sm font-medium ${
														notesMessage.type === "success"
															? "text-green-800 dark:text-green-200"
															: "text-red-800 dark:text-red-200"
													}`}
												>
													{notesMessage.text}
												</p>
											</div>
										</div>
									</div>
								)}

								<div className="bg-secondary-50 dark:bg-secondary-700 rounded-lg p-4">
									<textarea
										value={notes}
										onChange={(e) => setNotes(e.target.value)}
										readOnly={!canManageHosts()}
										placeholder="Add notes about this host... (e.g., purpose, special configurations, maintenance notes)"
										className="w-full h-32 p-3 border border-secondary-200 dark:border-secondary-600 rounded-lg bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white placeholder-secondary-500 dark:placeholder-secondary-400 focus:ring-2 focus:ring-primary-500 focus:border-primary-500 resize-none"
										maxLength={1000}
									/>
									<div className="flex justify-between items-center mt-3">
										<p className="text-xs text-secondary-500 dark:text-white">
											Use this space to add important information about this
											host for your team
										</p>
										<div className="flex items-center gap-2">
											<span className="text-xs text-secondary-400 dark:text-white">
												{notes.length}/1000
											</span>
											{canManageHosts() && (
												<button
													type="button"
													onClick={() => {
														updateNotesMutation.mutate({
															hostId: host.id,
															notes: notes,
														});
													}}
													disabled={updateNotesMutation.isPending}
													className="btn-primary px-3 py-1.5 text-xs disabled:opacity-50 disabled:cursor-not-allowed"
												>
													{updateNotesMutation.isPending
														? "Saving..."
														: "Save Notes"}
												</button>
											)}
										</div>
									</div>
								</div>
							</div>
						)}

						{/* Integrations */}
						{activeTab === "policy" && renderPolicyPanel()}

						{/* Docker Tab */}
						{activeTab === "docker" && (
							<div className="space-y-4">
								{isLoadingDocker ? (
									<div className="flex items-center justify-center h-32">
										<RefreshCw className="h-6 w-6 animate-spin text-primary-600" />
									</div>
								) : failedToLoad(dockerQuery) ? (
									<LoadError query={dockerQuery} what="the Docker data" />
								) : !dockerData ? (
									<div className="text-center py-8">
										<Database className="h-12 w-12 text-gray-400 mx-auto mb-4" />
										<p className="text-gray-500 dark:text-gray-400">
											No Docker data available
										</p>
									</div>
								) : (
									<>
										{/* Docker Sub-tabs with Refresh Button */}
										{(() => {
											// Calculate stacks for tab count
											const stacksSet = new Set();
											dockerData.containers?.forEach((c) => {
												const project =
													c.labels?.["com.docker.compose.project"];
												if (project) stacksSet.add(project);
											});
											const stackCount = stacksSet.size;

											return (
												<div className="flex items-center justify-between gap-2 border-b border-secondary-200 dark:border-secondary-600 pb-2 flex-wrap">
													<div
														ref={dockerSubTabRef}
														className="flex gap-2 flex-wrap glass-segmented"
														data-tone="soft"
													>
														{dockerSubTabIndicator}
														<button
															type="button"
															onClick={() => setDockerSubTab("stacks")}
															data-active={dockerSubTab === "stacks"}
															className={`px-3 py-1.5 text-xs font-medium rounded-t flex items-center gap-1.5 ${
																dockerSubTab === "stacks"
																	? "bg-primary-100 dark:bg-primary-900 text-primary-700 dark:text-primary-300"
																	: "text-secondary-500 dark:text-white hover:bg-secondary-100 dark:hover:bg-secondary-700"
															}`}
														>
															Stacks
															<span className="px-1.5 py-0.5 text-xs rounded bg-orange-100 dark:bg-orange-900/30 text-orange-700 dark:text-orange-400">
																{stackCount}
															</span>
														</button>
														<button
															type="button"
															onClick={() => setDockerSubTab("containers")}
															data-active={dockerSubTab === "containers"}
															className={`px-3 py-1.5 text-xs font-medium rounded-t flex items-center gap-1.5 ${
																dockerSubTab === "containers"
																	? "bg-primary-100 dark:bg-primary-900 text-primary-700 dark:text-primary-300"
																	: "text-secondary-500 dark:text-white hover:bg-secondary-100 dark:hover:bg-secondary-700"
															}`}
														>
															Containers
															<span className="px-1.5 py-0.5 text-xs rounded bg-secondary-200 dark:bg-secondary-600">
																{dockerData.containers?.length || 0}
															</span>
														</button>
														<button
															type="button"
															onClick={() => setDockerSubTab("images")}
															data-active={dockerSubTab === "images"}
															className={`px-3 py-1.5 text-xs font-medium rounded-t flex items-center gap-1.5 ${
																dockerSubTab === "images"
																	? "bg-primary-100 dark:bg-primary-900 text-primary-700 dark:text-primary-300"
																	: "text-secondary-500 dark:text-white hover:bg-secondary-100 dark:hover:bg-secondary-700"
															}`}
														>
															Images
															<span className="px-1.5 py-0.5 text-xs rounded bg-secondary-200 dark:bg-secondary-600">
																{dockerData.images?.length || 0}
															</span>
														</button>
														<button
															type="button"
															onClick={() => setDockerSubTab("volumes")}
															data-active={dockerSubTab === "volumes"}
															className={`px-3 py-1.5 text-xs font-medium rounded-t flex items-center gap-1.5 ${
																dockerSubTab === "volumes"
																	? "bg-primary-100 dark:bg-primary-900 text-primary-700 dark:text-primary-300"
																	: "text-secondary-500 dark:text-white hover:bg-secondary-100 dark:hover:bg-secondary-700"
															}`}
														>
															Volumes
															<span className="px-1.5 py-0.5 text-xs rounded bg-secondary-200 dark:bg-secondary-600">
																{dockerData.volumes?.length || 0}
															</span>
														</button>
														<button
															type="button"
															onClick={() => setDockerSubTab("networks")}
															data-active={dockerSubTab === "networks"}
															className={`px-3 py-1.5 text-xs font-medium rounded-t flex items-center gap-1.5 ${
																dockerSubTab === "networks"
																	? "bg-primary-100 dark:bg-primary-900 text-primary-700 dark:text-primary-300"
																	: "text-secondary-500 dark:text-white hover:bg-secondary-100 dark:hover:bg-secondary-700"
															}`}
														>
															Networks
															<span className="px-1.5 py-0.5 text-xs rounded bg-secondary-200 dark:bg-secondary-600">
																{dockerData.networks?.length || 0}
															</span>
														</button>
													</div>
													<div className="flex items-center gap-2">
														{dockerRefreshMessage.text && (
															<span
																className={`text-xs ${dockerRefreshMessage.isError ? "text-red-600" : "text-green-600"}`}
															>
																{dockerRefreshMessage.text}
															</span>
														)}
														{canManageHosts() && (
															<button
																onClick={() => refreshDockerMutation.mutate()}
																disabled={refreshDockerMutation.isPending}
																className="flex items-center gap-1.5 px-2 py-1.5 text-xs font-medium text-primary-600 dark:text-primary-400 bg-primary-50 dark:bg-primary-900/20 hover:bg-primary-100 dark:hover:bg-primary-900/30 rounded border border-primary-200 dark:border-primary-800 transition-colors disabled:opacity-50"
																title="Re-sync Docker data from agent"
															>
																<RefreshCw
																	className={`h-3.5 w-3.5 ${refreshDockerMutation.isPending ? "animate-spin" : ""}`}
																/>
																Re-sync
															</button>
														)}
														{canManageHosts() && (
															<button
																type="button"
																onClick={() =>
																	dockerImageCheckMutation.mutate()
																}
																disabled={dockerImageCheckMutation.isPending}
																className="flex items-center gap-1.5 px-2 py-1.5 text-xs font-medium text-primary-600 dark:text-primary-400 bg-primary-50 dark:bg-primary-900/20 hover:bg-primary-100 dark:hover:bg-primary-900/30 rounded border border-primary-200 dark:border-primary-800 transition-colors disabled:opacity-50"
																title="Check this host's images against their registries"
															>
																<RefreshCw
																	className={`h-3.5 w-3.5 ${dockerImageCheckMutation.isPending ? "animate-spin" : ""}`}
																/>
																Check for updates
															</button>
														)}
													</div>
												</div>
											);
										})()}

										{/* Stacks Sub-tab */}
										{dockerSubTab === "stacks" && (
											<div className="space-y-4">
												{(() => {
													// Group containers by compose project
													const stacksMap = new Map();
													const standaloneContainers = [];

													dockerData.containers?.forEach((container) => {
														const project =
															container.labels?.["com.docker.compose.project"];
														if (project) {
															if (!stacksMap.has(project)) {
																stacksMap.set(project, []);
															}
															stacksMap.get(project).push(container);
														} else {
															standaloneContainers.push(container);
														}
													});

													const stacks = Array.from(stacksMap.entries()).sort(
														(a, b) => a[0].localeCompare(b[0]),
													);

													if (stacks.length === 0) {
														return (
															<div className="text-center py-8">
																<Server className="h-12 w-12 text-secondary-400 mx-auto mb-3" />
																<p className="text-secondary-500 dark:text-white">
																	No Docker Compose stacks found
																</p>
																<p className="text-xs text-secondary-400 mt-1">
																	Containers started with docker-compose will
																	appear here
																</p>
															</div>
														);
													}

													return (
														<div className="space-y-4">
															{stacks.map(([stackName, containers]) => {
																const runningCount = containers.filter(
																	(c) => c.state === "running",
																).length;
																const totalCount = containers.length;
																const allRunning = runningCount === totalCount;

																return (
																	<div
																		key={stackName}
																		className="bg-secondary-50 dark:bg-secondary-700/30 rounded-lg border border-secondary-200 dark:border-secondary-600 overflow-hidden"
																	>
																		{/* Stack Header */}
																		<div className="px-4 py-3 bg-secondary-100 dark:bg-secondary-700/50 border-b border-secondary-200 dark:border-secondary-600">
																			<div className="flex items-center justify-between">
																				<div className="flex items-center gap-3">
																					<div
																						className={`w-3 h-3 rounded-full ${allRunning ? "bg-green-500" : "bg-yellow-500"}`}
																					/>
																					<h4 className="font-medium text-secondary-900 dark:text-white">
																						{stackName}
																					</h4>
																				</div>
																				<span
																					className={`text-xs px-2 py-1 rounded ${
																						allRunning
																							? "bg-green-100 dark:bg-green-900/30 text-green-700 dark:text-green-400"
																							: "bg-yellow-100 dark:bg-yellow-900/30 text-yellow-700 dark:text-yellow-400"
																					}`}
																				>
																					{runningCount}/{totalCount} running
																				</span>
																			</div>
																		</div>
																		{/* Stack Containers */}
																		<div className="divide-y divide-secondary-200 dark:divide-secondary-600">
																			{containers.map((container) => (
																				<div
																					key={container.id}
																					className="px-4 py-2 flex items-center justify-between hover:bg-secondary-100 dark:hover:bg-secondary-700/50"
																				>
																					<div className="flex items-center gap-3">
																						<span
																							className={`w-2 h-2 rounded-full ${
																								container.state === "running"
																									? "bg-green-500"
																									: container.state === "exited"
																										? "bg-red-500"
																										: "bg-yellow-500"
																							}`}
																						/>
																						<div>
																							<p className="text-sm font-medium">
																								<Link
																									to={`/docker/containers/${container.id}`}
																									className="text-primary-600 dark:text-primary-400 hover:text-primary-900 dark:hover:text-primary-300"
																								>
																									{container.labels?.[
																										"com.docker.compose.service"
																									] || container.name}
																								</Link>
																							</p>
																							<p className="text-xs text-secondary-500 dark:text-white font-mono">
																								{container.image}
																							</p>
																						</div>
																					</div>
																					<span
																						className={`text-xs px-2 py-0.5 rounded ${
																							container.state === "running"
																								? "bg-green-100 dark:bg-green-900/30 text-green-700 dark:text-green-400"
																								: "bg-red-100 dark:bg-red-900/30 text-red-700 dark:text-red-400"
																						}`}
																					>
																						{container.state}
																					</span>
																				</div>
																			))}
																		</div>
																	</div>
																);
															})}

															{/* Standalone containers section */}
															{standaloneContainers.length > 0 && (
																<div className="mt-4 pt-4 border-t border-secondary-200 dark:border-secondary-600">
																	<h4 className="text-sm font-medium text-secondary-600 dark:text-white mb-3">
																		Standalone Containers (
																		{standaloneContainers.length})
																	</h4>
																	<div className="space-y-2">
																		{standaloneContainers.map((container) => (
																			<div
																				key={container.id}
																				className="flex items-center justify-between px-3 py-2 bg-secondary-100 dark:bg-secondary-700/30 rounded-lg"
																			>
																				<div className="flex items-center gap-2">
																					<span
																						className={`w-2 h-2 rounded-full ${
																							container.state === "running"
																								? "bg-green-500"
																								: container.state === "exited"
																									? "bg-red-500"
																									: "bg-yellow-500"
																						}`}
																					/>
																					<Link
																						to={`/docker/containers/${container.id}`}
																						className="text-sm text-primary-600 dark:text-primary-400 hover:text-primary-900 dark:hover:text-primary-300"
																					>
																						{container.name}
																					</Link>
																				</div>
																				<span className="text-xs text-secondary-500 dark:text-white font-mono">
																					{container.image}
																				</span>
																			</div>
																		))}
																	</div>
																</div>
															)}
														</div>
													);
												})()}
											</div>
										)}

										{/* Containers Sub-tab */}
										{dockerSubTab === "containers" && (
											<div className="space-y-2">
												{dockerData.containers?.length === 0 ? (
													<p className="text-secondary-500 dark:text-white text-center py-4">
														No containers found
													</p>
												) : (
													<TableShell>
														<table className="w-full text-sm">
															<thead>
																<tr className="text-left text-xs text-secondary-500 dark:text-white border-b border-secondary-200 dark:border-secondary-600">
																	<th className="pb-2 font-medium">Status</th>
																	<th className="pb-2 font-medium">Name</th>
																	<th className="pb-2 font-medium">Image</th>
																	<th className="pb-2 font-medium">Ports</th>
																	<th className="pb-2 font-medium">Updates</th>
																	<th className="pb-2 font-medium text-right">
																		Uptime
																	</th>
																</tr>
															</thead>
															<tbody className="divide-y divide-secondary-100 dark:divide-secondary-700">
																{dockerData.containers?.map((container) => (
																	<tr
																		key={container.id}
																		className="hover:bg-secondary-50 dark:hover:bg-secondary-700/50"
																	>
																		<td className="py-2">
																			<span
																				className={`inline-flex items-center gap-1.5 px-2 py-0.5 rounded text-xs font-medium ${
																					container.state === "running"
																						? "bg-green-100 dark:bg-green-900/30 text-green-700 dark:text-green-400"
																						: container.state === "exited"
																							? "bg-red-100 dark:bg-red-900/30 text-red-700 dark:text-red-400"
																							: "bg-yellow-100 dark:bg-yellow-900/30 text-yellow-700 dark:text-yellow-400"
																				}`}
																			>
																				<span
																					className={`w-1.5 h-1.5 rounded-full ${
																						container.state === "running"
																							? "bg-green-500"
																							: container.state === "exited"
																								? "bg-red-500"
																								: "bg-yellow-500"
																					}`}
																				/>
																				{container.state}
																			</span>
																		</td>
																		<td className="py-2 font-medium">
																			<Link
																				to={`/docker/containers/${container.id}`}
																				className="text-primary-600 dark:text-primary-400 hover:text-primary-900 dark:hover:text-primary-300"
																			>
																				{container.name}
																			</Link>
																		</td>
																		<td
																			className="py-2 font-mono text-xs text-secondary-600 dark:text-white max-w-[200px] truncate"
																			title={container.image}
																		>
																			{container.image}
																		</td>
																		<td className="py-2 text-xs text-secondary-500 dark:text-white">
																			{container.ports &&
																			Object.keys(container.ports).length >
																				0 ? (
																				<div className="flex flex-wrap gap-1">
																					{Object.entries(container.ports)
																						.slice(0, 3)
																						.map(([portKey, portValue]) => {
																							// portKey is like "80/tcp" (private port), portValue is like "0.0.0.0:8080" (public binding)
																							// Format: "0.0.0.0:8080->80/tcp" or just "80/tcp" if no public port
																							const portStr = portValue
																								? `${portValue}->${portKey}`
																								: portKey;
																							return (
																								<span
																									key={portKey}
																									className="px-1.5 py-0.5 bg-blue-100 dark:bg-blue-900/30 text-blue-700 dark:text-blue-400 rounded text-xs font-mono"
																									title={portStr}
																								>
																									{portStr}
																								</span>
																							);
																						})}
																					{Object.keys(container.ports).length >
																						3 && (
																						<span className="text-secondary-400">
																							+
																							{Object.keys(container.ports)
																								.length - 3}
																						</span>
																					)}
																				</div>
																			) : (
																				<span className="text-secondary-400">
																					-
																				</span>
																			)}
																		</td>
																		<td className="py-2">
																			<UpdateStatusBadge
																				status={container.update_status}
																			/>
																		</td>
																		<td className="py-2 text-xs text-secondary-500 dark:text-white text-right">
																			{container.status || "-"}
																		</td>
																	</tr>
																))}
															</tbody>
														</table>
													</TableShell>
												)}
											</div>
										)}

										{/* Images Sub-tab */}
										{dockerSubTab === "images" && (
											<div className="space-y-2">
												{dockerData.images?.length === 0 ? (
													<p className="text-secondary-500 dark:text-white text-center py-4">
														No images found
													</p>
												) : (
													<TableShell>
														<table className="w-full text-sm">
															<thead>
																<tr className="text-left text-xs text-secondary-500 dark:text-white border-b border-secondary-200 dark:border-secondary-600">
																	<th className="pb-2 font-medium">
																		Repository
																	</th>
																	<th className="pb-2 font-medium">Tag</th>
																	<th className="pb-2 font-medium">ID</th>
																	<th className="pb-2 font-medium">Updates</th>
																	<th className="pb-2 font-medium text-right">
																		Size
																	</th>
																</tr>
															</thead>
															<tbody className="divide-y divide-secondary-100 dark:divide-secondary-700">
																{dockerData.images?.map((image) => (
																	<tr
																		key={image.id}
																		className="hover:bg-secondary-50 dark:hover:bg-secondary-700/50"
																	>
																		<td
																			className="py-2 font-mono max-w-[200px] truncate"
																			title={image.repository}
																		>
																			<Link
																				to={`/docker/images/${image.id}`}
																				className="text-primary-600 dark:text-primary-400 hover:text-primary-900 dark:hover:text-primary-300"
																			>
																				{image.repository || "<none>"}
																			</Link>
																		</td>
																		<td className="py-2">
																			<span
																				className="px-2 py-0.5 bg-purple-100 dark:bg-purple-900/30 text-purple-700 dark:text-purple-400 rounded text-xs font-mono max-w-[12rem] truncate inline-block align-middle"
																				title={image.tag}
																			>
																				{image.tag || "<none>"}
																			</span>
																		</td>
																		<td
																			className="py-2 text-xs font-mono text-secondary-500 dark:text-white"
																			title={image.image_id}
																		>
																			{shortImageId(image.image_id) || "-"}
																		</td>
																		<td className="py-2">
																			<UpdateStatusBadge
																				status={image.update_status}
																				checkedAt={
																					image.update_check?.checked_at
																				}
																				reason={image.update_check?.reason}
																			/>
																		</td>
																		<td className="py-2 text-xs text-secondary-500 dark:text-white text-right">
																			{image.size || "-"}
																		</td>
																	</tr>
																))}
															</tbody>
														</table>
													</TableShell>
												)}
											</div>
										)}

										{/* Volumes Sub-tab */}
										{dockerSubTab === "volumes" && (
											<div className="space-y-2">
												{dockerData.volumes?.length === 0 ? (
													<p className="text-secondary-500 dark:text-white text-center py-4">
														No volumes found
													</p>
												) : (
													<TableShell>
														<table className="w-full text-sm">
															<thead>
																<tr className="text-left text-xs text-secondary-500 dark:text-white border-b border-secondary-200 dark:border-secondary-600">
																	<th className="pb-2 font-medium">Name</th>
																	<th className="pb-2 font-medium">Driver</th>
																	<th className="pb-2 font-medium">
																		Mount Point
																	</th>
																</tr>
															</thead>
															<tbody className="divide-y divide-secondary-100 dark:divide-secondary-700">
																{dockerData.volumes?.map((volume) => (
																	<tr
																		key={volume.name}
																		className="hover:bg-secondary-50 dark:hover:bg-secondary-700/50"
																	>
																		<td
																			className="py-2 font-mono max-w-[200px] truncate"
																			title={volume.name}
																		>
																			<Link
																				to={`/docker/volumes/${volume.id}`}
																				className="text-primary-600 dark:text-primary-400 hover:text-primary-900 dark:hover:text-primary-300"
																			>
																				{volume.name}
																			</Link>
																		</td>
																		<td className="py-2">
																			<span className="px-2 py-0.5 bg-secondary-100 dark:bg-secondary-600 text-secondary-700 dark:text-white rounded text-xs">
																				{volume.driver || "local"}
																			</span>
																		</td>
																		<td
																			className="py-2 text-xs font-mono text-secondary-500 dark:text-white max-w-[300px] truncate"
																			title={volume.mountpoint}
																		>
																			{volume.mountpoint || "-"}
																		</td>
																	</tr>
																))}
															</tbody>
														</table>
													</TableShell>
												)}
											</div>
										)}

										{/* Networks Sub-tab */}
										{dockerSubTab === "networks" && (
											<div className="space-y-2">
												{dockerData.networks?.length === 0 ? (
													<p className="text-secondary-500 dark:text-white text-center py-4">
														No networks found
													</p>
												) : (
													<TableShell>
														<table className="w-full text-sm">
															<thead>
																<tr className="text-left text-xs text-secondary-500 dark:text-white border-b border-secondary-200 dark:border-secondary-600">
																	<th className="pb-2 font-medium">Name</th>
																	<th className="pb-2 font-medium">Driver</th>
																	<th className="pb-2 font-medium">Scope</th>
																	<th className="pb-2 font-medium">Subnet</th>
																</tr>
															</thead>
															<tbody className="divide-y divide-secondary-100 dark:divide-secondary-700">
																{dockerData.networks?.map((network) => (
																	<tr
																		key={network.id || network.name}
																		className="hover:bg-secondary-50 dark:hover:bg-secondary-700/50"
																	>
																		<td
																			className="py-2 font-mono max-w-[200px] truncate"
																			title={network.name}
																		>
																			<Link
																				to={`/docker/networks/${network.id || network.name}`}
																				className="text-primary-600 dark:text-primary-400 hover:text-primary-900 dark:hover:text-primary-300"
																			>
																				{network.name}
																			</Link>
																		</td>
																		<td className="py-2">
																			<span className="px-2 py-0.5 bg-secondary-100 dark:bg-secondary-600 text-secondary-700 dark:text-white rounded text-xs">
																				{network.driver || "bridge"}
																			</span>
																		</td>
																		<td className="py-2 text-xs text-secondary-500 dark:text-white">
																			{network.scope || "-"}
																		</td>
																		<td className="py-2 text-xs font-mono text-secondary-500 dark:text-white">
																			{network.ipam?.config?.[0]?.subnet || "-"}
																		</td>
																	</tr>
																))}
															</tbody>
														</table>
													</TableShell>
												)}
											</div>
										)}
									</>
								)}
							</div>
						)}

						{/* Patching Tab */}
						{activeTab === "patching" && (
							<div className="space-y-4">
								{canManagePatching() && (
									<HostPatchActions
										host={host}
										hostId={hostId}
										connected={Boolean(wsStatus?.connected)}
										onPatchAll={() => setShowPatchConfirmModal(true)}
										onPatchSuccess={handlePatchWizardSuccess}
									/>
								)}
								<div className="flex flex-wrap items-center gap-3 mb-4">
									<span className="text-sm text-secondary-600 dark:text-secondary-400">
										Status:
									</span>
									<select
										value={patchingRunsStatusFilter}
										onChange={(e) => {
											setPatchingRunsStatusFilter(e.target.value);
											setPatchingRunsPage(1);
										}}
										className="rounded-md border border-secondary-300 dark:border-secondary-600 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white text-sm px-3 py-2"
									>
										<option value="">All</option>
										<option value="scheduled">Scheduled</option>
										<option value="queued">Queued</option>
										<option value="running">Running</option>
										<option value="completed">Completed</option>
										<option value="failed">Failed</option>
										<option value="cancelled">Cancelled</option>
										<option value="timed_out">Timed out</option>
										<option value="agent_disconnected">
											Agent disconnected
										</option>
										<option value="declined">Declined</option>
									</select>
								</div>
								<LoadError query={runsQuery} what="the patch runs" />
								{!failedToLoad(runsQuery) &&
									(patchingRunsData?.runs?.length === 0 ||
										!patchingRunsData?.runs) && (
										<div className="text-center py-8">
											<Package className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
											<p className="text-secondary-500 dark:text-white">
												No patch runs for this host yet
											</p>
										</div>
									)}
								{(patchingRunsData?.runs?.length ?? 0) > 0 && (
									<div className="card overflow-hidden">
										<TableShell>
											<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
												<thead className="bg-secondary-50 dark:bg-secondary-700">
													<tr>
														<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
															Type
														</th>
														<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
															<button
																type="button"
																onClick={() => {
																	setPatchingRunsSortField("status");
																	setPatchingRunsSortDir((d) =>
																		d === "asc" ? "desc" : "asc",
																	);
																}}
																className="th-sort"
															>
																Status
																{patchingRunsSortField === "status" ? (
																	patchingRunsSortDir === "asc" ? (
																		<ArrowUp className="h-4 w-4" />
																	) : (
																		<ArrowDown className="h-4 w-4" />
																	)
																) : (
																	<ArrowUpDown className="h-4 w-4" />
																)}
															</button>
														</th>
														<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
															<button
																type="button"
																onClick={() => {
																	setPatchingRunsSortField("started_at");
																	setPatchingRunsSortDir((d) =>
																		d === "asc" ? "desc" : "asc",
																	);
																}}
																className="th-sort"
															>
																Started
																{patchingRunsSortField === "started_at" ? (
																	patchingRunsSortDir === "asc" ? (
																		<ArrowUp className="h-4 w-4" />
																	) : (
																		<ArrowDown className="h-4 w-4" />
																	)
																) : (
																	<ArrowUpDown className="h-4 w-4" />
																)}
															</button>
														</th>
														<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
															<button
																type="button"
																onClick={() => {
																	setPatchingRunsSortField("completed_at");
																	setPatchingRunsSortDir((d) =>
																		d === "asc" ? "desc" : "asc",
																	);
																}}
																className="th-sort"
															>
																Completed
																{patchingRunsSortField === "completed_at" ? (
																	patchingRunsSortDir === "asc" ? (
																		<ArrowUp className="h-4 w-4" />
																	) : (
																		<ArrowDown className="h-4 w-4" />
																	)
																) : (
																	<ArrowUpDown className="h-4 w-4" />
																)}
															</button>
														</th>
														<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
															Actions
														</th>
													</tr>
												</thead>
												<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
													{(patchingRunsData?.runs || []).map((run) => (
														<React.Fragment key={run.id}>
															<tr className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors">
																<td className="px-4 py-2 text-sm text-secondary-900 dark:text-white">
																	<PackageListDisplay run={run} />
																</td>
																<td className="px-4 py-2">
																	<PatchRunStatusBadge run={run} />
																</td>
																<td className="px-4 py-2 text-sm text-secondary-600 dark:text-secondary-400">
																	{run.started_at
																		? formatDate(run.started_at)
																		: run.created_at
																			? formatDate(run.created_at)
																			: " -"}
																</td>
																<td className="px-4 py-2 text-sm text-secondary-600 dark:text-secondary-400">
																	{run.completed_at
																		? formatDate(run.completed_at)
																		: " -"}
																</td>
																<td className="px-4 py-2">
																	<button
																		type="button"
																		onClick={() =>
																			setPatchingExpandedRunId((prev) =>
																				prev === run.id ? null : run.id,
																			)
																		}
																		className="text-primary-600 dark:text-primary-400 hover:underline text-sm"
																	>
																		{patchingExpandedRunId === run.id
																			? "Hide output"
																			: "View output"}
																	</button>
																</td>
															</tr>
															{patchingExpandedRunId === run.id && (
																<tr>
																	<td
																		colSpan={5}
																		className="px-4 py-0 bg-secondary-50 dark:bg-secondary-900"
																	>
																		<PatchingRunOutput runId={run.id} />
																	</td>
																</tr>
															)}
														</React.Fragment>
													))}
												</tbody>
											</table>
										</TableShell>
										{(patchingRunsData?.pagination?.total ?? 0) > 0 && (
											<div className="flex items-center justify-between px-6 py-3 bg-white dark:bg-secondary-800 border-t border-secondary-200 dark:border-secondary-600">
												<div className="flex items-center gap-4">
													<div className="flex items-center gap-2">
														<span className="text-sm text-secondary-700 dark:text-white">
															Rows per page:
														</span>
														<select
															value={patchingRunsPageSize}
															onChange={(e) => {
																setPatchingRunsPageSize(Number(e.target.value));
																setPatchingRunsPage(1);
															}}
															className="text-sm border border-secondary-300 dark:border-secondary-600 rounded px-2 py-1 bg-white dark:bg-secondary-700 text-secondary-900 dark:text-white"
														>
															<option value={25}>25</option>
															<option value={50}>50</option>
															<option value={100}>100</option>
														</select>
													</div>
													<span className="text-sm text-secondary-700 dark:text-white">
														{Math.min(
															(patchingRunsPage - 1) * patchingRunsPageSize + 1,
															patchingRunsData?.pagination?.total ?? 0,
														)}
														–
														{Math.min(
															patchingRunsPage * patchingRunsPageSize,
															patchingRunsData?.pagination?.total ?? 0,
														)}{" "}
														of {patchingRunsData?.pagination?.total ?? 0}
													</span>
												</div>
												<div className="flex items-center gap-2">
													<button
														type="button"
														onClick={() =>
															setPatchingRunsPage((p) => Math.max(1, p - 1))
														}
														disabled={patchingRunsPage <= 1}
														className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-600 disabled:opacity-50 disabled:cursor-not-allowed"
													>
														<ChevronLeft className="h-4 w-4" />
													</button>
													<span className="text-sm text-secondary-700 dark:text-white">
														Page {patchingRunsPage} of{" "}
														{patchingRunsData?.pagination?.pages || 1}
													</span>
													<button
														type="button"
														onClick={() =>
															setPatchingRunsPage((p) =>
																Math.min(
																	patchingRunsData?.pagination?.pages || 1,
																	p + 1,
																),
															)
														}
														disabled={
															patchingRunsPage >=
															(patchingRunsData?.pagination?.pages || 1)
														}
														className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-600 disabled:opacity-50 disabled:cursor-not-allowed"
													>
														<ChevronRight className="h-4 w-4" />
													</button>
												</div>
											</div>
										)}
									</div>
								)}
							</div>
						)}

						{activeTab === "patching" && (
							<div className="mt-6 flex flex-col gap-4">
								<p className="text-sm text-secondary-600 dark:text-secondary-300">
									Reboots of this host, with their status, who asked for them
									and any error, are listed in{" "}
									<Link
										to="?tab=activity&type=reboot"
										className="text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 underline"
									>
										Agent Activity
									</Link>
									.
								</p>
							</div>
						)}

						{/* Compliance - same card styling as Agent queue tab */}
						{activeTab === "compliance" && (
							<div className="space-y-6">
								<div className="flex items-center justify-between">
									<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
										Security Compliance
									</h3>
								</div>

								{complianceLastScan?.status === "failed" && (
									<div className="bg-warning-50 dark:bg-warning-900/20 border border-warning-200 dark:border-warning-700 rounded-md p-4">
										<div className="flex">
											<AlertTriangle className="h-5 w-5 flex-shrink-0 text-warning-600 dark:text-warning-400" />
											<div className="ml-3">
												<h3 className="text-sm font-medium text-warning-800 dark:text-warning-200">
													Last scan did not complete
												</h3>
												<p className="text-sm text-warning-700 dark:text-warning-300 mt-1">
													{complianceLastScan.error_message || "Scan failed"}
												</p>
											</div>
										</div>
									</div>
								)}

								{loadState(complianceLatestQuery) !== "forbidden" && (
									<LoadError
										query={complianceLatestQuery}
										what="the latest scan"
									/>
								)}
								{complianceLatest && (
									<div className={statPillGridClass(4)}>
										<StatPill
											icon={CheckCircle2}
											iconClass="text-green-600 dark:text-green-400"
											label="Passed"
											value={complianceLatest.passed ?? " -"}
											to="/compliance"
											state={{
												complianceTab: "scan-results",
												scanResultsFilters: {
													status: "pass",
													host_id: hostId,
													profile_type:
														complianceLatest.compliance_profiles?.type || "",
												},
											}}
											title="View passing rules for this host"
										/>
										<StatPill
											icon={AlertCircle}
											iconClass="text-red-600 dark:text-red-400"
											label="Failed"
											value={complianceLatest.failed ?? " -"}
											to="/compliance"
											state={{
												complianceTab: "scan-results",
												scanResultsFilters: {
													status: "fail",
													host_id: hostId,
													profile_type:
														complianceLatest.compliance_profiles?.type || "",
												},
											}}
											title="View failing rules for this host"
										/>
										<StatPill
											icon={MinusCircle}
											iconClass="text-secondary-600 dark:text-white"
											label="Skipped"
											value={
												(complianceLatest.skipped ?? 0) +
													(complianceLatest.not_applicable ?? 0) || " -"
											}
											to="/compliance"
											state={{
												complianceTab: "scan-results",
												scanResultsFilters: {
													status: "skipped",
													host_id: hostId,
													profile_type:
														complianceLatest.compliance_profiles?.type || "",
												},
											}}
											title="View skipped/N/A rules for this host"
										/>
										<StatPill
											icon={Calendar}
											iconClass="text-primary-600 dark:text-primary-400"
											label="Last Scan"
											short="Scan"
											value={
												complianceLatest.completed_at
													? compactScanTime(complianceLatest.completed_at)[1]
													: "-"
											}
											title={
												complianceLatest.completed_at
													? formatDate(complianceLatest.completed_at)
													: "Last Scan"
											}
										/>
									</div>
								)}

								{windowsNotice && (
									<p className="text-sm text-secondary-700 dark:text-secondary-200">
										{windowsNotice}
									</p>
								)}

								{/* Compliance scanner card - consistent layout: details left, actions right */}
								{integrationsData?.data?.integrations?.compliance && (
									<div className="card p-4">
										<div className="flex flex-wrap items-center gap-x-4 gap-y-3">
											<div className="flex items-center gap-2 min-w-0 mr-auto">
												<Shield className="h-5 w-5 text-primary-600 dark:text-primary-400 flex-shrink-0" />
												<span className="text-sm font-medium text-secondary-900 dark:text-white whitespace-nowrap">
													Compliance scanner
												</span>
												{(() => {
													const isJobActive =
														complianceInstallJob?.status === "active" ||
														complianceInstallJob?.status === "waiting";
													const scannerStatus =
														complianceSetupStatus?.status?.status;
													let label, colorClass;
													if (
														scannerStatus === "ready" ||
														scannerStatus === "partial"
													) {
														label = "Ready";
														colorClass =
															"bg-green-100 text-green-800 dark:bg-green-900/30 dark:text-green-300";
													} else if (
														scannerStatus === "installing" ||
														isJobActive
													) {
														label = "Installing…";
														colorClass =
															"bg-blue-100 text-blue-800 dark:bg-blue-900/30 dark:text-blue-300";
													} else if (isWindowsHost) {
														label = setupFailed
															? "Unknown"
															: scannerStatus
																? "Not available"
																: "Not reported yet";
														colorClass =
															"bg-secondary-100 text-secondary-700 dark:bg-secondary-600 dark:text-secondary-200";
													} else if (scannerStatus === "error") {
														label = "Error";
														colorClass =
															"bg-red-100 text-red-800 dark:bg-red-900/30 dark:text-red-300";
													} else {
														label = setupFailed ? "Unknown" : "Not installed";
														colorClass =
															"bg-secondary-100 text-secondary-700 dark:bg-secondary-600 dark:text-secondary-200";
													}
													return (
														<span
															className={`px-2 py-0.5 rounded text-xs font-medium ${colorClass}`}
														>
															{label}
														</span>
													);
												})()}
												{complianceSetupStatus?.source === "cached" && (
													<span className="text-xs text-secondary-500 dark:text-white italic">
														(cached)
													</span>
												)}
											</div>
											<div className="flex flex-wrap items-center justify-end gap-2 ml-auto">
												<button
													type="button"
													onClick={() => {
														adminHostsAPI
															.requestComplianceStatus(hostId)
															.then(() => {
																refetchComplianceStatus();
																safeSetTimeout(
																	() => refetchComplianceStatus(),
																	2000,
																);
																safeSetTimeout(
																	() => refetchComplianceStatus(),
																	5000,
																);
															})
															.catch(() => {});
													}}
													className="btn-outline inline-flex items-center gap-2 text-sm"
													title="Ask agent to report current scanner status"
												>
													<RefreshCw className="h-4 w-4" />
													Refresh status
												</button>
												{/* "partial" means some scanner failed to install, which is
												    precisely when this button is needed. Excluding it here left
												    any host with Docker permanently stuck: OpenSCAP missing plus
												    Docker Bench ready resolves to "partial", and the only way to
												    install OpenSCAP was hidden by that same status. */}
												{canManageCompliance() &&
													complianceSetupStatus?.status?.status !== "ready" &&
													wsStatus?.connected &&
													(!isWindowsHost ||
														complianceInstallJob?.status === "active" ||
														complianceInstallJob?.status === "waiting") &&
													(complianceInstallJob?.status !== "active" &&
													complianceInstallJob?.status !== "waiting" ? (
														<button
															type="button"
															onClick={() =>
																installComplianceScannerMutation.mutate()
															}
															disabled={
																installComplianceScannerMutation.isPending
															}
															className={`${
																complianceSetupStatus?.status?.status ===
																"partial"
																	? "btn-outline"
																	: "btn-primary"
															} inline-flex items-center gap-2 text-sm whitespace-nowrap`}
														>
															{installComplianceScannerMutation.isPending
																? "Starting…"
																: complianceSetupStatus?.status?.status ===
																		"partial"
																	? "Retry install"
																	: "Install scanner"}
														</button>
													) : (
														<button
															type="button"
															onClick={() => {
																complianceAPI
																	.cancelInstallScanner(hostId)
																	.then(() => {
																		setComplianceInstallJob(null);
																		refetchComplianceStatus();
																	})
																	.catch(() => {});
															}}
															className="btn-outline inline-flex items-center gap-2 text-sm"
														>
															Cancel
														</button>
													))}
												<Link
													to={`/compliance/hosts/${hostId}`}
													className="btn-outline inline-flex items-center gap-2 text-sm"
												>
													<ExternalLink className="h-4 w-4" />
													View Full Details
												</Link>
												{canManageCompliance() && (
													<div className="flex w-full sm:w-auto items-center gap-2 min-w-0">
														<label
															htmlFor="compliance-profile-select"
															className="text-sm text-secondary-500 dark:text-white whitespace-nowrap shrink-0"
														>
															Profile:
														</label>
														<select
															id="compliance-profile-select"
															value={complianceProfileId}
															onChange={(e) =>
																setComplianceProfileId(e.target.value)
															}
															className="input py-1.5 text-sm min-w-0 w-full sm:w-auto sm:max-w-[20rem] truncate"
															title={
																selectedComplianceProfileName ||
																"Select profile for next scan"
															}
														>
															<option value="all">All Profiles</option>
															{complianceProfiles.map((p) => (
																<option
																	key={p.xccdf_id || p.id}
																	value={p.xccdf_id || p.id}
																>
																	{p.name}
																	{p.type === "docker-bench"
																		? " (Docker Bench)"
																		: ""}
																</option>
															))}
														</select>
														<button
															type="button"
															onClick={() => {
																const profiles = complianceProfiles;
																const profile =
																	profiles.find(
																		(p) =>
																			(p.xccdf_id || p.id) ===
																			complianceProfileId,
																	) ||
																	(complianceProfileId === "all"
																		? null
																		: profiles[0]);
																triggerComplianceScanMutation.mutate({
																	profileType:
																		complianceProfileId === "all"
																			? "all"
																			: (profile?.type ?? "openscap"),
																	profileId:
																		complianceProfileId === "all"
																			? null
																			: complianceProfileId,
																});
															}}
															disabled={
																!effectiveHostId ||
																triggerComplianceScanMutation.isPending ||
																(complianceSetupStatus?.status?.status !==
																	"ready" &&
																	complianceSetupStatus?.status?.status !==
																		"partial")
															}
															className="btn-primary inline-flex items-center gap-2 text-sm whitespace-nowrap flex-shrink-0"
															title={
																complianceSetupStatus?.status?.status !==
																	"ready" &&
																complianceSetupStatus?.status?.status !==
																	"partial"
																	? setupFailed
																		? "The scanner status could not be loaded"
																		: isWindowsHost
																			? "No compliance scanner is available on this host"
																			: "Install scanner first"
																	: wsStatus?.connected
																		? "Start compliance scan on this host"
																		: "Queue scan to run when agent is back online (max 1 per host)"
															}
														>
															<Play className="h-4 w-4" />
															{triggerComplianceScanMutation.isPending
																? "Starting…"
																: wsStatus?.connected
																	? "Run scan now"
																	: "Queue scan for when agent is online"}
														</button>
													</div>
												)}
											</div>
										</div>
										{(() => {
											const info = complianceSetupStatus?.status?.scanner_info;
											const hostSSG = info?.ssg_version || "";
											const serverSSG = serverSSGInfo?.version || "";
											const usesSSG =
												!info?.mscp_version &&
												!!(hostSSG || info?.content_package);
											const ssgBehind =
												usesSSG &&
												complianceSetupStatus?.status?.enabled !== false &&
												!!info?.openscap_version &&
												ssgContentBehind(hostSSG, serverSSG);
											const details = [
												info?.mscp_version && {
													label: "mSCP content",
													value: info.mscp_version,
												},
												info?.windows_baseline_os && {
													label: "Checked as",
													value: info.windows_baseline_os,
												},
												info?.windows_baseline_version && {
													label: "Baseline rules",
													value: info.windows_baseline_version,
												},
												info?.openscap_version && {
													label: "OpenSCAP",
													value: info.openscap_version,
												},
												usesSSG && {
													label: "SSG content on this host",
													value: info.content_package?.endsWith("(server)")
														? `${hostSSG} (synced from PatchMon)`
														: info.content_package || hostSSG,
												},
												ssgBehind && {
													label: "SSG bundled on server",
													value: serverSSG,
												},
												info?.content_file && {
													label: "Content file in use",
													value: info.content_file,
													breakAll: true,
												},
											].filter(Boolean);
											const warnings = [
												ssgBehind &&
													`This host has SSG ${hostSSG || "content of unknown version"}; the server bundles ${serverSSG}. The server offers the newer content when the agent reconnects and at its daily SSG check.`,
												info?.ssg_needs_upgrade &&
													(info.ssg_upgrade_message ||
														"SSG upgrade recommended"),
												(info?.content_mismatch || info?.mismatch_warning) &&
													(info.mismatch_warning || "Content mismatch with OS"),
											].filter(Boolean);
											return (
												<>
													{details.length > 0 ? (
														<dl className="mt-4 grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-3 gap-x-6 gap-y-3 text-sm">
															{details.map((d) => (
																<div key={d.label} className="min-w-0">
																	<dt className="text-xs font-medium text-secondary-500 dark:text-white">
																		{d.label}
																	</dt>
																	<dd
																		className={`mt-0.5 font-mono text-secondary-900 dark:text-white ${
																			d.breakAll ? "break-all" : "break-words"
																		}`}
																	>
																		{d.value}
																	</dd>
																</div>
															))}
														</dl>
													) : (
														!isWindowsHost && (
															<p className="text-xs text-secondary-500 dark:text-white mt-3">
																No version or path data yet. Use Refresh status
																or Install scanner.
															</p>
														)
													)}
													{warnings.length > 0 && (
														<div className="mt-4 flex items-start gap-2 rounded-lg border border-warning-300 dark:border-warning-600 bg-warning-50 dark:bg-warning-900/20 p-3">
															<AlertTriangle className="h-4 w-4 mt-0.5 flex-shrink-0 text-warning-600 dark:text-warning-400" />
															<div className="space-y-1 text-sm text-warning-800 dark:text-warning-200">
																{warnings.map((w) => (
																	<p key={w}>{w}</p>
																))}
															</div>
														</div>
													)}
												</>
											);
										})()}
										{(complianceSetupStatus?.status?.scanner_info
											?.docker_bench_available ||
											complianceSetupStatus?.status?.scanner_info
												?.oscap_docker_available) && (
											<p className="text-xs text-secondary-500 dark:text-white mt-2">
												{[
													complianceSetupStatus.status.scanner_info
														.docker_bench_available && "Docker Bench",
													complianceSetupStatus.status.scanner_info
														.oscap_docker_available && "oscap-docker",
												]
													.filter(Boolean)
													.join(", ")}{" "}
												available
											</p>
										)}
										{complianceScanFeedback && (
											<div
												className={`mt-3 px-3 py-2 rounded-lg text-sm ${
													complianceScanFeedback.isError
														? "bg-red-50 dark:bg-red-900/30 text-red-700 dark:text-red-300 border border-red-200 dark:border-red-700"
														: "bg-green-50 dark:bg-green-900/30 text-green-700 dark:text-green-300 border border-green-200 dark:border-green-700"
												}`}
											>
												{complianceScanFeedback.text}
											</div>
										)}
										{(complianceInstallJob?.status === "active" ||
											complianceInstallJob?.status === "waiting") && (
											<div className="mt-3 pt-3 border-t border-secondary-200 dark:border-secondary-600">
												<div className="w-full bg-secondary-200 dark:bg-secondary-700 rounded-full h-2">
													<div
														className="bg-primary-600 dark:bg-primary-500 h-2 rounded-full transition-all duration-300"
														style={{
															width: `${complianceInstallJob.progress ?? 0}%`,
														}}
													/>
												</div>
												<p className="text-xs font-medium text-secondary-600 dark:text-white mt-2 mb-1.5">
													Installation progress
												</p>
												{(() => {
													const events =
														complianceInstallJob.install_events || [];
													const steps = INSTALL_CHECKLIST_STEPS.map(
														({ id, label }) => {
															const evt = events
																.filter((e) => e.step === id)
																.pop();
															const stepStatus = evt?.status || "pending";
															return {
																id,
																label,
																status: stepStatus,
																message:
																	evt?.message ??
																	(stepStatus === "pending"
																		? "Waiting…"
																		: null),
															};
														},
													);
													return (
														<ul className="space-y-1.5">
															{steps.map((step) => (
																<li
																	key={step.id}
																	className="flex items-center gap-2 text-xs"
																>
																	{step.status === "done" && (
																		<CheckCircle2 className="h-3.5 w-3.5 text-green-400 flex-shrink-0" />
																	)}
																	{step.status === "in_progress" && (
																		<Loader2 className="h-3.5 w-3.5 text-blue-400 animate-spin flex-shrink-0" />
																	)}
																	{step.status === "failed" && (
																		<X className="h-3.5 w-3.5 text-red-400 flex-shrink-0" />
																	)}
																	{step.status === "skipped" && (
																		<SkipForward className="h-3.5 w-3.5 text-secondary-400 flex-shrink-0" />
																	)}
																	{step.status === "pending" && (
																		<div className="h-3.5 w-3.5 rounded-full border-2 border-secondary-400 dark:border-secondary-500 flex-shrink-0" />
																	)}
																	<span
																		className={
																			step.status === "done"
																				? "text-green-600 dark:text-green-400"
																				: step.status === "in_progress"
																					? "text-blue-600 dark:text-blue-400"
																					: step.status === "failed"
																						? "text-red-600 dark:text-red-400"
																						: step.status === "skipped"
																							? "text-secondary-500"
																							: "text-secondary-500"
																		}
																	>
																		{step.label}
																		{step.message &&
																			step.status !== "pending" &&
																			` - ${step.message}`}
																		{step.status === "pending" &&
																			` - ${step.message}`}
																	</span>
																</li>
															))}
														</ul>
													);
												})()}
											</div>
										)}
										{complianceInstallJob?.status === "completed" && (
											<p className="text-xs text-green-600 dark:text-green-400 mt-2">
												Install completed. Refreshing status…
											</p>
										)}
										{complianceInstallJob?.status === "failed" && (
											<p className="text-xs text-red-600 dark:text-red-400 mt-2">
												{complianceInstallJob.error || "Install failed."}
											</p>
										)}
									</div>
								)}

								{/* Empty state when compliance not enabled or no scans yet */}
								{!integrationsData?.data?.integrations?.compliance && (
									<div className="card p-4">
										<p className="text-sm text-secondary-500 dark:text-white mb-2">
											Compliance is not enabled for this host. Turn it on in the
											host's policy in Policies.
										</p>
										{installedComplianceTools.length > 0 && (
											<div className="mb-3 flex items-start gap-2 rounded-lg border border-warning-300 dark:border-warning-600 bg-warning-50 dark:bg-warning-900/20 p-3">
												<AlertTriangle className="h-4 w-4 mt-0.5 flex-shrink-0 text-warning-600 dark:text-warning-400" />
												<p className="text-xs text-warning-800 dark:text-warning-200">
													{compliance_tools_retained_text(
														installedComplianceTools,
													)}
												</p>
											</div>
										)}
										<Link
											to={`/compliance/hosts/${hostId}`}
											className="btn-primary inline-flex items-center gap-2"
										>
											<Shield className="h-4 w-4" />
											View Full Compliance Details
											<ExternalLink className="h-3.5 w-3.5" />
										</Link>
									</div>
								)}
							</div>
						)}

						{/* Reporting */}
						{activeTab === "reporting" && (
							<div className="space-y-4">
								<div className="bg-secondary-50 dark:bg-secondary-700 rounded-lg p-4 border border-secondary-200 dark:border-secondary-600">
									<div className="flex items-center gap-3 mb-3">
										<AlertTriangle className="h-5 w-5 text-primary-600 dark:text-primary-400" />
										<h4 className="text-sm font-medium text-secondary-900 dark:text-white">
											Host Agent Down Alerts
										</h4>
									</div>
									<p className="text-xs text-secondary-600 dark:text-white mb-4">
										Control whether this host triggers alert entries when it
										goes offline. When disabled, no alerts will be created for
										this host even if the global setting is enabled.
									</p>

									{/* Settings and Buttons - Side by Side */}
									<div className="grid grid-cols-1 md:grid-cols-2 gap-4 mb-4">
										{/* Current Setting */}
										<div>
											<label className="text-xs font-medium text-secondary-500 dark:text-white mb-2 block">
												Current Setting
											</label>
											<div className="text-sm text-secondary-900 dark:text-white">
												{host?.host_down_alerts_enabled === null ? (
													<span className="inline-flex items-center px-2 py-1 rounded bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200">
														Inherit from global settings
													</span>
												) : host?.host_down_alerts_enabled === true ? (
													<span className="inline-flex items-center px-2 py-1 rounded bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200">
														Enabled
													</span>
												) : (
													<span className="inline-flex items-center px-2 py-1 rounded bg-gray-100 text-gray-800 dark:bg-gray-700 dark:text-gray-200">
														Disabled
													</span>
												)}
											</div>
										</div>

										{/* Global Setting Reference */}
										{hostDownAlertConfig && (
											<div>
												<label className="text-xs font-medium text-secondary-500 dark:text-white mb-2 block">
													Global Setting
												</label>
												<div className="text-sm text-secondary-600 dark:text-white">
													{settings?.alerts_enabled === false ? (
														<span className="inline-flex items-center px-2 py-1 rounded bg-gray-100 text-gray-800 dark:bg-gray-700 dark:text-gray-200">
															Disabled (Master Switch Off)
														</span>
													) : hostDownAlertConfig.is_enabled ? (
														<span className="inline-flex items-center px-2 py-1 rounded bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200">
															Enabled
														</span>
													) : (
														<span className="inline-flex items-center px-2 py-1 rounded bg-gray-100 text-gray-800 dark:bg-gray-700 dark:text-gray-200">
															Disabled
														</span>
													)}
													{host?.host_down_alerts_enabled === null &&
														settings?.alerts_enabled !== false && (
															<span className="ml-2 text-xs text-secondary-500 dark:text-white">
																(currently inherited)
															</span>
														)}
												</div>
											</div>
										)}
									</div>

									{/* Action Buttons */}
									{canManageHosts() && (
										<div className="flex flex-wrap gap-2">
											<button
												type="button"
												onClick={() => {
													if (host?.host_down_alerts_enabled !== null) {
														toggleHostDownAlertsMutation.mutate(null);
													}
												}}
												aria-pressed={host?.host_down_alerts_enabled === null}
												disabled={toggleHostDownAlertsMutation.isPending}
												className={`px-3 py-1.5 ${
													host?.host_down_alerts_enabled === null
														? "btn-primary cursor-default"
														: "btn-outline"
												} disabled:opacity-50 disabled:cursor-not-allowed`}
											>
												Inherit
											</button>
											<button
												type="button"
												onClick={() => {
													if (host?.host_down_alerts_enabled !== true) {
														toggleHostDownAlertsMutation.mutate(true);
													}
												}}
												aria-pressed={host?.host_down_alerts_enabled === true}
												disabled={toggleHostDownAlertsMutation.isPending}
												className={`px-3 py-1.5 ${
													host?.host_down_alerts_enabled === true
														? "btn-success cursor-default"
														: "btn-outline"
												} disabled:opacity-50 disabled:cursor-not-allowed`}
											>
												Enable
											</button>
											<button
												type="button"
												onClick={() => {
													if (host?.host_down_alerts_enabled !== false) {
														toggleHostDownAlertsMutation.mutate(false);
													}
												}}
												aria-pressed={host?.host_down_alerts_enabled === false}
												disabled={toggleHostDownAlertsMutation.isPending}
												className={`px-3 py-1.5 ${
													host?.host_down_alerts_enabled === false
														? "btn-danger cursor-default"
														: "btn-outline"
												} disabled:opacity-50 disabled:cursor-not-allowed`}
											>
												Disable
											</button>
										</div>
									)}

									{/* Success/Error Message */}
									{updateMessage.text && (
										<div
											className={`mt-3 text-sm ${
												updateMessage.text.includes("successfully")
													? "text-green-600 dark:text-green-400"
													: "text-red-600 dark:text-red-400"
											}`}
										>
											{updateMessage.text}
										</div>
									)}
								</div>
							</div>
						)}
					</div>
				</div>
			</div>

			{/* Credentials Modal */}
			{showCredentialsModal && (
				<CredentialsModal
					host={host}
					isOpen={showCredentialsModal}
					onClose={() => setShowCredentialsModal(false)}
					plaintextApiKey={plaintextApiKey}
				/>
			)}

			{/* Delete Confirmation Modal */}
			{showDeleteModal && (
				<DeleteConfirmationModal
					host={host}
					isOpen={showDeleteModal}
					onClose={() => setShowDeleteModal(false)}
					onConfirm={handleDeleteHost}
					isLoading={deleteHostMutation.isPending}
				/>
			)}

			{/* Patch wizard (flow 1: Patch all on this host) */}
			{showPatchConfirmModal && (
				<PatchWizard
					isOpen={showPatchConfirmModal}
					onClose={() => setShowPatchConfirmModal(false)}
					mode="trigger"
					patchType="patch_all"
					lockHosts
					presetHosts={[
						{
							id: hostId,
							friendly_name: host?.friendly_name,
							hostname: host?.hostname,
							os_type: host?.os_type || host?.expected_platform,
						},
					]}
					onSuccess={handlePatchWizardSuccess}
				/>
			)}

			<RebootHostsModal
				isOpen={showRebootModal}
				onClose={() => setShowRebootModal(false)}
				hosts={[rebootHostRecord({ ...host, id: hostId })]}
				canReboot={canReboot}
				connected={wsStatus ? Boolean(wsStatus.connected) : undefined}
			/>

			<ApplyPendingModal
				isOpen={
					showApplyConfigModal && !!integrationsData?.pending_config_exists
				}
				onClose={() => setShowApplyConfigModal(false)}
				hostName={host?.friendly_name || host?.hostname}
				pendingConfig={integrationsData?.pending_config}
				connected={Boolean(wsStatus?.connected)}
				queued={applyState.queued}
				isApplying={applyPendingConfigMutation.isPending}
				onApply={() =>
					applyPendingConfigMutation.mutate(undefined, {
						onSuccess: () => setShowApplyConfigModal(false),
					})
				}
			/>

			{/* Auto-Update Confirmation Dialog */}
			{autoUpdateDialog && (
				<ModalPortal>
					<div className="fixed inset-0 bg-black/50 flex items-center justify-center z-[120]">
						<div
							ref={autoUpdateDialogRef}
							role="dialog"
							aria-modal="true"
							aria-labelledby="host-auto-update-dialog-title"
							className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-md w-full mx-4 overflow-hidden"
						>
							<div className="p-6">
								<div className="flex items-start gap-4">
									<div className="flex-shrink-0 w-10 h-10 rounded-full bg-amber-100 dark:bg-amber-900/30 flex items-center justify-center">
										<AlertTriangle className="h-5 w-5 text-amber-600 dark:text-amber-400" />
									</div>
									<div className="flex-1">
										<h3
											id="host-auto-update-dialog-title"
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
											<strong>{host?.friendly_name || host?.hostname}</strong>{" "}
											won't take effect until global auto-updates are enabled.
										</p>
									</div>
								</div>
							</div>
							<div className="bg-secondary-50 dark:bg-secondary-700/50 px-6 py-4 flex flex-col sm:flex-row gap-3 sm:justify-end">
								<button
									type="button"
									onClick={() => setAutoUpdateDialog(false)}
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

// Components moved to separate files in ./hostdetail/

export default HostDetail;

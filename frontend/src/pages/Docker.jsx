import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	AlertTriangle,
	ArrowDown,
	ArrowUp,
	ArrowUpDown,
	ChevronRight,
	Container,
	ExternalLink,
	HardDrive,
	Layers,
	Network,
	Package,
	RefreshCw,
	Search,
	Server,
	Trash2,
	X,
} from "lucide-react";
import { Fragment, useEffect, useMemo, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import UpdateStatusBadge, {
	RecreateNeededBadge,
} from "../components/docker/UpdateStatusBadge";
import CountUp from "../components/glass/CountUp";
import PageHeader, {
	HeaderIconButton,
	HeaderTabs,
} from "../components/layout/PageHeader";
import PageStats from "../components/layout/PageStats";
import ModalPortal from "../components/ui/ModalPortal";
import ScrollFades from "../components/ui/ScrollFades";
import StatPill from "../components/ui/StatPill";
import TableShell from "../components/ui/TableShell";
import { useDialogFocus } from "../components/ui/useDialogFocus";
import { useAuth } from "../contexts/AuthContext";
import { useToast } from "../contexts/ToastContext";
import { usePageRefresh } from "../hooks/usePageRefresh";
import { useTabParam } from "../hooks/useTabParam";
import api, { dockerAPI, formatError, formatRelativeTime } from "../utils/api";
import {
	generateRegistryLink,
	getSourceDisplayName,
	UPDATE_STATUS_FILTERS,
} from "../utils/docker";

// Every tab's data plus the stat cards live under this prefix, so one key
// covers the lot. The per-tab dispatch this replaces never refreshed the cards.
const DOCKER_REFRESH_KEYS = [["docker"]];

const VALID_UPDATE_FILTERS = UPDATE_STATUS_FILTERS.map((f) => f.value);

const VALID_DOCKER_TABS = [
	"stacks",
	"containers",
	"images",
	"volumes",
	"networks",
	"hosts",
];

const DOCKER_TABS = [
	{ id: "stacks", label: "Stacks", icon: Layers },
	{ id: "containers", label: "Containers", icon: Container },
	{ id: "images", label: "Images", icon: Package },
	{ id: "volumes", label: "Volumes", icon: HardDrive },
	{ id: "networks", label: "Networks", icon: Network },
	{ id: "hosts", label: "Hosts", icon: Server },
];

const DEFAULT_SORT_FIELD = { containers: "status", images: "repository" };

const Docker = () => {
	const tabScrollerRef = useRef(null);
	const queryClient = useQueryClient();
	const toast = useToast();
	const { canManageDocker } = useAuth();
	const [searchParams, setSearchParams] = useSearchParams();
	const urlSearch = searchParams.get("search");
	const [searchTerm, setSearchTerm] = useState(() => urlSearch || "");
	const urlTab = searchParams.get("tab");
	const [activeTab, setActiveTab] = useState(
		VALID_DOCKER_TABS.includes(urlTab) ? urlTab : "stacks",
	);
	const { refresh: refreshDocker, isRefreshing } =
		usePageRefresh(DOCKER_REFRESH_KEYS);

	useTabParam(activeTab);

	useEffect(() => {
		if (urlTab && VALID_DOCKER_TABS.includes(urlTab)) {
			setActiveTab(urlTab);
		}
	}, [urlTab]);

	useEffect(() => {
		if (urlSearch !== null) setSearchTerm(urlSearch);
	}, [urlSearch]);
	const [sortField, setSortField] = useState("status");
	const [sortDirection, setSortDirection] = useState("asc");
	const [statusFilter, setStatusFilter] = useState("all");
	const [sourceFilter, setSourceFilter] = useState("all");
	const urlUpdateStatus = searchParams.get("update_status");
	const [updatesFilter, setUpdatesFilter] = useState(
		VALID_UPDATE_FILTERS.includes(urlUpdateStatus) ? urlUpdateStatus : "all",
	);
	const [driverFilter, setDriverFilter] = useState("all");
	const [deleteContainerModal, setDeleteContainerModal] = useState(null);
	const [deleteImageModal, setDeleteImageModal] = useState(null);
	const [deleteVolumeModal, setDeleteVolumeModal] = useState(null);
	const [deleteNetworkModal, setDeleteNetworkModal] = useState(null);

	const handleTabChange = (tabId) => {
		setActiveTab(tabId);
		setSearchTerm("");
		if (urlSearch !== null) {
			setSearchParams(
				(prev) => {
					const next = new URLSearchParams(prev);
					next.set("tab", tabId);
					next.delete("search");
					return next;
				},
				{ replace: true },
			);
		}
		setUpdatesFilter("all");
		setStatusFilter("all");
		setSortField(DEFAULT_SORT_FIELD[tabId] || "name");
		setSortDirection("asc");
	};

	useEffect(() => {
		setSearchParams(
			(prev) => {
				const next = new URLSearchParams(prev);
				if (updatesFilter === "all") next.delete("update_status");
				else next.set("update_status", updatesFilter);
				if (next.toString() === prev.toString()) return prev;
				return next;
			},
			{ replace: true },
		);
	}, [updatesFilter, setSearchParams]);

	// Fetch Docker dashboard data
	const { data: dashboard, isLoading: dashboardLoading } = useQuery({
		queryKey: ["docker", "dashboard"],
		queryFn: async () => {
			const response = await api.get("/docker/dashboard");
			return response.data;
		},
		refetchInterval: 30000, // Refresh every 30 seconds
	});

	// Fetch containers
	const { data: containersData, isLoading: containersLoading } = useQuery({
		queryKey: ["docker", "containers", statusFilter],
		queryFn: async () => {
			const params = new URLSearchParams();
			if (statusFilter !== "all") params.set("status", statusFilter);
			params.set("limit", "1000");
			const response = await api.get(`/docker/containers?${params}`);
			return response.data;
		},
		enabled: activeTab === "containers" || activeTab === "stacks",
	});

	// Fetch images
	const { data: imagesData, isLoading: imagesLoading } = useQuery({
		queryKey: ["docker", "images", sourceFilter, updatesFilter],
		queryFn: async () => {
			const params = new URLSearchParams();
			if (sourceFilter !== "all") params.set("source", sourceFilter);
			if (updatesFilter !== "all") params.set("update_status", updatesFilter);
			params.set("limit", "1000");
			const response = await api.get(`/docker/images?${params}`);
			return response.data;
		},
		enabled: activeTab === "images",
	});

	// Fetch hosts
	const {
		data: hostsData,
		isLoading: hostsLoading,
		isError: hostsError,
		error: hostsErrorDetail,
		refetch: refetchHosts,
	} = useQuery({
		queryKey: ["docker", "hosts"],
		queryFn: async () => {
			const response = await api.get("/docker/hosts?limit=1000");
			return response.data;
		},
		enabled: activeTab === "hosts",
	});

	// Fetch volumes
	const {
		data: volumesData,
		isLoading: volumesLoading,
		isError: volumesError,
		error: volumesErrorDetail,
		refetch: refetchVolumes,
	} = useQuery({
		queryKey: ["docker", "volumes", driverFilter],
		queryFn: async () => {
			const params = new URLSearchParams();
			if (driverFilter !== "all") params.set("driver", driverFilter);
			params.set("limit", "1000");
			const response = await api.get(`/docker/volumes?${params}`);
			return response.data;
		},
		enabled: activeTab === "volumes",
	});

	// Fetch networks
	const {
		data: networksData,
		isLoading: networksLoading,
		isError: networksError,
		error: networksErrorDetail,
		refetch: refetchNetworks,
	} = useQuery({
		queryKey: ["docker", "networks", driverFilter],
		queryFn: async () => {
			const params = new URLSearchParams();
			if (driverFilter !== "all") params.set("driver", driverFilter);
			params.set("limit", "1000");
			const response = await api.get(`/docker/networks?${params}`);
			return response.data;
		},
		enabled: activeTab === "networks",
	});

	// Delete container mutation
	const deleteContainerMutation = useMutation({
		mutationFn: async (containerId) => {
			const response = await api.delete(`/docker/containers/${containerId}`);
			return response.data;
		},
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["docker", "containers"] });
			queryClient.invalidateQueries({ queryKey: ["docker", "dashboard"] });
			setDeleteContainerModal(null);
		},
		onError: (error) => {
			toast.error(
				`Failed to delete container: ${error.response?.data?.error || error.message}`,
			);
		},
	});

	// Delete image mutation
	const deleteImageMutation = useMutation({
		mutationFn: async (imageId) => {
			const response = await api.delete(`/docker/images/${imageId}`);
			return response.data;
		},
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["docker", "images"] });
			queryClient.invalidateQueries({ queryKey: ["docker", "dashboard"] });
			setDeleteImageModal(null);
		},
		onError: (error) => {
			toast.error(
				`Failed to delete image: ${error.response?.data?.error || error.message}`,
			);
		},
	});

	// Delete volume mutation
	const deleteVolumeMutation = useMutation({
		mutationFn: async (volumeId) => {
			const response = await api.delete(`/docker/volumes/${volumeId}`);
			return response.data;
		},
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["docker", "volumes"] });
			queryClient.invalidateQueries({ queryKey: ["docker", "dashboard"] });
			setDeleteVolumeModal(null);
		},
		onError: (error) => {
			toast.error(
				`Failed to delete volume: ${error.response?.data?.error || error.message}`,
			);
		},
	});

	// Delete network mutation
	const deleteNetworkMutation = useMutation({
		mutationFn: async (networkId) => {
			const response = await api.delete(`/docker/networks/${networkId}`);
			return response.data;
		},
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["docker", "networks"] });
			queryClient.invalidateQueries({ queryKey: ["docker", "dashboard"] });
			setDeleteNetworkModal(null);
		},
		onError: (error) => {
			toast.error(
				`Failed to delete network: ${error.response?.data?.error || error.message}`,
			);
		},
	});

	const deleteContainerPanelRef = useRef(null);
	const deleteContainerCancelRef = useRef(null);
	useDialogFocus(deleteContainerPanelRef, {
		isOpen: Boolean(deleteContainerModal),
		onClose: () => {
			if (!deleteContainerMutation.isPending) setDeleteContainerModal(null);
		},
		initialFocusRef: deleteContainerCancelRef,
	});
	const deleteImagePanelRef = useRef(null);
	const deleteImageCancelRef = useRef(null);
	useDialogFocus(deleteImagePanelRef, {
		isOpen: Boolean(deleteImageModal),
		onClose: () => {
			if (!deleteImageMutation.isPending) setDeleteImageModal(null);
		},
		initialFocusRef: deleteImageCancelRef,
	});
	const deleteVolumePanelRef = useRef(null);
	const deleteVolumeCancelRef = useRef(null);
	useDialogFocus(deleteVolumePanelRef, {
		isOpen: Boolean(deleteVolumeModal),
		onClose: () => {
			if (!deleteVolumeMutation.isPending) setDeleteVolumeModal(null);
		},
		initialFocusRef: deleteVolumeCancelRef,
	});
	const deleteNetworkPanelRef = useRef(null);
	const deleteNetworkCancelRef = useRef(null);
	useDialogFocus(deleteNetworkPanelRef, {
		isOpen: Boolean(deleteNetworkModal),
		onClose: () => {
			if (!deleteNetworkMutation.isPending) setDeleteNetworkModal(null);
		},
		initialFocusRef: deleteNetworkCancelRef,
	});

	// Filter and sort containers
	const filteredContainers = useMemo(() => {
		if (!containersData?.containers) return [];
		let filtered = containersData.containers;

		if (searchTerm) {
			const term = searchTerm.toLowerCase();
			filtered = filtered.filter(
				(c) =>
					(c.name || "").toLowerCase().includes(term) ||
					(c.image_name || "").toLowerCase().includes(term) ||
					c.host?.friendly_name?.toLowerCase().includes(term) ||
					c.host?.hostname?.toLowerCase().includes(term),
			);
		}

		filtered.sort((a, b) => {
			let aValue, bValue;
			if (sortField === "name") {
				aValue = a.name?.toLowerCase() || "";
				bValue = b.name?.toLowerCase() || "";
			} else if (sortField === "image") {
				aValue = a.image_name?.toLowerCase() || "";
				bValue = b.image_name?.toLowerCase() || "";
			} else if (sortField === "status") {
				// Custom status priority: running first, then others alphabetically
				const statusPriority = {
					running: 1,
					created: 2,
					restarting: 3,
					paused: 4,
					exited: 5,
					dead: 6,
				};
				const aPriority = statusPriority[a.status] || 999;
				const bPriority = statusPriority[b.status] || 999;

				if (sortDirection === "asc") {
					if (aPriority !== bPriority) return aPriority - bPriority;
					// Secondary sort by name within same status
					return (a.name?.toLowerCase() || "").localeCompare(
						b.name?.toLowerCase() || "",
					);
				} else {
					if (aPriority !== bPriority) return bPriority - aPriority;
					// Secondary sort by name within same status
					return (b.name?.toLowerCase() || "").localeCompare(
						a.name?.toLowerCase() || "",
					);
				}
			} else if (sortField === "host") {
				aValue = a.host?.friendly_name?.toLowerCase() || "";
				bValue = b.host?.friendly_name?.toLowerCase() || "";
			}

			if (sortField !== "status") {
				if (aValue < bValue) return sortDirection === "asc" ? -1 : 1;
				if (aValue > bValue) return sortDirection === "asc" ? 1 : -1;
			}
			return 0;
		});

		return filtered;
	}, [containersData, searchTerm, sortField, sortDirection]);

	// Filter and sort images
	const filteredImages = useMemo(() => {
		if (!imagesData?.images) return [];
		let filtered = imagesData.images;

		if (searchTerm) {
			const term = searchTerm.toLowerCase();
			filtered = filtered.filter(
				(img) =>
					(img.repository || "").toLowerCase().includes(term) ||
					(img.tag || "").toLowerCase().includes(term),
			);
		}

		if (updatesFilter === "recreate_needed") {
			filtered = filtered.filter(
				(img) => (img.containers_needing_recreate || 0) > 0,
			);
		} else if (updatesFilter !== "all") {
			filtered = filtered.filter(
				(img) => (img.update_status || "not_checked") === updatesFilter,
			);
		}

		filtered.sort((a, b) => {
			let aValue, bValue;
			if (sortField === "repository") {
				aValue = a.repository?.toLowerCase() || "";
				bValue = b.repository?.toLowerCase() || "";
			} else if (sortField === "tag") {
				aValue = a.tag || "";
				bValue = b.tag || "";
			} else if (sortField === "containers") {
				aValue = a._count?.docker_containers || 0;
				bValue = b._count?.docker_containers || 0;
			}

			if (aValue < bValue) return sortDirection === "asc" ? -1 : 1;
			if (aValue > bValue) return sortDirection === "asc" ? 1 : -1;
			return 0;
		});

		return filtered;
	}, [imagesData, searchTerm, sortField, sortDirection, updatesFilter]);

	// Filter and sort hosts
	const filteredHosts = useMemo(() => {
		if (!hostsData?.hosts) return [];
		let filtered = hostsData.hosts;

		if (searchTerm) {
			const term = searchTerm.toLowerCase();
			filtered = filtered.filter(
				(h) =>
					h.friendly_name?.toLowerCase().includes(term) ||
					h.hostname?.toLowerCase().includes(term),
			);
		}

		filtered.sort((a, b) => {
			let aValue, bValue;
			if (sortField === "name") {
				aValue = a.friendly_name?.toLowerCase() || "";
				bValue = b.friendly_name?.toLowerCase() || "";
			} else if (sortField === "containers") {
				aValue = a.dockerStats?.totalContainers || 0;
				bValue = b.dockerStats?.totalContainers || 0;
			} else if (sortField === "images") {
				aValue = a.dockerStats?.totalImages || 0;
				bValue = b.dockerStats?.totalImages || 0;
			}

			if (aValue < bValue) return sortDirection === "asc" ? -1 : 1;
			if (aValue > bValue) return sortDirection === "asc" ? 1 : -1;
			return 0;
		});

		return filtered;
	}, [hostsData, searchTerm, sortField, sortDirection]);

	// Filter and sort volumes
	const filteredVolumes = useMemo(() => {
		if (!volumesData?.volumes) return [];
		let filtered = volumesData.volumes;

		if (searchTerm) {
			const term = searchTerm.toLowerCase();
			filtered = filtered.filter(
				(v) =>
					(v.name || "").toLowerCase().includes(term) ||
					v.hosts?.friendly_name?.toLowerCase().includes(term) ||
					v.hosts?.hostname?.toLowerCase().includes(term),
			);
		}

		filtered.sort((a, b) => {
			let aValue, bValue;
			if (sortField === "name") {
				aValue = a.name?.toLowerCase() || "";
				bValue = b.name?.toLowerCase() || "";
			} else if (sortField === "driver") {
				aValue = a.driver?.toLowerCase() || "";
				bValue = b.driver?.toLowerCase() || "";
			} else if (sortField === "size") {
				aValue = a.size_bytes ? BigInt(a.size_bytes) : BigInt(0);
				bValue = b.size_bytes ? BigInt(b.size_bytes) : BigInt(0);
			} else if (sortField === "ref_count") {
				aValue = a.ref_count || 0;
				bValue = b.ref_count || 0;
			} else if (sortField === "host") {
				aValue = a.hosts?.friendly_name?.toLowerCase() || "";
				bValue = b.hosts?.friendly_name?.toLowerCase() || "";
			}

			if (sortField === "size") {
				// BigInt comparison
				if (aValue < bValue) return sortDirection === "asc" ? -1 : 1;
				if (aValue > bValue) return sortDirection === "asc" ? 1 : -1;
			} else if (sortField === "ref_count") {
				// Number comparison
				if (aValue < bValue) return sortDirection === "asc" ? -1 : 1;
				if (aValue > bValue) return sortDirection === "asc" ? 1 : -1;
			} else {
				// String comparison
				if (aValue < bValue) return sortDirection === "asc" ? -1 : 1;
				if (aValue > bValue) return sortDirection === "asc" ? 1 : -1;
			}
			return 0;
		});

		return filtered;
	}, [volumesData, searchTerm, sortField, sortDirection]);

	// Filter and sort networks
	const filteredNetworks = useMemo(() => {
		if (!networksData?.networks) return [];
		let filtered = networksData.networks;

		if (searchTerm) {
			const term = searchTerm.toLowerCase();
			filtered = filtered.filter(
				(n) =>
					(n.name || "").toLowerCase().includes(term) ||
					n.hosts?.friendly_name?.toLowerCase().includes(term) ||
					n.hosts?.hostname?.toLowerCase().includes(term),
			);
		}

		filtered.sort((a, b) => {
			let aValue, bValue;
			if (sortField === "name") {
				aValue = a.name?.toLowerCase() || "";
				bValue = b.name?.toLowerCase() || "";
			} else if (sortField === "driver") {
				aValue = a.driver?.toLowerCase() || "";
				bValue = b.driver?.toLowerCase() || "";
			} else if (sortField === "containers") {
				aValue = a.container_count || 0;
				bValue = b.container_count || 0;
			} else if (sortField === "host") {
				aValue = a.hosts?.friendly_name?.toLowerCase() || "";
				bValue = b.hosts?.friendly_name?.toLowerCase() || "";
			}

			if (sortField === "containers") {
				// Number comparison
				if (aValue < bValue) return sortDirection === "asc" ? -1 : 1;
				if (aValue > bValue) return sortDirection === "asc" ? 1 : -1;
			} else {
				// String comparison
				if (aValue < bValue) return sortDirection === "asc" ? -1 : 1;
				if (aValue > bValue) return sortDirection === "asc" ? 1 : -1;
			}
			return 0;
		});

		return filtered;
	}, [networksData, searchTerm, sortField, sortDirection]);

	const runImageChecksMutation = useMutation({
		mutationFn: async () => {
			const response = await dockerAPI.runImageChecks();
			return response.data;
		},
		onSuccess: (data) => {
			const queued = data?.queued ?? 0;
			const offline = data?.skipped_offline ?? 0;
			if (queued === 0) {
				toast.warning(
					offline > 0
						? `No connected Docker hosts to check. ${offline} offline host${offline !== 1 ? "s" : ""} skipped.`
						: "No connected Docker hosts to check.",
				);
				return;
			}
			toast.success(
				`Update check requested on ${queued} host${queued !== 1 ? "s" : ""}${
					offline > 0
						? `; ${offline} offline host${offline !== 1 ? "s" : ""} skipped`
						: ""
				}. Results appear as agents report back.`,
			);
		},
		onError: (error) => {
			toast.error(formatError(error) || "Failed to request update checks");
		},
	});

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

	const getStatusBadge = (status) => {
		const statusClasses = {
			running:
				"bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200",
			exited: "bg-red-100 text-red-800 dark:bg-red-900 dark:text-red-200",
			paused:
				"bg-yellow-100 text-yellow-800 dark:bg-yellow-900 dark:text-yellow-200",
			restarting:
				"bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200",
		};
		return (
			<span
				className={`inline-flex items-center px-2.5 py-0.5 rounded text-xs font-medium ${
					statusClasses[status] ||
					"bg-secondary-100 text-secondary-800 dark:bg-secondary-700 dark:text-secondary-200"
				}`}
			>
				{status}
			</span>
		);
	};

	const getSourceBadge = (source, repository) => {
		// Generate registry link if possible
		const registryLink = repository
			? generateRegistryLink(repository, source)
			: null;

		// Get display name
		const displayName = getSourceDisplayName(source);

		// Color schemes for different sources
		const colorSchemes = {
			"docker-hub":
				"bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200 hover:bg-blue-200 dark:hover:bg-blue-800",
			github:
				"bg-secondary-100 text-secondary-900 dark:bg-secondary-700 dark:text-white hover:bg-secondary-200 dark:hover:bg-secondary-600",
			gitlab:
				"bg-orange-100 text-orange-800 dark:bg-orange-900 dark:text-orange-200 hover:bg-orange-200 dark:hover:bg-orange-800",
			google:
				"bg-red-100 text-red-800 dark:bg-red-900 dark:text-red-200 hover:bg-red-200 dark:hover:bg-red-800",
			quay: "bg-teal-100 text-teal-800 dark:bg-teal-900 dark:text-teal-200 hover:bg-teal-200 dark:hover:bg-teal-800",
			redhat:
				"bg-red-100 text-red-800 dark:bg-red-900 dark:text-red-200 hover:bg-red-200 dark:hover:bg-red-800",
			azure:
				"bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200 hover:bg-blue-200 dark:hover:bg-blue-800",
			aws: "bg-yellow-100 text-yellow-800 dark:bg-yellow-900 dark:text-yellow-200 hover:bg-yellow-200 dark:hover:bg-yellow-800",
			private:
				"bg-purple-100 text-purple-800 dark:bg-purple-900 dark:text-purple-200 hover:bg-purple-200 dark:hover:bg-purple-800",
			local:
				"bg-secondary-100 text-secondary-800 dark:bg-secondary-700 dark:text-secondary-200 hover:bg-secondary-200 dark:hover:bg-secondary-600",
			unknown:
				"bg-secondary-100 text-secondary-800 dark:bg-secondary-700 dark:text-secondary-200 hover:bg-secondary-200 dark:hover:bg-secondary-600",
		};

		const colorScheme = colorSchemes[source] || colorSchemes.unknown;

		if (registryLink) {
			// Return as clickable link
			return (
				<a
					href={registryLink}
					target="_blank"
					rel="noopener noreferrer"
					className={`inline-flex items-center gap-1 px-2.5 py-0.5 rounded text-xs font-medium transition-colors ${colorScheme}`}
					title={`View on ${displayName}`}
				>
					{displayName}
					<ExternalLink className="h-3 w-3" />
				</a>
			);
		}

		// Return as non-clickable badge
		return (
			<span
				className={`inline-flex items-center px-2.5 py-0.5 rounded text-xs font-medium ${colorScheme.split(" hover:")[0]}`}
			>
				{displayName}
			</span>
		);
	};

	return (
		<div className="space-y-6 md:h-[calc(100vh-var(--app-main-inset))] md:flex md:flex-col md:overflow-hidden">
			<PageHeader
				tabs={
					<HeaderTabs
						tabs={DOCKER_TABS}
						active={activeTab}
						onChange={handleTabChange}
						label="Docker sections"
					/>
				}
				actions={
					<>
						{canManageDocker() && (
							<button
								type="button"
								onClick={() => runImageChecksMutation.mutate()}
								disabled={runImageChecksMutation.isPending}
								className="btn-outline flex items-center gap-2 whitespace-nowrap min-h-[44px] md:min-h-0 md:h-[38px] disabled:opacity-50 disabled:cursor-not-allowed"
								title="Ask every connected Docker host to check its images against their registries"
							>
								{runImageChecksMutation.isPending ? (
									<RefreshCw className="h-4 w-4 animate-spin" />
								) : (
									<Search className="h-4 w-4" />
								)}
								<span className="hidden md:inline">Check for updates</span>
								<span className="md:hidden">Check</span>
							</button>
						)}
						<HeaderIconButton
							icon={RefreshCw}
							label="Refresh Docker data"
							onClick={() => refreshDocker()}
							disabled={isRefreshing}
							spinning={isRefreshing}
						/>
					</>
				}
			/>

			<PageStats count={4}>
				<StatPill
					icon={Server}
					iconClass="text-primary-600"
					label="Hosts with Docker"
					short="Hosts"
					value={
						dashboardLoading ? (
							<span className="animate-pulse">-</span>
						) : (
							<CountUp value={dashboard?.stats?.totalHostsWithDocker || 0} />
						)
					}
				/>
				<StatPill
					icon={Container}
					iconClass="text-green-600"
					label="Running Containers"
					short="Running"
					value={
						dashboardLoading ? (
							<span className="animate-pulse">-</span>
						) : (
							<CountUp value={dashboard?.stats?.runningContainers || 0} />
						)
					}
					suffix={
						dashboardLoading
							? undefined
							: `/ ${dashboard?.stats?.totalContainers || 0} total`
					}
				/>
				<StatPill
					icon={Package}
					iconClass="text-blue-600"
					label="Total Images"
					short="Images"
					value={
						dashboardLoading ? (
							<span className="animate-pulse">-</span>
						) : (
							<CountUp value={dashboard?.stats?.totalImages || 0} />
						)
					}
				/>
				<StatPill
					icon={AlertTriangle}
					iconClass="text-warning-600"
					label="Updates Available"
					short="Updates"
					value={
						dashboardLoading ? (
							<span className="animate-pulse">-</span>
						) : (
							<CountUp value={dashboard?.stats?.availableUpdates || 0} />
						)
					}
					title={
						dashboardLoading
							? "Updates Available"
							: `Updates Available: ${dashboard?.stats?.containersNeedingRecreate || 0} container${dashboard?.stats?.containersNeedingRecreate === 1 ? "" : "s"} to recreate${
									dashboard?.stats?.lastImageCheckAt
										? `, checked ${formatRelativeTime(dashboard.stats.lastImageCheckAt)}`
										: ", never checked"
								}`
					}
					onClick={() => {
						setActiveTab("images");
						setUpdatesFilter(
							dashboard?.stats?.availableUpdates
								? "update_available"
								: "recreate_needed",
						);
						setSourceFilter("all");
						setSearchTerm("");
						setSortField("repository");
						setSortDirection("asc");
					}}
					disabled={
						dashboardLoading ||
						(!dashboard?.stats?.availableUpdates &&
							!dashboard?.stats?.containersNeedingRecreate)
					}
				/>
			</PageStats>

			{/* Docker List */}
			<div className="card flex-1 flex flex-col overflow-hidden min-h-0">
				{/* Filters and Search */}
				<div className="p-4 border-b border-secondary-200 dark:border-secondary-600">
					<div className="flex flex-col sm:flex-row gap-4">
						<div className="flex flex-1">
							<div className="relative w-full">
								<div className="absolute inset-y-0 left-0 pl-3 flex items-center pointer-events-none">
									<Search className="h-5 w-5 text-secondary-400" />
								</div>
								<input
									type="text"
									className="block w-full pl-10 pr-3 py-2 border border-secondary-300 dark:border-secondary-600 rounded-md leading-5 bg-white dark:bg-secondary-700 text-secondary-900 dark:text-white placeholder-secondary-500 focus:outline-none focus:ring-2 focus:ring-primary-500 focus:border-primary-500 sm:text-sm"
									placeholder={`Search ${activeTab}...`}
									value={searchTerm}
									onChange={(e) => setSearchTerm(e.target.value)}
								/>
								{searchTerm && (
									<button
										type="button"
										onClick={() => setSearchTerm("")}
										className="absolute inset-y-0 right-0 pr-3 flex items-center"
									>
										<X className="h-5 w-5 text-secondary-400 hover:text-secondary-600" />
									</button>
								)}
							</div>
						</div>
						{activeTab === "containers" && (
							<select
								value={statusFilter}
								onChange={(e) => setStatusFilter(e.target.value)}
								className="block w-full sm:w-48 pl-3 pr-10 py-2 text-base border-secondary-300 dark:border-secondary-600 focus:outline-none focus:ring-primary-500 focus:border-primary-500 sm:text-sm rounded-md bg-white dark:bg-secondary-700 text-secondary-900 dark:text-white"
							>
								<option value="all">All Statuses</option>
								<option value="running">Running</option>
								<option value="exited">Exited</option>
								<option value="paused">Paused</option>
								<option value="restarting">Restarting</option>
								<option value="removed">Removed</option>
							</select>
						)}
						{activeTab === "images" && (
							<>
								<select
									value={sourceFilter}
									onChange={(e) => setSourceFilter(e.target.value)}
									className="block w-full sm:w-48 pl-3 pr-10 py-2 text-base border-secondary-300 dark:border-secondary-600 focus:outline-none focus:ring-primary-500 focus:border-primary-500 sm:text-sm rounded-md bg-white dark:bg-secondary-700 text-secondary-900 dark:text-white"
								>
									<option value="all">All Sources</option>
									<option value="docker-hub">Docker Hub</option>
									<option value="github">GitHub</option>
									<option value="gitlab">GitLab</option>
									<option value="google">Google</option>
									<option value="quay">Quay.io</option>
									<option value="redhat">Red Hat</option>
									<option value="azure">Azure</option>
									<option value="aws">AWS ECR</option>
									<option value="private">Private</option>
									<option value="local">Local</option>
								</select>
								<select
									value={updatesFilter}
									onChange={(e) => setUpdatesFilter(e.target.value)}
									className="block w-full sm:w-52 sm:flex-shrink-0 pl-3 pr-10 py-2 text-base border-secondary-300 dark:border-secondary-600 focus:outline-none focus:ring-primary-500 focus:border-primary-500 sm:text-sm rounded-md bg-white dark:bg-secondary-700 text-secondary-900 dark:text-white"
								>
									{UPDATE_STATUS_FILTERS.map((option) => (
										<option key={option.value} value={option.value}>
											{option.label}
										</option>
									))}
								</select>
							</>
						)}
						{(activeTab === "volumes" || activeTab === "networks") && (
							<select
								value={driverFilter}
								onChange={(e) => setDriverFilter(e.target.value)}
								className="block w-full sm:w-48 pl-3 pr-10 py-2 text-base border-secondary-300 dark:border-secondary-600 focus:outline-none focus:ring-primary-500 focus:border-primary-500 sm:text-sm rounded-md bg-white dark:bg-secondary-700 text-secondary-900 dark:text-white"
							>
								<option value="all">All Drivers</option>
								<option value="local">Local</option>
								<option value="bridge">Bridge</option>
								<option value="host">Host</option>
								<option value="overlay">Overlay</option>
								<option value="macvlan">Macvlan</option>
							</select>
						)}
					</div>
				</div>

				{/* Tab Content */}
				<div className="relative flex-1 min-h-0 flex flex-col">
					<div ref={tabScrollerRef} className="p-4 flex-1 overflow-auto">
						{/* Stacks Tab */}
						{activeTab === "stacks" &&
							(containersLoading ? (
								<div className="text-center py-8">
									<div className="animate-spin rounded-full h-8 w-8 border-b-2 border-primary-600 mx-auto" />
									<p className="text-secondary-500 dark:text-white mt-2">
										Loading stacks...
									</p>
								</div>
							) : (
								<StacksView
									containers={filteredContainers}
									getStatusBadge={getStatusBadge}
								/>
							))}

						{/* Containers Tab */}
						{activeTab === "containers" &&
							(containersLoading ? (
								<div className="text-center py-8">
									<RefreshCw className="h-8 w-8 animate-spin mx-auto text-secondary-400" />
									<p className="mt-2 text-sm text-secondary-500">
										Loading containers...
									</p>
								</div>
							) : filteredContainers.length === 0 ? (
								<div className="text-center py-8">
									<Container className="h-12 w-12 mx-auto text-secondary-400" />
									<h3 className="mt-2 text-sm font-medium text-secondary-900 dark:text-white">
										No containers found
									</h3>
									<p className="mt-1 text-sm text-secondary-500">
										{searchTerm
											? "Try adjusting your search filters"
											: "No Docker containers detected on any hosts"}
									</p>
								</div>
							) : (
								<>
									{/* Mobile Card Layout */}
									<div className="md:hidden space-y-3 pb-4">
										{filteredContainers.map((container) => (
											<div key={container.id} className="card p-4 space-y-3">
												{/* Container Name */}
												<Link
													to={`/docker/containers/${container.id}`}
													className="flex items-center gap-3"
												>
													<Container className="h-5 w-5 text-secondary-400 flex-shrink-0" />
													<div className="text-base font-semibold text-secondary-900 dark:text-white hover:text-primary-600 dark:hover:text-primary-400 truncate">
														{container.name}
													</div>
												</Link>

												{/* Status */}
												<div className="flex items-center gap-2">
													{getStatusBadge(container.status)}
												</div>

												{/* Image and Host Info */}
												<div className="space-y-2 pt-2 border-t border-secondary-200 dark:border-secondary-600">
													<div className="text-sm">
														<span className="text-secondary-500 dark:text-white">
															Image:&nbsp;
														</span>
														<span className="text-secondary-900 dark:text-white font-mono text-sm">
															{container.image_name}:{container.image_tag}
														</span>
													</div>
													<div className="text-sm">
														<span className="text-secondary-500 dark:text-white">
															Host:&nbsp;
														</span>
														<Link
															to={`/hosts/${container.host_id}`}
															className="text-secondary-900 dark:text-white hover:text-primary-600 dark:hover:text-primary-400"
														>
															{container.host?.friendly_name ||
																container.host?.hostname ||
																"Unknown"}
														</Link>
													</div>
												</div>

												{/* Actions */}
												<div className="flex items-center justify-end gap-3 pt-2 border-t border-secondary-200 dark:border-secondary-600">
													<Link
														to={`/docker/containers/${container.id}`}
														className="text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 inline-flex items-center gap-1 text-sm"
														title="View details"
													>
														<ExternalLink className="h-4 w-4" />
														View
													</Link>
													<button
														type="button"
														onClick={() => setDeleteContainerModal(container)}
														className="text-red-600 hover:text-red-900 dark:text-red-400 dark:hover:text-red-300 inline-flex items-center gap-1 text-sm"
														title="Delete container from inventory"
													>
														<Trash2 className="h-4 w-4" />
														Delete
													</button>
												</div>
											</div>
										))}
									</div>

									{/* Desktop Table Layout */}
									<TableShell flow className="hidden md:block">
										<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
											<thead className="bg-secondary-50 dark:bg-secondary-700">
												<tr>
													<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
														<button
															type="button"
															onClick={() => handleSort("name")}
															className="th-sort"
														>
															Container Name
															{getSortIcon("name")}
														</button>
													</th>
													<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
														<button
															type="button"
															onClick={() => handleSort("image")}
															className="th-sort"
														>
															Image
															{getSortIcon("image")}
														</button>
													</th>
													<th className="px-4 py-2 text-center text-xs font-medium text-secondary-500 dark:text-white">
														<button
															type="button"
															onClick={() => handleSort("status")}
															className="th-sort"
														>
															Status
															{getSortIcon("status")}
														</button>
													</th>
													<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
														<button
															type="button"
															onClick={() => handleSort("host")}
															className="th-sort"
														>
															Host
															{getSortIcon("host")}
														</button>
													</th>
													<th className="px-4 py-2 text-center text-xs font-medium text-secondary-500 dark:text-white">
														Actions
													</th>
												</tr>
											</thead>
											<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
												{filteredContainers.map((container) => (
													<tr
														key={container.id}
														className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors"
													>
														<td className="px-4 py-2 whitespace-nowrap">
															<div className="flex items-center gap-2">
																<Container className="h-4 w-4 text-secondary-400 dark:text-white flex-shrink-0" />
																<Link
																	to={`/docker/containers/${container.id}`}
																	className="text-sm font-medium text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 truncate"
																>
																	{container.name}
																</Link>
															</div>
														</td>
														<td className="px-4 py-2">
															<div className="text-sm text-secondary-900 dark:text-white">
																{container.image_name}:{container.image_tag}
															</div>
														</td>
														<td className="px-4 py-2 whitespace-nowrap text-center">
															{getStatusBadge(container.status)}
														</td>
														<td className="px-4 py-2 whitespace-nowrap">
															<Link
																to={`/hosts/${container.host_id}`}
																className="text-sm text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300"
															>
																{container.host?.friendly_name ||
																	container.host?.hostname ||
																	"Unknown"}
															</Link>
														</td>
														<td className="px-4 py-2 whitespace-nowrap text-center">
															<div className="flex items-center justify-center gap-3">
																<Link
																	to={`/docker/containers/${container.id}`}
																	className="text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 inline-flex items-center gap-1"
																	title="View details"
																>
																	<ExternalLink className="h-4 w-4" />
																</Link>
																<button
																	type="button"
																	onClick={() =>
																		setDeleteContainerModal(container)
																	}
																	className="text-red-600 hover:text-red-900 dark:text-red-400 dark:hover:text-red-300 inline-flex items-center"
																	title="Delete container from inventory"
																>
																	<Trash2 className="h-4 w-4" />
																</button>
															</div>
														</td>
													</tr>
												))}
											</tbody>
										</table>
									</TableShell>
								</>
							))}

						{/* Images Tab */}
						{activeTab === "images" &&
							(imagesLoading ? (
								<div className="text-center py-8">
									<RefreshCw className="h-8 w-8 animate-spin mx-auto text-secondary-400" />
									<p className="mt-2 text-sm text-secondary-500">
										Loading images...
									</p>
								</div>
							) : filteredImages.length === 0 ? (
								<div className="text-center py-8">
									<Package className="h-12 w-12 mx-auto text-secondary-400" />
									<h3 className="mt-2 text-sm font-medium text-secondary-900 dark:text-white">
										No images found
									</h3>
									<p className="mt-1 text-sm text-secondary-500">
										{searchTerm || updatesFilter !== "all"
											? "Try adjusting your search filters"
											: "No Docker images detected"}
									</p>
								</div>
							) : (
								<>
									{/* Mobile Card Layout */}
									<div className="md:hidden space-y-3 pb-4">
										{filteredImages.map((image) => (
											<div key={image.id} className="card p-4 space-y-3">
												{/* Repository and Tag */}
												<Link
													to={`/docker/images/${image.id}`}
													className="flex items-center gap-3"
												>
													<Package className="h-5 w-5 text-secondary-400 flex-shrink-0" />
													<div className="flex-1 min-w-0">
														<div className="text-base font-semibold text-secondary-900 dark:text-white hover:text-primary-600 dark:hover:text-primary-400 truncate">
															{image.repository}
														</div>
														<div className="text-sm text-secondary-500 dark:text-white truncate">
															Tag: {image.tag}
														</div>
													</div>
												</Link>

												{/* Source and Updates Status */}
												<div className="flex items-center justify-between gap-2">
													<div>
														{getSourceBadge(image.source, image.repository)}
													</div>
													<div className="flex flex-wrap items-center gap-1">
														<UpdateStatusBadge
															status={image.update_status}
															checkedAt={image.update_check?.checked_at}
															reason={image.update_check?.reason}
														/>
														<RecreateNeededBadge
															count={image.containers_needing_recreate}
														/>
													</div>
												</div>

												{/* Containers Count */}
												<div className="pt-2 border-t border-secondary-200 dark:border-secondary-600">
													<div className="text-sm">
														<span className="text-secondary-500 dark:text-white">
															Containers:&nbsp;
														</span>
														<span className="text-secondary-900 dark:text-white font-semibold">
															{image._count?.docker_containers || 0}
														</span>
													</div>
												</div>

												{/* Actions */}
												<div className="flex items-center justify-end gap-3 pt-2 border-t border-secondary-200 dark:border-secondary-600">
													<Link
														to={`/docker/images/${image.id}`}
														className="text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 inline-flex items-center gap-1 text-sm"
														title="View details"
													>
														<ExternalLink className="h-4 w-4" />
														View
													</Link>
													<button
														type="button"
														onClick={() => setDeleteImageModal(image)}
														className="text-red-600 hover:text-red-900 dark:text-red-400 dark:hover:text-red-300 inline-flex items-center gap-1 text-sm"
														title="Delete image from inventory"
													>
														<Trash2 className="h-4 w-4" />
														Delete
													</button>
												</div>
											</div>
										))}
									</div>

									{/* Desktop Table Layout */}
									<TableShell flow className="hidden md:block">
										<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
											<thead className="bg-secondary-50 dark:bg-secondary-700">
												<tr>
													<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
														<button
															type="button"
															onClick={() => handleSort("repository")}
															className="th-sort"
														>
															Repository
															{getSortIcon("repository")}
														</button>
													</th>
													<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
														<button
															type="button"
															onClick={() => handleSort("tag")}
															className="th-sort"
														>
															Tag
															{getSortIcon("tag")}
														</button>
													</th>
													<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
														Source
													</th>
													<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
														<button
															type="button"
															onClick={() => handleSort("containers")}
															className="th-sort"
														>
															Containers
															{getSortIcon("containers")}
														</button>
													</th>
													<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
														Updates
													</th>
													<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
														Actions
													</th>
												</tr>
											</thead>
											<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
												{filteredImages.map((image) => (
													<tr
														key={image.id}
														className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors"
													>
														<td className="px-4 py-2 whitespace-nowrap max-w-xs">
															<div className="flex items-center gap-2 min-w-0">
																<Package className="h-4 w-4 text-secondary-400 dark:text-white flex-shrink-0" />
																<Link
																	to={`/docker/images/${image.id}`}
																	className="text-sm font-medium text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 truncate"
																	title={image.repository}
																>
																	{image.repository}
																</Link>
															</div>
														</td>
														<td className="px-4 py-2 whitespace-nowrap">
															<span
																className="badge-secondary font-mono max-w-[12rem] truncate inline-block align-middle"
																title={image.tag}
															>
																{image.tag}
															</span>
														</td>
														<td className="px-4 py-2 whitespace-nowrap">
															{getSourceBadge(image.source, image.repository)}
														</td>
														<td className="px-4 py-2 whitespace-nowrap text-sm text-secondary-900 dark:text-white">
															{image._count?.docker_containers || 0}
														</td>
														<td className="px-4 py-2 whitespace-nowrap">
															<div className="flex flex-wrap items-center gap-1">
																<UpdateStatusBadge
																	status={image.update_status}
																	checkedAt={image.update_check?.checked_at}
																	reason={image.update_check?.reason}
																/>
																<RecreateNeededBadge
																	count={image.containers_needing_recreate}
																/>
															</div>
														</td>
														<td className="px-4 py-2 whitespace-nowrap">
															<div className="flex items-center gap-3">
																<Link
																	to={`/docker/images/${image.id}`}
																	className="text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 inline-flex items-center"
																	title="View details"
																>
																	<ExternalLink className="h-4 w-4" />
																</Link>
																<button
																	type="button"
																	onClick={() => setDeleteImageModal(image)}
																	className="text-red-600 hover:text-red-900 dark:text-red-400 dark:hover:text-red-300 inline-flex items-center"
																	title="Delete image from inventory"
																>
																	<Trash2 className="h-4 w-4" />
																</button>
															</div>
														</td>
													</tr>
												))}
											</tbody>
										</table>
									</TableShell>
								</>
							))}

						{/* Hosts Tab */}
						{activeTab === "hosts" &&
							(hostsLoading ? (
								<div className="text-center py-8">
									<RefreshCw className="h-8 w-8 animate-spin mx-auto text-secondary-400" />
									<p className="mt-2 text-sm text-secondary-500">
										Loading hosts...
									</p>
								</div>
							) : hostsError ? (
								<div className="text-center py-8">
									<AlertTriangle className="h-12 w-12 mx-auto text-red-500" />
									<h3 className="mt-2 text-sm font-medium text-secondary-900 dark:text-white">
										Failed to load hosts
									</h3>
									<p className="mt-1 text-sm text-secondary-500">
										{formatError(hostsErrorDetail)}
									</p>
									<button
										type="button"
										onClick={() => refetchHosts()}
										className="mt-4 btn-outline inline-flex items-center gap-2"
									>
										<RefreshCw className="h-4 w-4" />
										Retry
									</button>
								</div>
							) : filteredHosts.length === 0 ? (
								<div className="text-center py-8">
									<Server className="h-12 w-12 mx-auto text-secondary-400" />
									<h3 className="mt-2 text-sm font-medium text-secondary-900 dark:text-white">
										No hosts found
									</h3>
									<p className="mt-1 text-sm text-secondary-500">
										{searchTerm
											? "Try adjusting your search filters"
											: "No hosts with Docker detected"}
									</p>
								</div>
							) : (
								<>
									{/* Mobile Card Layout */}
									<div className="md:hidden space-y-3 pb-4">
										{filteredHosts.map((host) => (
											<div key={host.id} className="card p-4 space-y-3">
												{/* Host Name */}
												<Link
													to={`/hosts/${host.id}`}
													className="flex items-center gap-3"
												>
													<Server className="h-5 w-5 text-secondary-400 flex-shrink-0" />
													<div className="text-base font-semibold text-secondary-900 dark:text-white hover:text-primary-600 dark:hover:text-primary-400 truncate">
														{host.friendly_name || host.hostname}
													</div>
												</Link>

												{/* Stats */}
												<div className="grid grid-cols-3 gap-3 pt-2 border-t border-secondary-200 dark:border-secondary-600">
													<div className="text-center">
														<div className="text-xs text-secondary-500 dark:text-white">
															Containers
														</div>
														<div className="text-base font-semibold text-secondary-900 dark:text-white">
															{host.dockerStats?.totalContainers || 0}
														</div>
													</div>
													<div className="text-center">
														<div className="text-xs text-secondary-500 dark:text-white">
															Running
														</div>
														<div className="text-base font-semibold text-green-600 dark:text-green-400">
															{host.dockerStats?.runningContainers || 0}
														</div>
													</div>
													<div className="text-center">
														<div className="text-xs text-secondary-500 dark:text-white">
															Images
														</div>
														<div className="text-base font-semibold text-secondary-900 dark:text-white">
															{host.dockerStats?.totalImages || 0}
														</div>
													</div>
												</div>

												{/* Actions */}
												<div className="flex items-center justify-end pt-2 border-t border-secondary-200 dark:border-secondary-600">
													<Link
														to={`/hosts/${host.id}`}
														className="text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 inline-flex items-center gap-1 text-sm"
														title="View details"
													>
														<ExternalLink className="h-4 w-4" />
														View
													</Link>
												</div>
											</div>
										))}
									</div>

									{/* Desktop Table Layout */}
									<TableShell flow className="hidden md:block">
										<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
											<thead className="bg-secondary-50 dark:bg-secondary-700">
												<tr>
													<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
														<button
															type="button"
															onClick={() => handleSort("name")}
															className="th-sort"
														>
															Host Name
															{getSortIcon("name")}
														</button>
													</th>
													<th className="px-4 py-2 text-center text-xs font-medium text-secondary-500 dark:text-white">
														<button
															type="button"
															onClick={() => handleSort("containers")}
															className="th-sort"
														>
															Containers
															{getSortIcon("containers")}
														</button>
													</th>
													<th className="px-4 py-2 text-center text-xs font-medium text-secondary-500 dark:text-white">
														Running
													</th>
													<th className="px-4 py-2 text-center text-xs font-medium text-secondary-500 dark:text-white">
														<button
															type="button"
															onClick={() => handleSort("images")}
															className="th-sort"
														>
															Images
															{getSortIcon("images")}
														</button>
													</th>
													<th className="px-4 py-2 text-center text-xs font-medium text-secondary-500 dark:text-white">
														Actions
													</th>
												</tr>
											</thead>
											<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
												{filteredHosts.map((host) => (
													<tr
														key={host.id}
														className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors"
													>
														<td className="px-4 py-2 whitespace-nowrap">
															<div className="flex items-center gap-2">
																<Server className="h-4 w-4 text-secondary-400 dark:text-white flex-shrink-0" />
																<Link
																	to={`/hosts/${host.id}`}
																	className="text-sm font-medium text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 truncate"
																>
																	{host.friendly_name || host.hostname}
																</Link>
															</div>
														</td>
														<td className="px-4 py-2 whitespace-nowrap text-center text-sm text-secondary-900 dark:text-white">
															{host.dockerStats?.totalContainers || 0}
														</td>
														<td className="px-4 py-2 whitespace-nowrap text-center text-sm text-green-600 dark:text-green-400 font-medium">
															{host.dockerStats?.runningContainers || 0}
														</td>
														<td className="px-4 py-2 whitespace-nowrap text-center text-sm text-secondary-900 dark:text-white">
															{host.dockerStats?.totalImages || 0}
														</td>
														<td className="px-4 py-2 whitespace-nowrap text-center">
															<Link
																to={`/hosts/${host.id}`}
																className="text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 inline-flex items-center gap-1"
																title="View details"
															>
																<ExternalLink className="h-4 w-4" />
															</Link>
														</td>
													</tr>
												))}
											</tbody>
										</table>
									</TableShell>
								</>
							))}

						{/* Volumes Tab */}
						{activeTab === "volumes" &&
							(volumesLoading ? (
								<div className="text-center py-8">
									<RefreshCw className="h-8 w-8 animate-spin mx-auto text-secondary-400" />
									<p className="mt-2 text-sm text-secondary-500">
										Loading volumes...
									</p>
								</div>
							) : volumesError ? (
								<div className="text-center py-8">
									<AlertTriangle className="h-12 w-12 mx-auto text-red-500" />
									<h3 className="mt-2 text-sm font-medium text-secondary-900 dark:text-white">
										Failed to load volumes
									</h3>
									<p className="mt-1 text-sm text-secondary-500">
										{formatError(volumesErrorDetail)}
									</p>
									<button
										type="button"
										onClick={() => refetchVolumes()}
										className="mt-4 btn-outline inline-flex items-center gap-2"
									>
										<RefreshCw className="h-4 w-4" />
										Retry
									</button>
								</div>
							) : filteredVolumes.length === 0 ? (
								<div className="text-center py-8">
									<HardDrive className="h-12 w-12 mx-auto text-secondary-400" />
									<h3 className="mt-2 text-sm font-medium text-secondary-900 dark:text-white">
										No volumes found
									</h3>
									<p className="mt-1 text-sm text-secondary-500">
										{searchTerm
											? "Try adjusting your search filters"
											: "No Docker volumes detected"}
									</p>
								</div>
							) : (
								<>
									{/* Mobile Card Layout */}
									<div className="md:hidden space-y-3 pb-4">
										{filteredVolumes.map((volume) => (
											<div key={volume.id} className="card p-4 space-y-3">
												{/* Volume Name */}
												<Link
													to={`/docker/volumes/${volume.id}`}
													className="flex items-center gap-3"
												>
													<HardDrive className="h-5 w-5 text-secondary-400 flex-shrink-0" />
													<div className="text-base font-semibold text-secondary-900 dark:text-white hover:text-primary-600 dark:hover:text-primary-400 truncate">
														{volume.name}
													</div>
												</Link>

												{/* Driver and In Use Status */}
												<div className="flex items-center justify-between gap-2">
													<span className="inline-flex items-center px-2.5 py-0.5 rounded text-xs font-medium bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200">
														{volume.driver}
													</span>
													{volume.ref_count > 0 ? (
														<span className="inline-flex items-center px-2.5 py-0.5 rounded text-xs font-medium bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200">
															{volume.ref_count} container
															{volume.ref_count !== 1 ? "s" : ""}
														</span>
													) : (
														<span className="text-xs text-secondary-400 dark:text-white">
															Unused
														</span>
													)}
												</div>

												{/* Size and Host Info */}
												<div className="space-y-2 pt-2 border-t border-secondary-200 dark:border-secondary-600">
													{volume.size_bytes && (
														<div className="text-sm">
															<span className="text-secondary-500 dark:text-white">
																Size:&nbsp;
															</span>
															<span className="text-secondary-900 dark:text-white">
																{(
																	Number(volume.size_bytes) /
																	1024 /
																	1024 /
																	1024
																).toFixed(2)}{" "}
																GB
															</span>
														</div>
													)}
													<div className="text-sm">
														<span className="text-secondary-500 dark:text-white">
															Host:&nbsp;
														</span>
														<Link
															to={`/hosts/${volume.host_id}`}
															className="text-secondary-900 dark:text-white hover:text-primary-600 dark:hover:text-primary-400"
														>
															{volume.hosts?.friendly_name ||
																volume.hosts?.hostname ||
																"Unknown"}
														</Link>
													</div>
												</div>

												{/* Actions */}
												<div className="flex items-center justify-end gap-3 pt-2 border-t border-secondary-200 dark:border-secondary-600">
													<Link
														to={`/docker/volumes/${volume.id}`}
														className="text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 inline-flex items-center gap-1 text-sm"
														title="View details"
													>
														<ExternalLink className="h-4 w-4" />
														View
													</Link>
													<button
														type="button"
														onClick={() => setDeleteVolumeModal(volume)}
														className="text-red-600 hover:text-red-900 dark:text-red-400 dark:hover:text-red-300 inline-flex items-center gap-1 text-sm"
														title="Delete from inventory"
													>
														<Trash2 className="h-4 w-4" />
														Delete
													</button>
												</div>
											</div>
										))}
									</div>

									{/* Desktop Table Layout */}
									<TableShell flow className="hidden md:block">
										<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
											<thead className="bg-secondary-50 dark:bg-secondary-700">
												<tr>
													<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
														<button
															type="button"
															onClick={() => handleSort("name")}
															className="th-sort"
														>
															Volume Name
															{getSortIcon("name")}
														</button>
													</th>
													<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
														<button
															type="button"
															onClick={() => handleSort("driver")}
															className="th-sort"
														>
															Driver
															{getSortIcon("driver")}
														</button>
													</th>
													<th className="px-4 py-2 text-center text-xs font-medium text-secondary-500 dark:text-white">
														<button
															type="button"
															onClick={() => handleSort("size")}
															className="th-sort"
														>
															Size
															{getSortIcon("size")}
														</button>
													</th>
													<th className="px-4 py-2 text-center text-xs font-medium text-secondary-500 dark:text-white">
														<button
															type="button"
															onClick={() => handleSort("ref_count")}
															className="th-sort"
														>
															In Use
															{getSortIcon("ref_count")}
														</button>
													</th>
													<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
														<button
															type="button"
															onClick={() => handleSort("host")}
															className="th-sort"
														>
															Host
															{getSortIcon("host")}
														</button>
													</th>
													<th className="px-4 py-2 text-center text-xs font-medium text-secondary-500 dark:text-white">
														Actions
													</th>
												</tr>
											</thead>
											<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
												{filteredVolumes.map((volume) => (
													<tr
														key={volume.id}
														className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors"
													>
														<td className="px-4 py-2 whitespace-nowrap">
															<div className="flex items-center gap-2">
																<HardDrive className="h-4 w-4 text-secondary-400 dark:text-white flex-shrink-0" />
																<Link
																	to={`/docker/volumes/${volume.id}`}
																	className="text-sm font-medium text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 truncate"
																>
																	{volume.name}
																</Link>
															</div>
														</td>
														<td className="px-4 py-2 whitespace-nowrap">
															<span className="inline-flex items-center px-2.5 py-0.5 rounded text-xs font-medium bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200">
																{volume.driver}
															</span>
														</td>
														<td className="px-4 py-2 whitespace-nowrap text-center text-sm text-secondary-900 dark:text-white">
															{volume.size_bytes
																? `${(Number(volume.size_bytes) / 1024 / 1024 / 1024).toFixed(2)} GB`
																: "-"}
														</td>
														<td className="px-4 py-2 whitespace-nowrap text-center text-sm text-secondary-900 dark:text-white">
															{volume.ref_count > 0 ? (
																<span className="inline-flex items-center px-2.5 py-0.5 rounded text-xs font-medium bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200">
																	{volume.ref_count} container
																	{volume.ref_count !== 1 ? "s" : ""}
																</span>
															) : (
																<span className="text-secondary-400 dark:text-white">
																	Unused
																</span>
															)}
														</td>
														<td className="px-4 py-2 whitespace-nowrap">
															<Link
																to={`/hosts/${volume.host_id}`}
																className="text-sm text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300"
															>
																{volume.hosts?.friendly_name ||
																	volume.hosts?.hostname ||
																	"Unknown"}
															</Link>
														</td>
														<td className="px-4 py-2 whitespace-nowrap text-center">
															<div className="flex items-center justify-center gap-2">
																<Link
																	to={`/docker/volumes/${volume.id}`}
																	className="text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 inline-flex items-center gap-1"
																	title="View details"
																>
																	<ExternalLink className="h-4 w-4" />
																</Link>
																<button
																	type="button"
																	onClick={() => setDeleteVolumeModal(volume)}
																	className="text-red-600 hover:text-red-900 dark:text-red-400 dark:hover:text-red-300"
																	title="Delete from inventory"
																>
																	<Trash2 className="h-4 w-4" />
																</button>
															</div>
														</td>
													</tr>
												))}
											</tbody>
										</table>
									</TableShell>
								</>
							))}

						{/* Networks Tab */}
						{activeTab === "networks" &&
							(networksLoading ? (
								<div className="text-center py-8">
									<RefreshCw className="h-8 w-8 animate-spin mx-auto text-secondary-400" />
									<p className="mt-2 text-sm text-secondary-500">
										Loading networks...
									</p>
								</div>
							) : networksError ? (
								<div className="text-center py-8">
									<AlertTriangle className="h-12 w-12 mx-auto text-red-500" />
									<h3 className="mt-2 text-sm font-medium text-secondary-900 dark:text-white">
										Failed to load networks
									</h3>
									<p className="mt-1 text-sm text-secondary-500">
										{formatError(networksErrorDetail)}
									</p>
									<button
										type="button"
										onClick={() => refetchNetworks()}
										className="mt-4 btn-outline inline-flex items-center gap-2"
									>
										<RefreshCw className="h-4 w-4" />
										Retry
									</button>
								</div>
							) : filteredNetworks.length === 0 ? (
								<div className="text-center py-8">
									<Network className="h-12 w-12 mx-auto text-secondary-400" />
									<h3 className="mt-2 text-sm font-medium text-secondary-900 dark:text-white">
										No networks found
									</h3>
									<p className="mt-1 text-sm text-secondary-500">
										{searchTerm
											? "Try adjusting your search filters"
											: "No Docker networks detected"}
									</p>
								</div>
							) : (
								<>
									{/* Mobile Card Layout */}
									<div className="md:hidden space-y-3 pb-4">
										{filteredNetworks.map((network) => (
											<div key={network.id} className="card p-4 space-y-3">
												{/* Network Name */}
												<Link
													to={`/docker/networks/${network.id}`}
													className="flex items-center gap-3"
												>
													<Network className="h-5 w-5 text-secondary-400 flex-shrink-0" />
													<div className="text-base font-semibold text-secondary-900 dark:text-white hover:text-primary-600 dark:hover:text-primary-400 truncate">
														{network.name}
													</div>
												</Link>

												{/* Driver, Scope, and Containers */}
												<div className="flex flex-wrap items-center gap-2">
													<span className="inline-flex items-center px-2.5 py-0.5 rounded text-xs font-medium bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200">
														{network.driver}
													</span>
													<span className="inline-flex items-center px-2.5 py-0.5 rounded text-xs font-medium bg-secondary-100 text-secondary-800 dark:bg-secondary-700 dark:text-secondary-200">
														{network.scope}
													</span>
													{network.container_count > 0 && (
														<span className="inline-flex items-center px-2.5 py-0.5 rounded text-xs font-medium bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200">
															{network.container_count} container
															{network.container_count !== 1 ? "s" : ""}
														</span>
													)}
												</div>

												{/* Flags */}
												{(network.internal ||
													network.ipv6_enabled ||
													network.ingress) && (
													<div className="flex items-center gap-1">
														{network.internal && (
															<span
																className="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium bg-orange-100 text-orange-800 dark:bg-orange-900 dark:text-orange-200"
																title="Internal"
															>
																I
															</span>
														)}
														{network.ipv6_enabled && (
															<span
																className="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium bg-purple-100 text-purple-800 dark:bg-purple-900 dark:text-purple-200"
																title="IPv6 Enabled"
															>
																6
															</span>
														)}
														{network.ingress && (
															<span
																className="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium bg-yellow-100 text-yellow-800 dark:bg-yellow-900 dark:text-yellow-200"
																title="Swarm Ingress"
															>
																S
															</span>
														)}
													</div>
												)}

												{/* Host Info */}
												<div className="pt-2 border-t border-secondary-200 dark:border-secondary-600">
													<div className="text-sm">
														<span className="text-secondary-500 dark:text-white">
															Host:&nbsp;
														</span>
														<Link
															to={`/hosts/${network.host_id}`}
															className="text-secondary-900 dark:text-white hover:text-primary-600 dark:hover:text-primary-400"
														>
															{network.hosts?.friendly_name ||
																network.hosts?.hostname ||
																"Unknown"}
														</Link>
													</div>
												</div>

												{/* Actions */}
												<div className="flex items-center justify-end gap-3 pt-2 border-t border-secondary-200 dark:border-secondary-600">
													<Link
														to={`/docker/networks/${network.id}`}
														className="text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 inline-flex items-center gap-1 text-sm"
														title="View details"
													>
														<ExternalLink className="h-4 w-4" />
														View
													</Link>
													<button
														type="button"
														onClick={() => setDeleteNetworkModal(network)}
														className="text-red-600 hover:text-red-900 dark:text-red-400 dark:hover:text-red-300 inline-flex items-center gap-1 text-sm"
														title="Delete from inventory"
													>
														<Trash2 className="h-4 w-4" />
														Delete
													</button>
												</div>
											</div>
										))}
									</div>

									{/* Desktop Table Layout */}
									<TableShell flow className="hidden md:block">
										<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
											<thead className="bg-secondary-50 dark:bg-secondary-700">
												<tr>
													<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
														<button
															type="button"
															onClick={() => handleSort("name")}
															className="th-sort"
														>
															Network Name
															{getSortIcon("name")}
														</button>
													</th>
													<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
														<button
															type="button"
															onClick={() => handleSort("driver")}
															className="th-sort"
														>
															Driver
															{getSortIcon("driver")}
														</button>
													</th>
													<th className="px-4 py-2 text-center text-xs font-medium text-secondary-500 dark:text-white">
														Scope
													</th>
													<th className="px-4 py-2 text-center text-xs font-medium text-secondary-500 dark:text-white">
														<button
															type="button"
															onClick={() => handleSort("containers")}
															className="th-sort"
														>
															Containers
															{getSortIcon("containers")}
														</button>
													</th>
													<th className="px-4 py-2 text-center text-xs font-medium text-secondary-500 dark:text-white">
														Flags
													</th>
													<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
														<button
															type="button"
															onClick={() => handleSort("host")}
															className="th-sort"
														>
															Host
															{getSortIcon("host")}
														</button>
													</th>
													<th className="px-4 py-2 text-center text-xs font-medium text-secondary-500 dark:text-white">
														Actions
													</th>
												</tr>
											</thead>
											<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
												{filteredNetworks.map((network) => (
													<tr
														key={network.id}
														className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors"
													>
														<td className="px-4 py-2 whitespace-nowrap">
															<div className="flex items-center gap-2">
																<Network className="h-4 w-4 text-secondary-400 dark:text-white flex-shrink-0" />
																<Link
																	to={`/docker/networks/${network.id}`}
																	className="text-sm font-medium text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 truncate"
																>
																	{network.name}
																</Link>
															</div>
														</td>
														<td className="px-4 py-2 whitespace-nowrap">
															<span className="inline-flex items-center px-2.5 py-0.5 rounded text-xs font-medium bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200">
																{network.driver}
															</span>
														</td>
														<td className="px-4 py-2 whitespace-nowrap text-center">
															<span className="inline-flex items-center px-2.5 py-0.5 rounded text-xs font-medium bg-secondary-100 text-secondary-800 dark:bg-secondary-700 dark:text-secondary-200">
																{network.scope}
															</span>
														</td>
														<td className="px-4 py-2 whitespace-nowrap text-center text-sm text-secondary-900 dark:text-white">
															{network.container_count > 0 ? (
																<span className="inline-flex items-center px-2.5 py-0.5 rounded text-xs font-medium bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200">
																	{network.container_count}
																</span>
															) : (
																<span className="text-secondary-400 dark:text-white">
																	0
																</span>
															)}
														</td>
														<td className="px-4 py-2 whitespace-nowrap text-center">
															<div className="flex items-center justify-center gap-1">
																{network.internal && (
																	<span
																		className="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium bg-orange-100 text-orange-800 dark:bg-orange-900 dark:text-orange-200"
																		title="Internal"
																	>
																		I
																	</span>
																)}
																{network.ipv6_enabled && (
																	<span
																		className="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium bg-purple-100 text-purple-800 dark:bg-purple-900 dark:text-purple-200"
																		title="IPv6 Enabled"
																	>
																		6
																	</span>
																)}
																{network.ingress && (
																	<span
																		className="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium bg-yellow-100 text-yellow-800 dark:bg-yellow-900 dark:text-yellow-200"
																		title="Swarm Ingress"
																	>
																		S
																	</span>
																)}
																{!network.internal &&
																	!network.ipv6_enabled &&
																	!network.ingress && (
																		<span className="text-secondary-400 dark:text-white text-xs">
																			-
																		</span>
																	)}
															</div>
														</td>
														<td className="px-4 py-2 whitespace-nowrap">
															<Link
																to={`/hosts/${network.host_id}`}
																className="text-sm text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300"
															>
																{network.hosts?.friendly_name ||
																	network.hosts?.hostname ||
																	"Unknown"}
															</Link>
														</td>
														<td className="px-4 py-2 whitespace-nowrap text-center">
															<div className="flex items-center justify-center gap-2">
																<Link
																	to={`/docker/networks/${network.id}`}
																	className="text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 inline-flex items-center gap-1"
																	title="View details"
																>
																	<ExternalLink className="h-4 w-4" />
																</Link>
																<button
																	type="button"
																	onClick={() => setDeleteNetworkModal(network)}
																	className="text-red-600 hover:text-red-900 dark:text-red-400 dark:hover:text-red-300"
																	title="Delete from inventory"
																>
																	<Trash2 className="h-4 w-4" />
																</button>
															</div>
														</td>
													</tr>
												))}
											</tbody>
										</table>
									</TableShell>
								</>
							))}
					</div>
					<ScrollFades scrollerRef={tabScrollerRef} />
				</div>
			</div>

			{/* Delete Container Modal */}

			{/* Delete Container Modal */}
			{deleteContainerModal && (
				<ModalPortal>
					<div className="fixed inset-0 bg-black bg-opacity-50 flex items-center justify-center z-[120]">
						<div
							ref={deleteContainerPanelRef}
							role="dialog"
							aria-modal="true"
							aria-labelledby="docker-delete-container-title"
							className="bg-white dark:bg-secondary-800 rounded-lg p-6 max-w-md w-full mx-4"
						>
							<div className="flex items-start mb-4">
								<div className="flex-shrink-0">
									<AlertTriangle className="h-6 w-6 text-red-600" />
								</div>
								<div className="ml-3 flex-1">
									<h3
										id="docker-delete-container-title"
										className="text-lg font-medium text-secondary-900 dark:text-white"
									>
										Delete Container
									</h3>
									<div className="mt-2 text-sm text-secondary-600 dark:text-white">
										<p className="mb-2">
											Are you sure you want to delete this container from the
											inventory?
										</p>
										<div className="bg-secondary-100 dark:bg-secondary-700 p-3 rounded-md">
											<p className="font-medium text-secondary-900 dark:text-white">
												{deleteContainerModal.name}
											</p>
											<p className="text-xs text-secondary-600 dark:text-white mt-1">
												Image: {deleteContainerModal.image_name}:
												{deleteContainerModal.image_tag}
											</p>
											<p className="text-xs text-secondary-600 dark:text-white">
												Host:{" "}
												{deleteContainerModal.host?.friendly_name || "Unknown"}
											</p>
										</div>
										<p className="mt-3 text-red-600 dark:text-red-400 font-medium">
											⚠️ This only removes the container from PatchMon's
											inventory. It does NOT stop or delete the actual Docker
											container on the host.
										</p>
									</div>
								</div>
							</div>
							<div className="mt-5 sm:mt-4 sm:flex sm:flex-row-reverse gap-3">
								<button
									type="button"
									onClick={() =>
										deleteContainerMutation.mutate(deleteContainerModal.id)
									}
									disabled={deleteContainerMutation.isPending}
									className="btn-danger w-full sm:w-auto disabled:opacity-50 disabled:cursor-not-allowed"
								>
									{deleteContainerMutation.isPending
										? "Deleting..."
										: "Delete from Inventory"}
								</button>
								<button
									ref={deleteContainerCancelRef}
									type="button"
									onClick={() => setDeleteContainerModal(null)}
									disabled={deleteContainerMutation.isPending}
									className="btn-outline mt-3 w-full sm:mt-0 sm:w-auto disabled:opacity-50 disabled:cursor-not-allowed"
								>
									Cancel
								</button>
							</div>
						</div>
					</div>
				</ModalPortal>
			)}

			{/* Delete Image Modal */}
			{deleteImageModal && (
				<ModalPortal>
					<div className="fixed inset-0 bg-black bg-opacity-50 flex items-center justify-center z-[120]">
						<div
							ref={deleteImagePanelRef}
							role="dialog"
							aria-modal="true"
							aria-labelledby="docker-delete-image-title"
							className="bg-white dark:bg-secondary-800 rounded-lg p-6 max-w-md w-full mx-4"
						>
							<div className="flex items-start mb-4">
								<div className="flex-shrink-0">
									<AlertTriangle className="h-6 w-6 text-red-600" />
								</div>
								<div className="ml-3 flex-1">
									<h3
										id="docker-delete-image-title"
										className="text-lg font-medium text-secondary-900 dark:text-white"
									>
										Delete Image
									</h3>
									<div className="mt-2 text-sm text-secondary-600 dark:text-white">
										<p className="mb-2">
											Are you sure you want to delete this image from the
											inventory?
										</p>
										<div className="bg-secondary-100 dark:bg-secondary-700 p-3 rounded-md">
											<p className="font-medium text-secondary-900 dark:text-white">
												{deleteImageModal.repository}:{deleteImageModal.tag}
											</p>
											<p className="text-xs text-secondary-600 dark:text-white mt-1">
												Source: {deleteImageModal.source}
											</p>
											<p className="text-xs text-secondary-600 dark:text-white">
												Containers using this:{" "}
												{deleteImageModal._count?.docker_containers || 0}
											</p>
										</div>
										{deleteImageModal._count?.docker_containers > 0 ? (
											<p className="mt-3 text-red-600 dark:text-red-400 font-medium">
												⚠️ Cannot delete: This image is in use by{" "}
												{deleteImageModal._count.docker_containers}{" "}
												container(s). Delete the containers first.
											</p>
										) : (
											<p className="mt-3 text-red-600 dark:text-red-400 font-medium">
												⚠️ This only removes the image from PatchMon's inventory.
												It does NOT delete the actual Docker image from hosts.
											</p>
										)}
									</div>
								</div>
							</div>
							<div className="mt-5 sm:mt-4 sm:flex sm:flex-row-reverse gap-3">
								<button
									type="button"
									onClick={() =>
										deleteImageMutation.mutate(deleteImageModal.id)
									}
									disabled={
										deleteImageMutation.isPending ||
										deleteImageModal._count?.docker_containers > 0
									}
									className="btn-danger w-full sm:w-auto disabled:opacity-50 disabled:cursor-not-allowed"
								>
									{deleteImageMutation.isPending
										? "Deleting..."
										: "Delete from Inventory"}
								</button>
								<button
									ref={deleteImageCancelRef}
									type="button"
									onClick={() => setDeleteImageModal(null)}
									disabled={deleteImageMutation.isPending}
									className="btn-outline mt-3 w-full sm:mt-0 sm:w-auto disabled:opacity-50 disabled:cursor-not-allowed"
								>
									Cancel
								</button>
							</div>
						</div>
					</div>
				</ModalPortal>
			)}

			{/* Delete Volume Modal */}
			{deleteVolumeModal && (
				<ModalPortal>
					<div className="fixed inset-0 bg-black bg-opacity-50 flex items-center justify-center z-[120]">
						<div
							ref={deleteVolumePanelRef}
							role="dialog"
							aria-modal="true"
							aria-labelledby="docker-delete-volume-title"
							className="bg-white dark:bg-secondary-800 rounded-lg p-6 max-w-md w-full mx-4"
						>
							<div className="flex items-start mb-4">
								<div className="flex-shrink-0">
									<AlertTriangle className="h-6 w-6 text-red-600" />
								</div>
								<div className="ml-3 flex-1">
									<h3
										id="docker-delete-volume-title"
										className="text-lg font-medium text-secondary-900 dark:text-white"
									>
										Delete Volume
									</h3>
									<div className="mt-2 text-sm text-secondary-600 dark:text-white">
										<p className="mb-2">
											Are you sure you want to delete this volume from the
											inventory?
										</p>
										<div className="bg-secondary-100 dark:bg-secondary-700 p-3 rounded-md">
											<p className="font-medium text-secondary-900 dark:text-white">
												{deleteVolumeModal.name}
											</p>
											<p className="text-xs text-secondary-600 dark:text-white mt-1">
												Driver: {deleteVolumeModal.driver}
											</p>
											<p className="text-xs text-secondary-600 dark:text-white">
												Host:{" "}
												{deleteVolumeModal.hosts?.friendly_name ||
													deleteVolumeModal.hosts?.hostname ||
													"Unknown"}
											</p>
											{deleteVolumeModal.ref_count > 0 && (
												<p className="text-xs text-secondary-600 dark:text-white">
													In use by: {deleteVolumeModal.ref_count} container
													{deleteVolumeModal.ref_count !== 1 ? "s" : ""}
												</p>
											)}
										</div>
										<p className="mt-3 text-red-600 dark:text-red-400 font-medium">
											⚠️ This only removes the volume from PatchMon's inventory.
											It does NOT delete the actual Docker volume from the host.
										</p>
									</div>
								</div>
							</div>
							<div className="mt-5 sm:mt-4 sm:flex sm:flex-row-reverse gap-3">
								<button
									type="button"
									onClick={() =>
										deleteVolumeMutation.mutate(deleteVolumeModal.id)
									}
									disabled={deleteVolumeMutation.isPending}
									className="btn-danger w-full sm:w-auto disabled:opacity-50 disabled:cursor-not-allowed"
								>
									{deleteVolumeMutation.isPending
										? "Deleting..."
										: "Delete from Inventory"}
								</button>
								<button
									ref={deleteVolumeCancelRef}
									type="button"
									onClick={() => setDeleteVolumeModal(null)}
									disabled={deleteVolumeMutation.isPending}
									className="btn-outline mt-3 w-full sm:mt-0 sm:w-auto disabled:opacity-50 disabled:cursor-not-allowed"
								>
									Cancel
								</button>
							</div>
						</div>
					</div>
				</ModalPortal>
			)}

			{/* Delete Network Modal */}
			{deleteNetworkModal && (
				<ModalPortal>
					<div className="fixed inset-0 bg-black bg-opacity-50 flex items-center justify-center z-[120]">
						<div
							ref={deleteNetworkPanelRef}
							role="dialog"
							aria-modal="true"
							aria-labelledby="docker-delete-network-title"
							className="bg-white dark:bg-secondary-800 rounded-lg p-6 max-w-md w-full mx-4"
						>
							<div className="flex items-start mb-4">
								<div className="flex-shrink-0">
									<AlertTriangle className="h-6 w-6 text-red-600" />
								</div>
								<div className="ml-3 flex-1">
									<h3
										id="docker-delete-network-title"
										className="text-lg font-medium text-secondary-900 dark:text-white"
									>
										Delete Network
									</h3>
									<div className="mt-2 text-sm text-secondary-600 dark:text-white">
										<p className="mb-2">
											Are you sure you want to delete this network from the
											inventory?
										</p>
										<div className="bg-secondary-100 dark:bg-secondary-700 p-3 rounded-md">
											<p className="font-medium text-secondary-900 dark:text-white">
												{deleteNetworkModal.name}
											</p>
											<p className="text-xs text-secondary-600 dark:text-white mt-1">
												Driver: {deleteNetworkModal.driver}
											</p>
											<p className="text-xs text-secondary-600 dark:text-white">
												Scope: {deleteNetworkModal.scope}
											</p>
											<p className="text-xs text-secondary-600 dark:text-white">
												Host:{" "}
												{deleteNetworkModal.hosts?.friendly_name ||
													deleteNetworkModal.hosts?.hostname ||
													"Unknown"}
											</p>
											{deleteNetworkModal.container_count > 0 && (
												<p className="text-xs text-secondary-600 dark:text-white">
													Connected containers:{" "}
													{deleteNetworkModal.container_count}
												</p>
											)}
										</div>
										<p className="mt-3 text-red-600 dark:text-red-400 font-medium">
											⚠️ This only removes the network from PatchMon's inventory.
											It does NOT delete the actual Docker network from the
											host.
										</p>
									</div>
								</div>
							</div>
							<div className="mt-5 sm:mt-4 sm:flex sm:flex-row-reverse gap-3">
								<button
									type="button"
									onClick={() =>
										deleteNetworkMutation.mutate(deleteNetworkModal.id)
									}
									disabled={deleteNetworkMutation.isPending}
									className="btn-danger w-full sm:w-auto disabled:opacity-50 disabled:cursor-not-allowed"
								>
									{deleteNetworkMutation.isPending
										? "Deleting..."
										: "Delete from Inventory"}
								</button>
								<button
									ref={deleteNetworkCancelRef}
									type="button"
									onClick={() => setDeleteNetworkModal(null)}
									disabled={deleteNetworkMutation.isPending}
									className="btn-outline mt-3 w-full sm:mt-0 sm:w-auto disabled:opacity-50 disabled:cursor-not-allowed"
								>
									Cancel
								</button>
							</div>
						</div>
					</div>
				</ModalPortal>
			)}
		</div>
	);
};

/* ───────────────── Stacks View ───────────────── */

function StacksView({ containers, getStatusBadge }) {
	const [expandedStack, setExpandedStack] = useState(null);

	const stacksMap = new Map();
	const standaloneContainers = [];

	for (const container of containers) {
		const project = container.labels?.["com.docker.compose.project"];
		if (project) {
			if (!stacksMap.has(project)) {
				stacksMap.set(project, []);
			}
			stacksMap.get(project).push(container);
		} else {
			standaloneContainers.push(container);
		}
	}

	const stacks = Array.from(stacksMap.entries()).sort((a, b) =>
		a[0].localeCompare(b[0]),
	);

	if (stacks.length === 0 && standaloneContainers.length === 0) {
		return (
			<div className="text-center py-12">
				<Layers className="h-12 w-12 text-secondary-400 mx-auto mb-3" />
				<p className="text-secondary-500 dark:text-white">
					No Docker Compose stacks found
				</p>
				<p className="text-xs text-secondary-400 mt-1">
					Containers started with docker-compose will appear here
				</p>
			</div>
		);
	}

	return (
		<>
			<div className="flex items-center gap-4 text-sm text-secondary-500 dark:text-white mb-4">
				<span>
					{stacks.length} stack{stacks.length !== 1 ? "s" : ""}
				</span>
				<span>
					{containers.length} container{containers.length !== 1 ? "s" : ""}
				</span>
				{standaloneContainers.length > 0 && (
					<span>{standaloneContainers.length} standalone</span>
				)}
			</div>

			{/* Desktop table */}
			<TableShell flow className="hidden md:block">
				<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
					<thead className="bg-secondary-50 dark:bg-secondary-700">
						<tr>
							<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white w-8" />
							<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
								Stack Name
							</th>
							<th className="px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
								Host
							</th>
							<th className="px-4 py-2 text-center text-xs font-medium text-secondary-500 dark:text-white">
								Services
							</th>
							<th className="px-4 py-2 text-center text-xs font-medium text-secondary-500 dark:text-white">
								Status
							</th>
						</tr>
					</thead>
					<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
						{stacks.map(([stackName, stackContainers]) => {
							const isExpanded = expandedStack === stackName;
							const runningCount = stackContainers.filter(
								(c) => c.state === "running",
							).length;
							const totalCount = stackContainers.length;
							const allRunning = runningCount === totalCount;
							const hostName =
								stackContainers[0]?.host?.friendly_name ||
								stackContainers[0]?.host?.hostname ||
								"Unknown";
							const hostId = stackContainers[0]?.host_id;

							return (
								<Fragment key={stackName}>
									<tr
										onClick={() =>
											setExpandedStack(isExpanded ? null : stackName)
										}
										className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors cursor-pointer"
									>
										<td className="px-4 py-2 whitespace-nowrap">
											<ChevronRight
												className={`h-4 w-4 text-secondary-400 transition-transform ${isExpanded ? "rotate-90" : ""}`}
											/>
										</td>
										<td className="px-4 py-2 whitespace-nowrap">
											<div className="flex items-center gap-2">
												<Layers className="h-4 w-4 text-secondary-400 dark:text-white flex-shrink-0" />
												<span className="text-sm font-medium text-secondary-900 dark:text-white">
													{stackName}
												</span>
											</div>
										</td>
										<td className="px-4 py-2 whitespace-nowrap">
											{hostId ? (
												<Link
													to={`/hosts/${hostId}`}
													className="text-sm text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300"
													onClick={(e) => e.stopPropagation()}
												>
													{hostName}
												</Link>
											) : (
												<span className="text-sm text-secondary-600 dark:text-secondary-400">
													{hostName}
												</span>
											)}
										</td>
										<td className="px-4 py-2 whitespace-nowrap text-center">
											<span className="text-sm text-secondary-600 dark:text-secondary-400">
												{totalCount} service{totalCount !== 1 ? "s" : ""}
											</span>
										</td>
										<td className="px-4 py-2 whitespace-nowrap text-center">
											<span
												className={`inline-flex items-center px-2.5 py-0.5 rounded text-xs font-medium ${allRunning ? "bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200" : "bg-yellow-100 text-yellow-800 dark:bg-yellow-900 dark:text-yellow-200"}`}
											>
												{runningCount}/{totalCount} running
											</span>
										</td>
									</tr>
									{isExpanded && (
										<tr>
											<td colSpan={5} className="p-0">
												<TableShell
													unbounded
													className="bg-secondary-50 dark:bg-secondary-700/30 border-t border-secondary-200 dark:border-secondary-600"
												>
													<table className="min-w-full">
														<tbody className="divide-y divide-secondary-100 dark:divide-secondary-700">
															{stackContainers.map((container) => (
																<tr
																	key={container.id}
																	className="hover:bg-secondary-100 dark:hover:bg-secondary-700/50 transition-colors"
																>
																	<td className="w-8" />
																	<td className="px-4 py-2 whitespace-nowrap">
																		<div className="flex items-center gap-2 pl-6">
																			<Container className="h-3.5 w-3.5 text-secondary-400 flex-shrink-0" />
																			<Link
																				to={`/docker/containers/${container.id}`}
																				className="text-sm text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300"
																			>
																				{container.labels?.[
																					"com.docker.compose.service"
																				] || container.name}
																			</Link>
																		</div>
																	</td>
																	<td className="px-4 py-2 whitespace-nowrap">
																		<span className="text-sm text-secondary-500 dark:text-secondary-400 font-mono">
																			{container.image_name}:
																			{container.image_tag}
																		</span>
																	</td>
																	<td />
																	<td className="px-4 py-2 whitespace-nowrap text-center">
																		{getStatusBadge(container.state)}
																	</td>
																</tr>
															))}
														</tbody>
													</table>
												</TableShell>
											</td>
										</tr>
									)}
								</Fragment>
							);
						})}
						{standaloneContainers.length > 0 && (
							<>
								<tr>
									<td
										colSpan={5}
										className="px-4 py-2 bg-secondary-100 dark:bg-secondary-700"
									>
										<span className="text-xs font-medium text-secondary-500 dark:text-secondary-400 uppercase tracking-wider">
											Standalone Containers ({standaloneContainers.length})
										</span>
									</td>
								</tr>
								{standaloneContainers.map((container) => (
									<tr
										key={container.id}
										className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors"
									>
										<td className="w-8" />
										<td className="px-4 py-2 whitespace-nowrap">
											<div className="flex items-center gap-2">
												<Container className="h-4 w-4 text-secondary-400 dark:text-white flex-shrink-0" />
												<Link
													to={`/docker/containers/${container.id}`}
													className="text-sm font-medium text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300"
												>
													{container.name}
												</Link>
											</div>
										</td>
										<td className="px-4 py-2 whitespace-nowrap">
											{container.host_id ? (
												<Link
													to={`/hosts/${container.host_id}`}
													className="text-sm text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300"
												>
													{container.host?.friendly_name ||
														container.host?.hostname ||
														"Unknown"}
												</Link>
											) : (
												<span className="text-sm text-secondary-600 dark:text-secondary-400">
													Unknown
												</span>
											)}
										</td>
										<td />
										<td className="px-4 py-2 whitespace-nowrap text-center">
											{getStatusBadge(container.state)}
										</td>
									</tr>
								))}
							</>
						)}
					</tbody>
				</table>
			</TableShell>

			{/* Mobile cards */}
			<div className="md:hidden space-y-3 pb-4">
				{stacks.map(([stackName, stackContainers]) => {
					const isExpanded = expandedStack === stackName;
					const runningCount = stackContainers.filter(
						(c) => c.state === "running",
					).length;
					const totalCount = stackContainers.length;
					const allRunning = runningCount === totalCount;
					const hostName =
						stackContainers[0]?.host?.friendly_name ||
						stackContainers[0]?.host?.hostname ||
						"Unknown";

					return (
						<div key={stackName} className="card p-4 space-y-3">
							<button
								type="button"
								onClick={() => setExpandedStack(isExpanded ? null : stackName)}
								className="flex items-center gap-3 w-full text-left"
							>
								<ChevronRight
									className={`h-4 w-4 text-secondary-400 transition-transform flex-shrink-0 ${isExpanded ? "rotate-90" : ""}`}
								/>
								<Layers className="h-5 w-5 text-secondary-400 flex-shrink-0" />
								<span className="text-base font-semibold text-secondary-900 dark:text-white truncate">
									{stackName}
								</span>
							</button>
							<div className="flex items-center gap-2">
								<span
									className={`inline-flex items-center px-2.5 py-0.5 rounded text-xs font-medium ${allRunning ? "bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200" : "bg-yellow-100 text-yellow-800 dark:bg-yellow-900 dark:text-yellow-200"}`}
								>
									{runningCount}/{totalCount} running
								</span>
							</div>
							<div className="space-y-2 pt-2 border-t border-secondary-200 dark:border-secondary-600">
								<div className="text-sm">
									<span className="text-secondary-500 dark:text-white">
										Host:{" "}
									</span>
									<span className="text-secondary-900 dark:text-white">
										{hostName}
									</span>
								</div>
								<div className="text-sm">
									<span className="text-secondary-500 dark:text-white">
										Services:{" "}
									</span>
									<span className="text-secondary-900 dark:text-white">
										{totalCount}
									</span>
								</div>
							</div>
							{isExpanded && (
								<div className="pt-2 border-t border-secondary-200 dark:border-secondary-600 space-y-2">
									{stackContainers.map((container) => (
										<div
											key={container.id}
											className="flex items-center justify-between pl-4"
										>
											<Link
												to={`/docker/containers/${container.id}`}
												className="text-sm text-primary-600 dark:text-primary-400 hover:text-primary-900 dark:hover:text-primary-300 truncate"
											>
												{container.labels?.["com.docker.compose.service"] ||
													container.name}
											</Link>
											{getStatusBadge(container.state)}
										</div>
									))}
								</div>
							)}
						</div>
					);
				})}
				{standaloneContainers.length > 0 &&
					standaloneContainers.map((container) => (
						<div key={container.id} className="card p-4 space-y-2">
							<div className="flex items-center justify-between">
								<Link
									to={`/docker/containers/${container.id}`}
									className="text-sm font-medium text-primary-600 dark:text-primary-400"
								>
									{container.name}
								</Link>
								{getStatusBadge(container.state)}
							</div>
						</div>
					))}
			</div>
		</>
	);
}

export default Docker;

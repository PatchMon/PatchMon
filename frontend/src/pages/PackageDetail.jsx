import {
	keepPreviousData,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import {
	AlertTriangle,
	ArrowLeft,
	Calendar,
	CheckSquare,
	ChevronRight,
	Download,
	History,
	Info,
	Package,
	RefreshCw,
	RotateCcw,
	Search,
	Server,
	Shield,
	Square,
	Wrench,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import CountUp from "../components/glass/CountUp";
import { useGlassSegmented } from "../components/glass/useGlassSegmented";
import PageHeader, { HeaderIconButton } from "../components/layout/PageHeader";
import PatchWizard from "../components/PatchWizard";
import MobileSelectAll from "../components/ui/MobileSelectAll";
import TableShell from "../components/ui/TableShell";
import Toggle from "../components/ui/Toggle";
import Tooltip from "../components/ui/Tooltip";
import { useAuth } from "../contexts/AuthContext";
import { useToast } from "../contexts/ToastContext";
import {
	BrewStatusBadges,
	HomepageLink,
	MacPackageSourceBadge,
	MacPackageSourceIcon,
	PossibleAppStoreUpdate,
} from "../ee/macos/MacPackageSourceBadge";
import {
	APP_STORE_PATCH_NOTE,
	firstMacHostRow,
	macRowSource,
} from "../ee/macos/macosAgent";
import { useClientMode } from "../ee/msp/useClientMode";
import { usePageRefresh } from "../hooks/usePageRefresh";
import { formatRelativeTime, packagesAPI } from "../utils/api";
import { patchRunsToast } from "../utils/patchingApi";
import {
	isPacmanHost,
	PACMAN_SELECTED_PATCH_UNSUPPORTED,
} from "../utils/patchSupport";

import {
	hostOsType,
	isBlockedUpdateReason,
	isPendingRestart,
	isWindowsOs,
	RESTART_REQUIRED_BADGE,
	windowsBadges,
	windowsPatchInfo,
	windowsSourceLabel,
} from "../utils/windowsPatching";

function formatRepoName(name) {
	if (!name) return "-";
	if (name.startsWith("deb-src-")) return name.slice(8);
	if (name.startsWith("deb-")) return name.slice(4);
	return name;
}

const isWindowsHost = (host) => isWindowsOs(hostOsType(host));

const isHostPatchable = (host) => {
	if (isPacmanHost(host)) return false;
	return isWindowsHost(host)
		? windowsPatchInfo(host).patchable
		: !!host.needsUpdate;
};

const WindowsBadges = ({ host }) => {
	if (!isWindowsHost(host)) return null;
	const badges = windowsBadges(windowsPatchInfo(host)).filter(
		(b) => b.key !== "not-patchable" && b.key !== "security",
	);
	return badges.map((b) => (
		<span key={b.key} className={`${b.className} w-fit`} title={b.title}>
			{b.label}
		</span>
	));
};

const SourceCell = ({ host }) => {
	if (isWindowsHost(host)) {
		const info = windowsPatchInfo(host);
		const label = windowsSourceLabel(info);
		if (label) {
			return (
				<span className="badge-secondary text-xs" title={info.reasonText}>
					{label}
				</span>
			);
		}
	}
	if (host.sourceRepoName) {
		return (
			<span className="badge-secondary text-xs">
				{formatRepoName(host.sourceRepoName)}
			</span>
		);
	}
	return null;
};

const UpToDateBadge = ({ host, className = "" }) =>
	isPendingRestart(host) ? (
		<span
			className={`${RESTART_REQUIRED_BADGE.className} ${className}`}
			title={RESTART_REQUIRED_BADGE.title}
		>
			{RESTART_REQUIRED_BADGE.label}
		</span>
	) : (
		<span className={`badge-success ${className}`}>Up to date</span>
	);

const NotPatchableTag = ({ host }) => {
	if (isPacmanHost(host) && host.needsUpdate) {
		return (
			<Tooltip content={PACMAN_SELECTED_PATCH_UNSUPPORTED}>
				<span
					// biome-ignore lint/a11y/noNoninteractiveTabindex: focus opens the explanation for keyboard users
					tabIndex={0}
					className="badge-secondary w-fit"
				>
					Patch all only
				</span>
			</Tooltip>
		);
	}
	if (!isWindowsHost(host) || !host.needsUpdate) return null;
	const info = windowsPatchInfo(host);
	if (info.patchable || isBlockedUpdateReason(info.reason)) return null;
	return (
		<span className="badge-secondary w-fit" title={info.reasonText}>
			Not patchable
		</span>
	);
};

const PackageNotFound = () => (
	<div className="card p-6">
		<div className="text-center py-8">
			<Package className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
			<p className="text-secondary-500 dark:text-white">Package not found</p>
			<p className="text-sm text-secondary-400 dark:text-white mt-2">
				This package is not in the package inventory. For example, Windows
				updates leave the inventory once they are installed.
			</p>
			<Link
				to="/packages"
				className="btn-outline inline-flex items-center gap-2 mt-6 min-h-[44px]"
			>
				<ArrowLeft className="h-4 w-4" />
				Back to Packages
			</Link>
		</div>
	</div>
);

const PackageDetail = () => {
	const { packageId } = useParams();
	const decodedPackageId = packageId ?? "";
	const navigate = useNavigate();
	const queryClient = useQueryClient();
	const toast = useToast();
	const { canManagePatching, canViewHosts } = useAuth();
	const clientMode = useClientMode();
	const [activeTab, setActiveTab] = useState("hosts");
	const tabSegment = useGlassSegmented([activeTab]);
	const [searchTerm, setSearchTerm] = useState("");
	const [currentPage, setCurrentPage] = useState(1);
	const [pageSize, setPageSize] = useState(25);
	const [onlyPending, setOnlyPending] = useState(true);
	const [selectedHostIds, setSelectedHostIds] = useState(new Set());
	const [showMultiHostModal, setShowMultiHostModal] = useState(false);
	const [patchConfirmTarget, setPatchConfirmTarget] = useState(null); // { hostId, hostName, packageName }
	// Tracks which single-host patch is currently in flight so only that row
	// shows "Queuing…" / is disabled. Mutation.isPending alone is shared across
	// every row and would disable the whole table on a single click.
	const [patchingHostId, setPatchingHostId] = useState(null);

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

	// Shared post-submit handler for both per-host and multi-host wizards.
	// The wizard owns the server call; we only deal with UX after.
	const handlePatchWizardSuccess = (mode, info) => {
		setPatchConfirmTarget(null);
		setSelectedHostIds(new Set());
		setShowMultiHostModal(false);
		setPatchingHostId(null);
		queryClient.invalidateQueries({
			queryKey: ["package", decodedPackageId],
		});
		queryClient.invalidateQueries({
			queryKey: ["package-hosts", decodedPackageId],
		});
		queryClient.invalidateQueries({ queryKey: ["patching-dashboard"] });
		queryClient.invalidateQueries({ queryKey: ["patching-runs"] });
		const runs = info?.runs || [];
		if (mode === "approval") {
			toast.success(
				runs.length === 1
					? "Submitted 1 run for approval"
					: `Submitted ${runs.length} runs for approval`,
			);
			return;
		}
		const immediate = runs.filter((r) => r.immediate);
		if (mode === "patch" && !info?.deferred && immediate.length === 1) {
			navigate(`/patching/runs/${immediate[0].runId}`);
			return;
		}
		if (runs.length > 0) {
			const t = patchRunsToast(runs);
			toast[t.type](t.message);
		}
	};

	// Fetch package details
	const {
		data: packageData,
		isLoading: isLoadingPackage,
		error: packageError,
		refetch: refetchPackage,
	} = useQuery({
		queryKey: ["package", decodedPackageId],
		queryFn: () =>
			packagesAPI.getById(decodedPackageId).then((res) => res.data),
		enabled: !!decodedPackageId,
		retry: (count, err) => err?.response?.status !== 404 && count < 1,
	});

	// Fetch hosts that have this package (backend filters by search, paginates)
	const {
		data: hostsData,
		isLoading: isLoadingHosts,
		error: hostsError,
	} = useQuery({
		queryKey: [
			"package-hosts",
			decodedPackageId,
			debouncedSearch,
			currentPage,
			pageSize,
			onlyPending,
		],
		queryFn: () =>
			packagesAPI
				.getHosts(decodedPackageId, {
					search: debouncedSearch,
					page: currentPage,
					limit: pageSize,
					...(onlyPending ? { needsUpdate: true } : {}),
				})
				.then((res) => res.data),
		placeholderData: keepPreviousData,
		enabled: !!decodedPackageId,
	});

	// Fetch package activity (completed patch runs where this package was upgraded)
	const { data: activityData } = useQuery({
		queryKey: ["package-activity", decodedPackageId],
		queryFn: () => packagesAPI.getActivity(decodedPackageId, { limit: 50 }),
		staleTime: 60 * 1000,
		enabled: !!decodedPackageId && activeTab === "activity",
	});

	const hosts = hostsData?.hosts || [];
	const showSource = !clientMode || hosts.some(isWindowsHost);
	const activities = activityData?.activities || [];
	const pagination = hostsData?.pagination || {};
	const totalPages = pagination.pages ?? 1;

	const patchableOnPage = useMemo(() => hosts.filter(isHostPatchable), [hosts]);

	const allOnPageSelected =
		patchableOnPage.length > 0 &&
		patchableOnPage.every((h) => selectedHostIds.has(h.hostId));
	const someOnPageSelected = patchableOnPage.some((h) =>
		selectedHostIds.has(h.hostId),
	);

	// Reset to first page when the search changes
	// biome-ignore lint/correctness/useExhaustiveDependencies: intentionally reset when the debounced search changes
	useEffect(() => {
		setCurrentPage(1);
	}, [debouncedSearch]);

	// Reset selection when filter / search / page changes - the visible set changed
	// biome-ignore lint/correctness/useExhaustiveDependencies: intentionally reset when these change
	useEffect(() => {
		setSelectedHostIds(new Set());
	}, [debouncedSearch, currentPage, pageSize, onlyPending, decodedPackageId]);

	const toggleHost = (hostId) => {
		setSelectedHostIds((prev) => {
			const next = new Set(prev);
			if (next.has(hostId)) next.delete(hostId);
			else next.add(hostId);
			return next;
		});
	};

	const toggleAllOnPage = () => {
		setSelectedHostIds((prev) => {
			const next = new Set(prev);
			if (allOnPageSelected) {
				for (const h of patchableOnPage) next.delete(h.hostId);
			} else {
				for (const h of patchableOnPage) next.add(h.hostId);
			}
			return next;
		});
	};

	const handleHostClick = (hostId) => {
		if (clientMode && !canViewHosts()) return;
		navigate(`/hosts/${hostId}`);
	};

	const packageRefreshKeys = useMemo(
		() => [
			["package", decodedPackageId],
			["package-hosts", decodedPackageId],
			["package-activity", decodedPackageId],
		],
		[decodedPackageId],
	);
	const { refresh: handleRefresh, isRefreshing } =
		usePageRefresh(packageRefreshKeys);

	if (isLoadingPackage) {
		return (
			<div className="flex items-center justify-center h-64">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	}

	if (packageError?.response?.status === 404) {
		return <PackageNotFound />;
	}

	if (packageError) {
		return (
			<div className="space-y-6">
				<div className="bg-danger-50 border border-danger-200 rounded-md p-4">
					<div className="flex">
						<AlertTriangle className="h-5 w-5 text-danger-400" />
						<div className="ml-3">
							<h3 className="text-sm font-medium text-danger-800">
								Error loading package
							</h3>
							<p className="text-sm text-danger-700 mt-1">
								{packageError.message || "Failed to load package details"}
							</p>
							<button
								type="button"
								onClick={() => refetchPackage()}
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

	if (!packageData) {
		return <PackageNotFound />;
	}

	const pkg = packageData;
	const stats = packageData.stats || {};

	return (
		<div className="space-y-4 sm:space-y-6">
			<PageHeader
				title={pkg.name}
				actions={
					<HeaderIconButton
						icon={RefreshCw}
						label="Refresh package data"
						onClick={() => handleRefresh()}
						disabled={isRefreshing}
						spinning={isRefreshing}
					/>
				}
			/>

			<div className="flex items-center gap-2 sm:gap-3 flex-wrap">
				<button
					type="button"
					onClick={() => navigate("/packages")}
					className="flex items-center gap-2 text-secondary-600 hover:text-secondary-900 dark:text-white dark:hover:text-white transition-colors text-sm sm:text-base"
				>
					<ArrowLeft className="h-4 w-4" />
					<span className="hidden sm:inline">Back to Packages</span>
					<span className="sm:hidden">Back</span>
				</button>
				<ChevronRight className="h-4 w-4 text-secondary-400 hidden sm:block" />
				<MacPackageSourceIcon
					pkg={pkg}
					hostRow={firstMacHostRow(packageData.host_packages)}
					className="h-6 w-6"
				/>
				<h1 className="text-lg sm:text-xl font-semibold text-secondary-900 dark:text-white truncate">
					{pkg.name}
				</h1>
				<MacPackageSourceBadge
					pkg={pkg}
					hostRow={firstMacHostRow(packageData.host_packages)}
				/>
				<BrewStatusBadges
					pkg={pkg}
					hostRow={firstMacHostRow(packageData.host_packages)}
					interactive
				/>
				{stats.updatesNeeded > 0 ? (
					stats.securityUpdates > 0 ? (
						<span className="badge-danger flex items-center gap-1">
							<Shield className="h-3 w-3" />
							Security Update Available
						</span>
					) : (
						<span className="badge-warning">Update Available</span>
					)
				) : (packageData.host_packages || []).some(isPendingRestart) ? (
					<span
						className={RESTART_REQUIRED_BADGE.className}
						title={RESTART_REQUIRED_BADGE.title}
					>
						{RESTART_REQUIRED_BADGE.label}
					</span>
				) : (
					<span className="badge-success">Up to date</span>
				)}
			</div>

			{/* Package Stats Cards */}
			<div className="motion-stagger grid grid-cols-2 lg:grid-cols-4 gap-4">
				{/* Latest Version */}
				<div className="card p-4">
					<div className="flex items-center">
						<Download className="h-5 w-5 text-primary-600 mr-2 flex-shrink-0" />
						<div className="min-w-0 flex-1">
							<p className="text-sm text-secondary-500 dark:text-white">
								Latest Version
							</p>
							<p className="text-xl font-semibold text-secondary-900 dark:text-white truncate">
								{pkg.latest_version || "Unknown"}
							</p>
						</div>
					</div>
				</div>

				{/* Updated Date */}
				<div className="card p-4">
					<div className="flex items-center">
						<Calendar className="h-5 w-5 text-primary-600 mr-2 flex-shrink-0" />
						<div className="min-w-0 flex-1">
							<p className="text-sm text-secondary-500 dark:text-white">
								Updated
							</p>
							<p className="text-xl font-semibold text-secondary-900 dark:text-white">
								{pkg.updated_at ? formatRelativeTime(pkg.updated_at) : "Never"}
							</p>
						</div>
					</div>
				</div>

				{/* Hosts with this Package */}
				<div className="card p-4">
					<div className="flex items-center">
						<Server className="h-5 w-5 text-primary-600 mr-2 flex-shrink-0" />
						<div className="min-w-0 flex-1">
							<p className="text-sm text-secondary-500 dark:text-white">
								Hosts with Package
							</p>
							<p className="text-xl font-semibold text-secondary-900 dark:text-white">
								<CountUp value={stats.totalInstalls || 0} />
							</p>
						</div>
					</div>
				</div>

				{/* Up to Date */}
				<div className="card p-4">
					<div className="flex items-center">
						<Shield className="h-5 w-5 text-success-600 mr-2 flex-shrink-0" />
						<div className="min-w-0 flex-1">
							<p className="text-sm text-secondary-500 dark:text-white">
								Up to date
							</p>
							<p className="text-xl font-semibold text-secondary-900 dark:text-white">
								<CountUp
									value={
										(stats.totalInstalls || 0) - (stats.updatesNeeded || 0)
									}
								/>
							</p>
						</div>
					</div>
				</div>
			</div>

			{/* Source Repositories */}
			{!clientMode && pkg.sourceRepos?.length > 0 && (
				<div className="card p-4">
					<h3 className="text-sm font-medium text-secondary-500 dark:text-secondary-400 mb-2">
						Source Repositories
					</h3>
					<div className="flex flex-wrap gap-2">
						{pkg.sourceRepos.map((repo) => (
							<button
								key={repo.repoId}
								type="button"
								onClick={() => navigate(`/repositories/${repo.repoId}`)}
								className="badge-secondary hover:text-primary-600 dark:hover:text-primary-400 cursor-pointer"
								title={repo.repoUrl}
							>
								{formatRepoName(repo.repoName)}
							</button>
						))}
					</div>
				</div>
			)}

			{/* Description */}
			{clientMode ? (
				<div className="empty:hidden">
					<HomepageLink
						pkg={pkg}
						hostRow={firstMacHostRow(packageData.host_packages)}
						variant="button"
					/>
				</div>
			) : (
				<div className="card p-4">
					<h4 className="text-sm font-medium text-secondary-600 dark:text-white mb-3 flex items-center gap-2">
						Description
						<div className="relative group">
							<Info className="dark:text-white" />
							<div className="absolute left-full top-1/2 -translate-y-1/2 ml-2 hidden group-hover:block w-max max-w-xs px-2 py-1 bg-secondary-900 text-white text-xs rounded shadow-lg z-[100]">
								The description was pulled directly from the host package
								manager.
							</div>
						</div>
					</h4>
					<p className="text-sm text-secondary-600 dark:text-white">
						{pkg.description || "No description available."}
					</p>
					<div className="mt-2 empty:hidden">
						<HomepageLink
							pkg={pkg}
							hostRow={firstMacHostRow(packageData.host_packages)}
							variant="button"
						/>
					</div>
				</div>
			)}

			{/* Hosts / Activity Tabs */}
			<div className="card">
				<div className="border-b border-secondary-200 dark:border-secondary-600">
					<nav
						ref={tabSegment.ref}
						className="glass-segmented -mb-px flex"
						data-variant="underline"
						aria-label="Tabs"
					>
						{tabSegment.indicator}
						<button
							type="button"
							onClick={() => setActiveTab("hosts")}
							data-active={activeTab === "hosts"}
							className={`flex items-center gap-2 py-4 px-6 border-b-2 font-medium text-sm transition-colors ${
								activeTab === "hosts"
									? "border-primary-500 text-primary-600 dark:text-primary-400"
									: "border-transparent text-secondary-500 hover:text-secondary-700 dark:text-white dark:hover:text-primary-400"
							}`}
						>
							<Server className="h-4 w-4" />
							Hosts
						</button>
						<button
							type="button"
							onClick={() => setActiveTab("activity")}
							data-active={activeTab === "activity"}
							className={`flex items-center gap-2 py-4 px-6 border-b-2 font-medium text-sm transition-colors ${
								activeTab === "activity"
									? "border-primary-500 text-primary-600 dark:text-primary-400"
									: "border-transparent text-secondary-500 hover:text-secondary-700 dark:text-white dark:hover:text-primary-400"
							}`}
						>
							<History className="h-4 w-4" />
							Activity
						</button>
					</nav>
				</div>

				{activeTab === "hosts" && (
					<>
						<div className="px-4 sm:px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex flex-col sm:flex-row sm:items-center gap-3">
							{/* Search */}
							<div className="relative flex-1 min-w-0">
								<Search className="absolute left-3 top-1/2 transform -translate-y-1/2 h-4 w-4 text-secondary-400" />
								<input
									type="text"
									placeholder="Search hosts..."
									value={searchTerm}
									onChange={(e) => setSearchTerm(e.target.value)}
									className="w-full pl-10 pr-4 py-2 border border-secondary-300 dark:border-secondary-600 rounded-md focus:ring-2 focus:ring-primary-500 focus:border-transparent bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white placeholder-secondary-500 dark:placeholder-secondary-400 text-sm sm:text-base"
								/>
							</div>
							{/* Only pending update filter */}
							<Toggle
								checked={onlyPending}
								onChange={(value) => {
									setOnlyPending(value);
									setCurrentPage(1);
								}}
								label="Only pending update"
								size="sm"
								className="whitespace-nowrap"
							/>
							{/* Patch selected button */}
							{canManagePatching() && selectedHostIds.size > 0 && (
								<button
									type="button"
									onClick={() => setShowMultiHostModal(true)}
									className="btn-primary inline-flex items-center gap-2 whitespace-nowrap"
									title={`Patch ${selectedHostIds.size} selected host(s) with ${pkg.name}`}
								>
									<Wrench className="h-4 w-4" />
									Patch selected ({selectedHostIds.size})
								</button>
							)}
						</div>

						<div className="overflow-x-auto">
							{isLoadingHosts ? (
								<div className="flex items-center justify-center h-32">
									<RefreshCw className="h-6 w-6 animate-spin text-primary-600" />
								</div>
							) : hostsError ? (
								<div className="p-6">
									<div className="bg-danger-50 border border-danger-200 rounded-md p-4">
										<div className="flex">
											<AlertTriangle className="h-5 w-5 text-danger-400" />
											<div className="ml-3">
												<h3 className="text-sm font-medium text-danger-800">
													Error loading hosts
												</h3>
												<p className="text-sm text-danger-700 mt-1">
													{hostsError.message || "Failed to load hosts"}
												</p>
											</div>
										</div>
									</div>
								</div>
							) : hosts.length === 0 ? (
								<div className="text-center py-8">
									<Server className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
									<p className="text-secondary-500 dark:text-white">
										{debouncedSearch
											? "No hosts match your search"
											: onlyPending
												? "All hosts are up to date for this package"
												: "No hosts have this package installed"}
									</p>
								</div>
							) : (
								<>
									{/* Mobile Card Layout */}
									<div className="md:hidden space-y-3 p-4">
										{canManagePatching() && patchableOnPage.length > 0 && (
											<MobileSelectAll
												checked={allOnPageSelected}
												onToggle={toggleAllOnPage}
												label="Select all on page"
												checkedLabel="Deselect all on page"
											/>
										)}
										{hosts.map((host) => (
											// biome-ignore lint/a11y/useSemanticElements: Complex card layout requires div
											<div
												key={host.hostId}
												role="button"
												tabIndex={0}
												onClick={() => handleHostClick(host.hostId)}
												onKeyDown={(e) => {
													if (e.key === "Enter" || e.key === " ") {
														e.preventDefault();
														handleHostClick(host.hostId);
													}
												}}
												className="card p-4 space-y-3 cursor-pointer"
											>
												{/* Host Name */}
												<div className="flex items-center gap-3">
													{canManagePatching() && isHostPatchable(host) && (
														<button
															type="button"
															onClick={(e) => {
																e.stopPropagation();
																toggleHost(host.hostId);
															}}
															className="flex items-center justify-center p-1 -ml-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700"
															aria-label={
																selectedHostIds.has(host.hostId)
																	? "Deselect host"
																	: "Select host"
															}
														>
															{selectedHostIds.has(host.hostId) ? (
																<CheckSquare className="h-4 w-4 text-primary-600" />
															) : (
																<Square className="h-4 w-4 text-secondary-400" />
															)}
														</button>
													)}
													<Server className="h-5 w-5 text-secondary-400 flex-shrink-0" />
													<div className="flex-1 min-w-0">
														<div className="text-base font-semibold text-secondary-900 dark:text-white truncate">
															{host.friendlyName || host.hostname}
														</div>
													</div>
												</div>

												{/* Status and Version */}
												<div className="flex items-center justify-between gap-3 pt-3 border-t border-secondary-200 dark:border-secondary-600">
													<div className="flex flex-col gap-2 flex-1">
														<div className="flex items-center gap-2">
															<span className="text-xs text-secondary-500 dark:text-white">
																Version:
															</span>
															<span className="text-sm text-secondary-900 dark:text-white font-mono">
																{host.currentVersion || "Unknown"}
															</span>
														</div>
														{(host.sourceRepoName || isWindowsHost(host)) && (
															<div className="flex items-center gap-2">
																<span className="text-xs text-secondary-500 dark:text-white">
																	{isWindowsHost(host) ? "Source:" : "Repo:"}
																</span>
																<SourceCell host={host} />
															</div>
														)}
														<div className="flex items-center gap-2">
															<span className="text-xs text-secondary-500 dark:text-white">
																Status:
															</span>
															{host.needsUpdate ? (
																host.isSecurityUpdate ? (
																	<span className="badge-danger flex items-center gap-1 text-xs">
																		<Shield className="h-3 w-3" />
																		Security Update
																	</span>
																) : (
																	<span className="badge-warning text-xs">
																		Update Available
																	</span>
																)
															) : (
																<UpToDateBadge
																	host={host}
																	className="text-xs"
																/>
															)}
															<PossibleAppStoreUpdate
																pkg={pkg}
																hostRow={host}
															/>
															<WindowsBadges host={host} />
														</div>
													</div>
													<div className="flex flex-col gap-2 items-end">
														{canManagePatching() && (
															<NotPatchableTag host={host} />
														)}
														{canManagePatching() && isHostPatchable(host) && (
															<button
																type="button"
																onClick={(e) => {
																	e.stopPropagation();
																	setPatchConfirmTarget({
																		hostId: host.hostId,
																		hostName:
																			host.friendlyName || host.hostname,
																		packageName: pkg.name,
																		host,
																	});
																}}
																disabled={patchingHostId === host.hostId}
																className="inline-flex items-center gap-1 px-2 py-1 text-xs font-medium rounded bg-primary-100 text-primary-800 hover:bg-primary-200 dark:bg-primary-900 dark:text-primary-200 dark:hover:bg-primary-800 disabled:opacity-50"
															>
																<Wrench className="h-3 w-3" />
																{patchingHostId === host.hostId
																	? "Queuing…"
																	: "Patch"}
															</button>
														)}
														{host.needsReboot && (
															<span
																className="inline-flex items-center gap-1 px-2 py-1 rounded-md text-xs font-medium bg-orange-100 text-orange-800 dark:bg-orange-900 dark:text-orange-200"
																title={host.rebootReason || "Reboot required"}
															>
																<RotateCcw className="h-3 w-3" />
																Reboot Required
															</span>
														)}
														{host.lastUpdate && (
															<span className="text-xs text-secondary-500 dark:text-white">
																{formatRelativeTime(host.lastUpdate)}
															</span>
														)}
													</div>
												</div>
											</div>
										))}
									</div>

									{/* Desktop Table Layout */}
									<TableShell className="hidden md:block">
										<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
											<thead className="bg-secondary-50 dark:bg-secondary-700">
												<tr>
													{canManagePatching() && (
														<th className="w-10 px-3 py-3 text-left">
															<button
																type="button"
																onClick={toggleAllOnPage}
																disabled={patchableOnPage.length === 0}
																className="flex items-center justify-center disabled:opacity-40 disabled:cursor-not-allowed"
																aria-label={
																	allOnPageSelected
																		? "Deselect all patchable hosts on this page"
																		: "Select all patchable hosts on this page"
																}
																title={
																	patchableOnPage.length === 0
																		? "No patchable hosts on this page"
																		: allOnPageSelected
																			? "Deselect all on page"
																			: "Select all on page"
																}
															>
																{allOnPageSelected ? (
																	<CheckSquare className="h-4 w-4 text-primary-600" />
																) : someOnPageSelected ? (
																	<CheckSquare className="h-4 w-4 text-primary-400" />
																) : (
																	<Square className="h-4 w-4 text-secondary-400" />
																)}
															</button>
														</th>
													)}
													<th className="px-6 py-3 text-left text-xs font-medium text-secondary-500 dark:text-white">
														Host
													</th>
													<th className="px-6 py-3 text-left text-xs font-medium text-secondary-500 dark:text-white">
														Current Version
													</th>
													<th className="px-6 py-3 text-left text-xs font-medium text-secondary-500 dark:text-white">
														Status
													</th>
													<th
														hidden={!showSource}
														className="px-6 py-3 text-left text-xs font-medium text-secondary-500 dark:text-white"
													>
														{clientMode ? "Source" : "Source Repo"}
													</th>
													<th className="px-6 py-3 text-left text-xs font-medium text-secondary-500 dark:text-white">
														Last Updated
													</th>
													<th className="px-6 py-3 text-left text-xs font-medium text-secondary-500 dark:text-white">
														Reboot Required
													</th>
													{canManagePatching() && (
														<th className="px-6 py-3 text-left text-xs font-medium text-secondary-500 dark:text-white">
															Actions
														</th>
													)}
												</tr>
											</thead>
											<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
												{hosts.map((host) => (
													<tr
														key={host.hostId}
														className="hover:bg-secondary-50 dark:hover:bg-secondary-700 cursor-pointer transition-colors"
														onClick={() => handleHostClick(host.hostId)}
													>
														{canManagePatching() && (
															<td
																className="w-10 px-3 py-4"
																onClick={(e) => e.stopPropagation()}
															>
																{isHostPatchable(host) ? (
																	<button
																		type="button"
																		onClick={() => toggleHost(host.hostId)}
																		className="flex items-center justify-center"
																		aria-label={
																			selectedHostIds.has(host.hostId)
																				? "Deselect host"
																				: "Select host"
																		}
																	>
																		{selectedHostIds.has(host.hostId) ? (
																			<CheckSquare className="h-4 w-4 text-primary-600" />
																		) : (
																			<Square className="h-4 w-4 text-secondary-400" />
																		)}
																	</button>
																) : (
																	<Square className="h-4 w-4 text-secondary-200 dark:text-secondary-700" />
																)}
															</td>
														)}
														<td className="px-6 py-4 whitespace-nowrap">
															<div className="flex items-center">
																<Server className="h-5 w-5 text-secondary-400 mr-3" />
																<div className="text-sm font-medium text-secondary-900 dark:text-white">
																	{host.friendlyName || host.hostname}
																</div>
															</div>
														</td>
														<td className="px-6 py-4 whitespace-nowrap text-sm text-secondary-900 dark:text-white">
															{host.currentVersion || "Unknown"}
														</td>
														<td className="px-6 py-4 whitespace-nowrap">
															{host.needsUpdate ? (
																host.isSecurityUpdate ? (
																	<span className="badge-danger flex items-center gap-1 w-fit">
																		<Shield className="h-3 w-3" />
																		Security Update
																	</span>
																) : (
																	<span className="badge-warning w-fit">
																		Update Available
																	</span>
																)
															) : (
																<UpToDateBadge host={host} className="w-fit" />
															)}
															<PossibleAppStoreUpdate
																pkg={pkg}
																hostRow={host}
															/>
															<div className="flex flex-wrap gap-1 mt-1 empty:hidden">
																<WindowsBadges host={host} />
															</div>
														</td>
														<td
															hidden={!showSource}
															className="px-6 py-4 whitespace-nowrap"
														>
															{host.sourceRepoName || isWindowsHost(host) ? (
																<SourceCell host={host} />
															) : (
																<span className="text-xs text-secondary-400 dark:text-secondary-400">
																	-
																</span>
															)}
														</td>
														<td className="px-6 py-4 whitespace-nowrap text-sm text-secondary-500 dark:text-white">
															{host.lastUpdate
																? formatRelativeTime(host.lastUpdate)
																: "Never"}
														</td>
														<td className="px-6 py-4 whitespace-nowrap">
															{host.needsReboot ? (
																<span
																	className="inline-flex items-center gap-1 px-2 py-1 rounded-md text-xs font-medium bg-orange-100 text-orange-800 dark:bg-orange-900 dark:text-orange-200"
																	title={host.rebootReason || "Reboot required"}
																>
																	<RotateCcw className="h-3 w-3" />
																	Required
																</span>
															) : (
																<span className="text-sm text-secondary-500 dark:text-white">
																	No
																</span>
															)}
														</td>
														{canManagePatching() && (
															<td
																className="px-6 py-4 whitespace-nowrap"
																onClick={(e) => e.stopPropagation()}
															>
																{isHostPatchable(host) ? (
																	<button
																		type="button"
																		onClick={() =>
																			setPatchConfirmTarget({
																				hostId: host.hostId,
																				hostName:
																					host.friendlyName || host.hostname,
																				packageName: pkg.name,
																				host,
																			})
																		}
																		disabled={patchingHostId === host.hostId}
																		className="inline-flex items-center gap-1 px-2 py-1 text-xs font-medium rounded bg-primary-100 text-primary-800 hover:bg-primary-200 dark:bg-primary-900 dark:text-primary-200 dark:hover:bg-primary-800 disabled:opacity-50"
																	>
																		<Wrench className="h-3 w-3" />
																		{patchingHostId === host.hostId
																			? "Queuing…"
																			: "Patch"}
																	</button>
																) : (isWindowsHost(host) ||
																		isPacmanHost(host)) &&
																	host.needsUpdate ? (
																	<NotPatchableTag host={host} />
																) : (
																	<span className="text-sm text-secondary-500 dark:text-white">
																		-
																	</span>
																)}
															</td>
														)}
													</tr>
												))}
											</tbody>
										</table>
									</TableShell>

									{/* Pagination */}
									{totalPages > 1 && (
										<div className="px-4 sm:px-6 py-3 bg-white dark:bg-secondary-800 border-t border-secondary-200 dark:border-secondary-600 flex flex-col sm:flex-row items-stretch sm:items-center justify-between gap-3 sm:gap-0">
											<div className="flex items-center gap-2">
												<span className="text-xs sm:text-sm text-secondary-700 dark:text-white">
													Rows per page:
												</span>
												<select
													value={pageSize}
													onChange={(e) => {
														setPageSize(Number(e.target.value));
														setCurrentPage(1);
													}}
													className="text-xs sm:text-sm border border-secondary-300 dark:border-secondary-600 rounded px-2 py-1 bg-white dark:bg-secondary-700 text-secondary-900 dark:text-white"
												>
													<option value={25}>25</option>
													<option value={50}>50</option>
													<option value={100}>100</option>
												</select>
											</div>
											<div className="flex items-center justify-between sm:justify-end gap-2">
												<button
													type="button"
													onClick={() => setCurrentPage(currentPage - 1)}
													disabled={currentPage === 1}
													className="btn-outline px-3 py-1 text-xs sm:text-sm disabled:opacity-50 disabled:cursor-not-allowed"
												>
													Previous
												</button>
												<span className="text-xs sm:text-sm text-secondary-700 dark:text-white">
													Page {currentPage} of {totalPages}
												</span>
												<button
													type="button"
													onClick={() => setCurrentPage(currentPage + 1)}
													disabled={currentPage === totalPages}
													className="btn-outline px-3 py-1 text-xs sm:text-sm disabled:opacity-50 disabled:cursor-not-allowed"
												>
													Next
												</button>
											</div>
										</div>
									)}
								</>
							)}
						</div>
					</>
				)}

				{activeTab === "activity" && (
					<div className="p-4 sm:p-6">
						{activityData === undefined ? (
							<div className="flex justify-center py-12">
								<RefreshCw className="h-6 w-6 animate-spin text-primary-600" />
							</div>
						) : activities.length === 0 ? (
							<div className="text-center py-12">
								<History className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
								<p className="text-secondary-500 dark:text-white">
									No upgrade activity for this package yet
								</p>
								<p className="text-sm text-secondary-400 dark:text-secondary-300 mt-1">
									Completed patch runs will appear here
								</p>
							</div>
						) : (
							<div className="space-y-3">
								{activities.map((a) => (
									<div
										key={a.run_id}
										className="flex flex-wrap items-center gap-2 py-2 border-b border-secondary-200 dark:border-secondary-600 last:border-0"
									>
										<span className="text-sm text-secondary-600 dark:text-secondary-400">
											Upgraded on host:
										</span>
										<Link
											to={`/hosts/${a.host_id}`}
											className="text-primary-600 dark:text-primary-400 hover:underline font-medium"
										>
											{a.host_friendly_name || a.host_id}
										</Link>
										<span className="text-secondary-400 dark:text-secondary-300">
											•
										</span>
										<span className="text-sm text-secondary-500 dark:text-secondary-400">
											{a.completed_at
												? formatRelativeTime(a.completed_at)
												: " -"}
										</span>
										<Link
											to={`/patching/runs/${a.run_id}`}
											className="text-sm text-primary-600 dark:text-primary-400 hover:underline ml-auto"
										>
											View run
										</Link>
									</div>
								))}
							</div>
						)}
					</div>
				)}
			</div>

			{/* Flow 4: single-host per-package patch (host + package both locked) */}
			{patchConfirmTarget && (
				<PatchWizard
					isOpen={!!patchConfirmTarget}
					onClose={() => setPatchConfirmTarget(null)}
					mode="trigger"
					patchType="patch_package"
					packageNames={[patchConfirmTarget.packageName]}
					notice={
						macRowSource(pkg, patchConfirmTarget.host) === "app-store"
							? APP_STORE_PATCH_NOTE
							: undefined
					}
					lockHosts
					lockPackages
					presetHosts={[
						{
							id: patchConfirmTarget.hostId,
							friendly_name: patchConfirmTarget.hostName,
							os_type: hostOsType(patchConfirmTarget.host),
						},
					]}
					packageMeta={
						isWindowsHost(patchConfirmTarget.host || {})
							? {
									[patchConfirmTarget.packageName]: {
										source: windowsPatchInfo(patchConfirmTarget.host).source,
										featureUpgrade: windowsPatchInfo(patchConfirmTarget.host)
											.featureUpgrade,
									},
								}
							: undefined
					}
					onSuccess={handlePatchWizardSuccess}
				/>
			)}

			{/* Flow 5: multi-host patch for this one package */}
			{showMultiHostModal && (
				<PatchWizard
					isOpen={showMultiHostModal}
					onClose={() => setShowMultiHostModal(false)}
					mode="trigger"
					patchType="patch_package"
					packageNames={[pkg.name]}
					notice={
						macRowSource(pkg, firstMacHostRow(packageData.host_packages)) ===
						"app-store"
							? APP_STORE_PATCH_NOTE
							: undefined
					}
					restrictHostIds={selectedHostIds}
					onSuccess={(mode, info) => {
						handlePatchWizardSuccess(mode, info);
						if (info?.deferred) return;
						if (
							!(mode === "patch" && (info?.runs || []).some((r) => r.immediate))
						) {
							navigate("/patching?tab=runs");
						}
					}}
				/>
			)}
		</div>
	);
};

export default PackageDetail;

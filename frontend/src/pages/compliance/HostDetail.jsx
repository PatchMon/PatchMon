import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	AlertTriangle,
	ArrowLeft,
	Container,
	ExternalLink,
	Play,
	RefreshCw,
	Shield,
} from "lucide-react";
import { useEffect, useState } from "react";
import { Link, useParams } from "react-router-dom";
import HostComplianceDetail from "../../components/compliance/HostComplianceDetail";
import { useAuth } from "../../contexts/AuthContext";
import { useToast } from "../../contexts/ToastContext";
import { dashboardAPI } from "../../utils/api";
import { complianceAPI } from "../../utils/complianceApi";

const ComplianceHostDetail = () => {
	const { id } = useParams();
	const queryClient = useQueryClient();
	const toast = useToast();
	const { canManageCompliance } = useAuth();

	// Set when a scan is triggered and honoured until the server reports it as
	// active, mirroring the pendingScans window on the Compliance overview.
	const [pendingScanAt, setPendingScanAt] = useState(null);
	// Keeps the final progress event on screen after a scan started here ends.
	const [watchingScan, setWatchingScan] = useState(false);

	// The server drops the previous scan's progress when a scan is triggered, so
	// discard any poll that was already in flight with the old result.
	const startWatchingScan = async () => {
		await queryClient.cancelQueries({
			queryKey: ["compliance-scan-progress", id],
		});
		queryClient.setQueryData(["compliance-scan-progress", id], {
			progress: null,
		});
		setPendingScanAt(Date.now());
		setWatchingScan(true);
	};

	const triggerScanMutation = useMutation({
		mutationFn: () => complianceAPI.triggerScan(id, { profile_type: "all" }),
		onSuccess: (response) => {
			const msg = response?.data?.message || "Compliance scan triggered";
			const jobId = response?.data?.job_id || response?.data?.jobId;
			toast.success(jobId ? `${msg} - Job ID: ${jobId}` : msg);
			startWatchingScan();
			queryClient.invalidateQueries({ queryKey: ["compliance-latest", id] });
			queryClient.invalidateQueries({ queryKey: ["compliance-active-scans"] });
		},
		onError: (error) => {
			const errorMsg = error.response?.data?.error || error.message;
			toast.error(`Failed to start scan: ${errorMsg}`);
		},
	});

	const { data: activeScansData } = useQuery({
		queryKey: ["compliance-active-scans"],
		queryFn: () => complianceAPI.getActiveScans().then((res) => res.data),
		staleTime: 30 * 1000,
		refetchInterval: (query) => {
			if (pendingScanAt !== null) return 5000;
			const active = query.state?.data?.activeScans?.length > 0;
			return active ? 30000 : 120000;
		},
	});

	const hasRunningScan = (activeScansData?.activeScans || []).some(
		(scan) => scan.hostId === id,
	);

	useEffect(() => {
		if (pendingScanAt === null) return;
		if (hasRunningScan) {
			setPendingScanAt(null);
			return;
		}
		const timer = setTimeout(
			() => setPendingScanAt(null),
			Math.max(60000 - (Date.now() - pendingScanAt), 0),
		);
		return () => clearTimeout(timer);
	}, [pendingScanAt, hasRunningScan]);

	const scanInFlight =
		triggerScanMutation.isPending || hasRunningScan || pendingScanAt !== null;

	const { data: progressData } = useQuery({
		queryKey: ["compliance-scan-progress", id],
		queryFn: () => complianceAPI.getScanProgress(id),
		enabled: scanInFlight,
		refetchInterval: scanInFlight ? 2000 : false,
	});

	const scanProgress =
		scanInFlight || watchingScan ? (progressData?.progress ?? null) : null;
	const scanPhase = scanProgress?.phase;
	const scanEnded = ["completed", "failed", "cancelled"].includes(scanPhase);
	// The agent's closing message quotes only the first scanner's score, which
	// contradicts the other scanners' results shown below it.
	const scanMessage =
		scanPhase === "completed" &&
		scanProgress.message?.startsWith("Scan completed! Score:")
			? ""
			: scanProgress?.message;

	// Docker image scans never appear in active scans, so the agent's final
	// event is the only signal that one is over.
	useEffect(() => {
		if (scanEnded && !hasRunningScan) setPendingScanAt(null);
	}, [scanEnded, hasRunningScan]);

	// Each scanner in a run reports its own end, so key on the event timestamp.
	const scanEndedAt = scanEnded ? scanProgress.timestamp : null;
	useEffect(() => {
		if (!scanEndedAt) return;
		queryClient.invalidateQueries({ queryKey: ["compliance-active-scans"] });
		queryClient.invalidateQueries({ queryKey: ["compliance-latest", id] });
	}, [scanEndedAt, queryClient, id]);

	const dockerScanMutation = useMutation({
		mutationFn: () =>
			complianceAPI.triggerDockerImageScan(id, { scan_all_images: true }),
		onSuccess: (response) => {
			toast.success(
				response?.data?.message || "Docker image CVE scan triggered",
			);
			startWatchingScan();
		},
		onError: (error) => {
			const errorMsg = error.response?.data?.error || error.message;
			toast.error(`Failed to start Docker image scan: ${errorMsg}`);
		},
	});

	// Fetch host details
	const {
		data: host,
		isLoading,
		error,
	} = useQuery({
		queryKey: ["compliance-host", id],
		queryFn: () => dashboardAPI.getHostDetail(id).then((res) => res.data),
		staleTime: 5 * 60 * 1000,
		refetchOnWindowFocus: false,
	});

	// WebSocket connection status using polling (secure - uses httpOnly cookies)
	const [ws_status, set_ws_status] = useState(null);

	useEffect(() => {
		if (!host?.api_id) return;

		let is_mounted = true;

		const fetch_status = async () => {
			try {
				const response = await fetch(`/api/v1/ws/status/${host.api_id}`, {
					credentials: "include",
				});
				if (response.ok && is_mounted) {
					const result = await response.json();
					set_ws_status(result.data);
				}
			} catch (_err) {
				// Silently handle errors
			}
		};

		fetch_status();
		const poll_interval = setInterval(fetch_status, 5000);

		return () => {
			is_mounted = false;
			clearInterval(poll_interval);
		};
	}, [host?.api_id]);

	if (isLoading) {
		return (
			<div className="flex items-center justify-center min-h-[calc(100vh-var(--app-main-inset))]">
				<RefreshCw className="h-8 w-8 animate-spin text-secondary-400" />
			</div>
		);
	}

	if (error || !host) {
		return (
			<div className="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8 py-8">
				<div className="bg-red-50 dark:bg-red-900/20 border border-red-200 dark:border-red-800 rounded-lg p-4">
					<div className="flex">
						<AlertTriangle className="h-5 w-5 text-red-400" />
						<div className="ml-3">
							<h3 className="text-sm font-medium text-red-800 dark:text-red-200">
								Host not found
							</h3>
						</div>
					</div>
				</div>
				<Link
					to="/compliance"
					className="mt-4 inline-flex items-center text-primary-600 hover:text-primary-900"
				>
					<ArrowLeft className="h-4 w-4 mr-2" />
					Back to Security Compliance
				</Link>
			</div>
		);
	}

	return (
		<div className="space-y-6">
			{/* Header */}
			<div>
				<Link
					to="/compliance"
					className="inline-flex items-center text-sm text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 mb-4"
				>
					<ArrowLeft className="h-4 w-4 mr-2" />
					Back to Security Compliance
				</Link>
				<div className="flex items-start justify-between">
					<div className="flex items-center">
						<Shield className="h-8 w-8 text-primary-500 mr-3" />
						<div>
							<div className="flex items-center gap-3">
								<h1 className="text-2xl font-bold text-secondary-900 dark:text-white">
									{host.friendly_name || host.hostname}
								</h1>
								<button
									type="button"
									onClick={() => triggerScanMutation.mutate()}
									disabled={scanInFlight || !ws_status?.connected}
									className="inline-flex items-center gap-1.5 px-3 py-1.5 min-h-[44px] sm:min-h-0 text-sm font-medium text-white bg-green-600 hover:bg-green-700 rounded-lg transition-colors disabled:opacity-50 disabled:cursor-not-allowed"
									title={
										!ws_status?.connected
											? "Host is disconnected"
											: hasRunningScan
												? "A compliance scan is already running on this host. Cancel it from Security Compliance."
												: scanInFlight
													? "A scan has just been queued for this host"
													: "Run compliance scan now"
									}
								>
									{scanInFlight ? (
										<RefreshCw className="h-4 w-4 animate-spin" />
									) : (
										<Play className="h-4 w-4" />
									)}
									{scanInFlight ? "Scanning…" : "Run Scan"}
								</button>
								{canManageCompliance() && host.docker_enabled && (
									<button
										type="button"
										onClick={() => dockerScanMutation.mutate()}
										disabled={
											scanInFlight ||
											dockerScanMutation.isPending ||
											!ws_status?.connected
										}
										className="btn-outline inline-flex items-center gap-1.5 px-3 py-1.5 min-h-[44px] sm:min-h-0 text-sm disabled:opacity-50 disabled:cursor-not-allowed"
										title={
											!ws_status?.connected
												? "Host is disconnected"
												: "Scan the RHEL and UBI-based Docker images on this host for unpatched CVEs (OpenSCAP with Red Hat OVAL data)"
										}
									>
										<Container className="h-4 w-4" />
										Scan Docker Images
									</button>
								)}
							</div>
							<p className="mt-1 text-sm text-secondary-600 dark:text-white">
								{host.ip} &middot; Compliance Overview
							</p>
						</div>
					</div>
					<div className="flex items-center gap-3">
						{/* Connection Status */}
						<span
							className={`inline-flex items-center gap-1.5 text-xs font-medium px-2.5 py-1 rounded ${
								ws_status?.connected
									? "bg-green-100 text-green-800 dark:bg-green-900/30 dark:text-green-300"
									: "bg-secondary-100 text-secondary-600 dark:bg-secondary-700 dark:text-white"
							}`}
						>
							<span
								className={`h-2 w-2 rounded-full ${
									ws_status?.connected ? "bg-green-500" : "bg-secondary-400"
								}`}
							/>
							{ws_status?.connected ? "Connected" : "Disconnected"}
						</span>
						<Link
							to={`/hosts/${id}`}
							className="inline-flex items-center text-sm text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300"
						>
							View Full Host Details
							<ExternalLink className="ml-2 h-4 w-4" />
						</Link>
					</div>
				</div>
			</div>

			{scanProgress && (
				<div className="card p-4">
					<div className="flex items-center justify-between text-sm mb-2">
						<span className="font-medium text-secondary-900 dark:text-white">
							{scanPhase === "completed"
								? "Scan completed"
								: scanPhase === "failed"
									? "Scan failed"
									: scanPhase === "cancelled"
										? "Scan cancelled"
										: "Scanning"}
							{scanProgress.profile_name
								? ` · ${scanProgress.profile_name}`
								: ""}
							{scanPhase && !scanEnded ? ` · ${scanPhase}` : ""}
						</span>
						<span className="text-secondary-600 dark:text-secondary-300">
							{Math.round(scanProgress.progress || 0)}%
						</span>
					</div>
					<div
						className="w-full h-2 rounded-full bg-secondary-200 dark:bg-secondary-700 overflow-hidden"
						role="progressbar"
						aria-valuemin={0}
						aria-valuemax={100}
						aria-valuenow={Math.round(scanProgress.progress || 0)}
					>
						<div
							className={`h-full transition-all ${scanProgress.phase === "failed" ? "bg-red-500" : "bg-primary-600"}`}
							style={{ width: `${scanProgress.progress || 0}%` }}
						/>
					</div>
					{(scanProgress.error || scanMessage) && (
						<p
							className={`mt-2 text-xs ${scanProgress.error ? "text-red-600 dark:text-red-400" : "text-secondary-600 dark:text-secondary-300"}`}
						>
							{scanProgress.error || scanMessage}
						</p>
					)}
				</div>
			)}

			{/* Compliance Content */}
			<HostComplianceDetail hostId={id} />
		</div>
	);
};

export default ComplianceHostDetail;

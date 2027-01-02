import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	AlertTriangle,
	ArrowLeft,
	Clock,
	ExternalLink,
	Play,
	RefreshCw,
	Shield,
} from "lucide-react";
import { useEffect, useState } from "react";
import { Link, useParams } from "react-router-dom";
import HostComplianceDetail from "../../components/compliance/HostComplianceDetail";
import LoadError from "../../components/LoadError";
import PageHeader from "../../components/layout/PageHeader";
import { useToast } from "../../contexts/ToastContext";
import { dashboardAPI } from "../../utils/api";
import { complianceAPI } from "../../utils/complianceApi";
import { failedToLoad } from "../../utils/loadErrors";

const ComplianceHostDetail = () => {
	const { id } = useParams();
	const queryClient = useQueryClient();
	const toast = useToast();

	// Set when a scan is triggered and honoured until the server reports it as
	// active, mirroring the pendingScans window on the Compliance overview.
	const [pendingScanAt, setPendingScanAt] = useState(null);

	const triggerScanMutation = useMutation({
		mutationFn: () => complianceAPI.triggerScan(id, { profile_type: "all" }),
		onSuccess: (response) => {
			const msg = response?.data?.message || "Compliance scan triggered";
			const jobId = response?.data?.job_id || response?.data?.jobId;
			if (response?.data?.agentConnected === false) {
				toast.info(msg);
			} else {
				toast.success(jobId ? `${msg} - Job ID: ${jobId}` : msg);
			}
			setPendingScanAt(Date.now());
			queryClient.invalidateQueries({ queryKey: ["compliance-latest", id] });
			queryClient.invalidateQueries({ queryKey: ["compliance-active-scans"] });
		},
		onError: (error) => {
			const errorMsg = error.response?.data?.error || error.message;
			if (error.response?.status === 409) {
				queryClient.invalidateQueries({
					queryKey: ["compliance-active-scans"],
				});
				toast.info(`${errorMsg} You can cancel it on Security Compliance.`);
				return;
			}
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

	// Fetch host details
	const query = useQuery({
		queryKey: ["compliance-host", id],
		queryFn: () => dashboardAPI.getHostDetail(id).then((res) => res.data),
		staleTime: 5 * 60 * 1000,
		refetchOnWindowFocus: false,
	});

	const { data: host, isLoading, error } = query;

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

	if (failedToLoad(query) && error.response?.status !== 404) {
		return <LoadError query={query} what="the host" />;
	}

	if (!host) {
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
			<PageHeader
				title={host.friendly_name || host.hostname}
				actions={
					<>
						<Link
							to={`/hosts/${id}`}
							className="btn-outline hidden md:inline-flex items-center gap-2 whitespace-nowrap"
						>
							<ExternalLink className="h-4 w-4" />
							View host
						</Link>
						<button
							type="button"
							onClick={() => triggerScanMutation.mutate()}
							disabled={scanInFlight || !ws_status?.connected}
							className="btn-success inline-flex items-center gap-2 whitespace-nowrap min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
							title={
								!ws_status?.connected
									? hasRunningScan
										? "Host offline. The queued scan starts when the agent reconnects."
										: "Host is disconnected"
									: hasRunningScan
										? "A compliance scan is already running on this host. Cancel it from Security Compliance."
										: scanInFlight
											? "A scan has just been queued for this host"
											: "Run compliance scan now"
							}
						>
							{scanInFlight && ws_status?.connected === false ? (
								<Clock className="h-4 w-4" />
							) : scanInFlight ? (
								<RefreshCw className="h-4 w-4 animate-spin" />
							) : (
								<Play className="h-4 w-4" />
							)}
							{scanInFlight
								? ws_status?.connected === false
									? "Queued"
									: "Scanning…"
								: "Run Scan"}
						</button>
					</>
				}
			/>

			<div className="flex flex-wrap items-center gap-x-3 gap-y-1 min-w-0">
				<Link
					to="/compliance"
					className="text-secondary-500 hover:text-secondary-700 dark:text-white dark:hover:text-secondary-200 flex-shrink-0"
					aria-label="Back to Security Compliance"
				>
					<ArrowLeft className="h-5 w-5" />
				</Link>
				<Shield className="h-5 w-5 text-primary-500 flex-shrink-0" />
				<h1 className="text-lg font-semibold text-secondary-900 dark:text-white truncate">
					{host.friendly_name || host.hostname}
				</h1>
				<span className="text-sm text-secondary-600 dark:text-white">
					{host.ip}
				</span>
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
					className="md:hidden inline-flex items-center gap-1 text-sm text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 min-h-[44px]"
				>
					View host
					<ExternalLink className="h-4 w-4" />
				</Link>
			</div>

			{/* Compliance Content */}
			<HostComplianceDetail hostId={id} />
		</div>
	);
};

export default ComplianceHostDetail;

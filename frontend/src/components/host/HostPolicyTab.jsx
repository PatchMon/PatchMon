import { useQuery } from "@tanstack/react-query";
import {
	AlertTriangle,
	CheckCircle2,
	Clock,
	ExternalLink,
	Lock,
	RefreshCw,
	Send,
	ShieldAlert,
	XCircle,
} from "lucide-react";
import { Link } from "react-router-dom";
import { formatDate } from "../../utils/api";
import {
	dockerAccessState,
	effectivePolicyQueryKey,
	effectiveRows,
	hostLockRows,
	hostPolicyAPI,
	lockFix,
	sourceBadge,
	UNSET_VALUE,
	winningPolicyText,
} from "../../utils/hostPolicy";
import { readinessQuery } from "../../utils/hypervisorApi";
import { PATCHED_WITHOUT } from "../../utils/hypervisorText";
import { failedUnknown, loadErrorText } from "../../utils/loadErrors";
import {
	CONNECTED_AGENTS_NOTE,
	pendingApplyState,
} from "../../utils/pendingConfig";
import HostDownOffNotice from "../policies/HostDownOffNotice";
import { NotReadyReason } from "../policies/NotReadyList";
import TableShell from "../ui/TableShell";
import ScanIntervalNotice from "./ScanIntervalNotice";
import SendScanIntervalLink from "./SendScanIntervalLink";

const SCAN_INTERVAL_ROW = "integrations.compliance_scan_interval_minutes";

const SourceBadge = ({ source }) => {
	const b = sourceBadge(source);
	if (source?.policy_id) {
		return (
			<Link
				to={`/policies/${encodeURIComponent(source.policy_id)}`}
				className={`${b.className} w-fit hover:underline`}
			>
				{b.label}
			</Link>
		);
	}
	return <span className={`${b.className} w-fit`}>{b.label}</span>;
};

const ValueText = ({ row }) =>
	row.value === null ? (
		<span className="text-secondary-500 dark:text-secondary-400 italic">
			{UNSET_VALUE}
		</span>
	) : (
		<span>{String(row.value)}</span>
	);

const LockNote = ({ row }) =>
	row.lock ? (
		<p className="mt-1 text-xs text-danger-700 dark:text-danger-300 flex items-start gap-1">
			<Lock className="h-3 w-3 mt-0.5 flex-shrink-0" />
			<span>
				Blocked by policy.yaml on host ({row.lock}: false). {row.fix}
			</span>
		</p>
	) : null;

const StatusRow = ({ icon: Icon, tone, title, children }) => {
	const tones = {
		warning:
			"border-warning-300 dark:border-warning-600 bg-warning-50 dark:bg-warning-900/20 text-warning-800 dark:text-warning-200",
		danger:
			"border-danger-200 dark:border-danger-700 bg-danger-50 dark:bg-danger-900/30 text-danger-800 dark:text-danger-200",
		info: "border-secondary-200 dark:border-secondary-600 bg-secondary-50 dark:bg-secondary-700 text-secondary-800 dark:text-secondary-100",
		success:
			"border-success-200 dark:border-success-700 bg-success-50 dark:bg-success-900/20 text-success-800 dark:text-success-200",
	};
	return (
		<div className={`rounded-lg border p-3 flex gap-2 ${tones[tone]}`}>
			<Icon className="h-4 w-4 mt-0.5 flex-shrink-0" />
			<div className="min-w-0 text-sm">
				<p className="font-medium">{title}</p>
				{children && <div className="mt-1 text-xs">{children}</div>}
			</div>
		</div>
	);
};

const HostPolicyTab = ({
	hostId,
	osType,
	integrationsData,
	wsConnected,
	editHref = "/policies",
	canEditPolicies = false,
	canManageHosts = false,
	onApply,
	onRefreshStatus,
	refreshing = false,
	refreshMessage,
	complianceStatus,
	macNote,
}) => {
	const {
		data: effective,
		isLoading,
		error,
		refetch,
	} = useQuery({
		queryKey: effectivePolicyQueryKey(hostId),
		queryFn: () => hostPolicyAPI.getEffective(hostId),
		enabled: !!hostId,
	});
	const { data: dockerStatus } = useQuery({
		queryKey: ["host-integration-status", hostId, "docker"],
		queryFn: () => hostPolicyAPI.getDockerStatus(hostId),
		enabled: !!hostId,
	});

	const readinessState = useQuery({
		...readinessQuery({ host_ids: [hostId] }),
		enabled: Boolean(hostId) && Boolean(effective?.actions?.length),
	});
	const notReady = readinessState.data?.hosts?.[0];

	const pending = pendingApplyState(integrationsData);
	const follows = winningPolicyText(effective?.winning_policy);
	const docker = dockerAccessState(dockerStatus);
	const sections = effective ? effectiveRows(effective, osType) : [];
	const locks = effective ? hostLockRows(effective) : [];
	const sendAgain = (row) =>
		canManageHosts &&
		row.key === SCAN_INTERVAL_ROW &&
		!effective.compliance_scan_interval_state ? (
			<SendScanIntervalLink
				hostId={hostId}
				otherChanges={pending.pending && !pending.queued}
			/>
		) : null;

	return (
		<div className="flex flex-col gap-4">
			<div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-3">
				<div className="min-w-0">
					{follows && (
						<p className="text-sm font-medium text-secondary-900 dark:text-white">
							Follows{" "}
							{follows.id ? (
								<Link
									to={`/policies/${encodeURIComponent(follows.id)}`}
									className="text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 underline"
								>
									{follows.name}
								</Link>
							) : (
								follows.name
							)}{" "}
							<span className="font-normal text-secondary-600 dark:text-secondary-300">
								({follows.via})
							</span>
						</p>
					)}
					<p className="text-sm text-secondary-600 dark:text-secondary-300">
						What this host gets from its policies, and where each value comes
						from. A setting the host's policy.yaml forbids always stays off.
					</p>
					{!canEditPolicies ? (
						<p className="mt-1 text-sm text-secondary-600 dark:text-secondary-300">
							To change these values, ask someone with the "Manage Policies"
							permission. Integrations and host agent down alerts also need
							"Manage Hosts".
						</p>
					) : (
						!canManageHosts && (
							<p className="mt-1 text-sm text-secondary-600 dark:text-secondary-300">
								Changing integrations and host agent down alerts also needs the
								"Manage Hosts" permission.
							</p>
						)
					)}
				</div>
				<div className="flex items-center gap-2 flex-shrink-0">
					{canManageHosts && (
						<button
							type="button"
							onClick={onRefreshStatus}
							disabled={refreshing || !wsConnected}
							title={
								wsConnected
									? "Refresh integration status from agent"
									: "Agent is not connected"
							}
							className="btn-outline flex items-center gap-1.5 px-3 min-h-[44px] md:min-h-0 text-sm disabled:opacity-50 disabled:cursor-not-allowed"
						>
							<RefreshCw
								className={`h-4 w-4 ${refreshing ? "animate-spin" : ""}`}
							/>
							{refreshing ? "Refreshing..." : "Refresh status"}
						</button>
					)}
					<Link
						to={editHref}
						className="btn-primary flex items-center gap-1.5 px-3 min-h-[44px] md:min-h-0 text-sm"
					>
						{canEditPolicies ? "Edit in Policies" : "View in Policies"}
						<ExternalLink className="h-4 w-4" />
					</Link>
				</div>
			</div>
			{refreshMessage?.text && (
				<p
					className={`text-sm ${refreshMessage.isError ? "text-danger-600 dark:text-danger-400" : "text-success-600 dark:text-success-400"}`}
				>
					{refreshMessage.text}
				</p>
			)}

			<div className="flex flex-col gap-3">
				{failedUnknown(readinessState) && (
					<StatusRow
						icon={AlertTriangle}
						tone="warning"
						title="PatchMon could not check whether this host is ready for a snapshot"
					>
						<p>{loadErrorText(readinessState.error)}</p>
						<button
							type="button"
							onClick={() => readinessState.refetch()}
							className="min-h-[44px] md:min-h-0 font-medium underline"
						>
							Try again
						</button>
					</StatusRow>
				)}
				{notReady && (
					<StatusRow
						icon={AlertTriangle}
						tone="warning"
						title={
							notReady.outcome === PATCHED_WITHOUT
								? "This host will be patched without a snapshot"
								: "This host will not be patched until it is ready for a snapshot"
						}
					>
						<NotReadyReason entry={notReady} />
					</StatusRow>
				)}
				{pending.pending && !pending.queued && (
					<StatusRow
						icon={Send}
						tone="warning"
						title="Pending configuration changes"
					>
						<p>
							{canManageHosts
								? "Use Apply to send them to the agent. "
								: "Someone who can manage hosts needs to apply them. "}
							{CONNECTED_AGENTS_NOTE}
						</p>
						{canManageHosts && onApply && (
							<button
								type="button"
								onClick={onApply}
								className="btn-warning mt-2 flex items-center gap-1.5 px-3 min-h-[44px] md:min-h-0 text-xs"
							>
								<Send className="h-3.5 w-3.5" />
								Apply
							</button>
						)}
					</StatusRow>
				)}
				{pending.queued && (
					<StatusRow
						icon={Clock}
						tone="info"
						title="Queued for the next check-in"
					>
						Apply was requested
						{pending.queuedAt ? ` on ${formatDate(pending.queuedAt)}` : ""}{" "}
						while the agent was offline. The changes are sent when it next
						connects.
					</StatusRow>
				)}
				{pending.reapply && (
					<StatusRow
						icon={AlertTriangle}
						tone="warning"
						title="Settings will be sent again"
					>
						A delivery failed
						{pending.reapplySince
							? ` on ${formatDate(pending.reapplySince)}`
							: ""}
						. The host's settings are sent again when the agent next connects,
						or on the next Apply.
					</StatusRow>
				)}
				{docker?.state === "blocked_by_policy" && (
					<StatusRow
						icon={ShieldAlert}
						tone="danger"
						title="Docker: blocked by policy.yaml on host"
					>
						<p>{docker.message}</p>
						<p className="mt-1">{lockFix("allow_docker_socket", osType)}</p>
					</StatusRow>
				)}
				{docker?.state === "unavailable" && (
					<StatusRow icon={XCircle} tone="info" title="Docker: unavailable">
						{docker.message || "The agent cannot reach Docker on this host."}
					</StatusRow>
				)}
				{docker?.state === "ready" && (
					<StatusRow icon={CheckCircle2} tone="success" title="Docker: ready">
						{docker.message}
					</StatusRow>
				)}
				{complianceStatus}
				{macNote}
			</div>

			{error && !effective ? (
				<div className="bg-danger-50 dark:bg-danger-900/30 border border-danger-200 dark:border-danger-700 rounded-md p-4">
					<div className="flex">
						<AlertTriangle className="h-5 w-5 text-danger-400" />
						<div className="ml-3">
							<h3 className="text-sm font-medium text-danger-800 dark:text-danger-200">
								Could not load the host's policy
							</h3>
							<p className="text-sm text-danger-700 dark:text-danger-300 mt-1">
								{error?.response?.data?.error || error.message}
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
			) : isLoading ? (
				<div className="flex items-center justify-center h-32">
					<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
				</div>
			) : (
				sections.map((section) => (
					<section key={section.id} className="card p-4 sm:p-6 flex flex-col">
						<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-4">
							{section.title}
						</h3>
						<div className="flex flex-col gap-3">
							{section.id === "reporting" && <HostDownOffNotice />}
							{section.id === "integrations" &&
								effective.compliance_scan_interval_state && (
									<ScanIntervalNotice
										hostId={hostId}
										state={effective.compliance_scan_interval_state}
										minutes={
											effective.integrations?.compliance_scan_interval_minutes
										}
										canManageHosts={canManageHosts}
									/>
								)}
							<div className="md:hidden flex flex-col gap-3" data-glass-table>
								{section.rows.map((row) => (
									<div
										key={row.key}
										className="rounded-lg border border-secondary-200 dark:border-secondary-600 p-3 flex flex-col gap-1.5"
									>
										<p className="text-sm font-medium text-secondary-900 dark:text-white">
											{row.label}
										</p>
										<div className="text-sm text-secondary-700 dark:text-secondary-200">
											<ValueText row={row} />
											{sendAgain(row)}
										</div>
										<SourceBadge source={row.source} />
										<LockNote row={row} />
									</div>
								))}
							</div>
							<TableShell className="hidden md:block" unbounded>
								<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
									<thead className="bg-secondary-50 dark:bg-secondary-700">
										<tr>
											<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap w-1/4">
												Setting
											</th>
											<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
												Value
											</th>
											<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
												Comes from
											</th>
										</tr>
									</thead>
									<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
										{section.rows.map((row) => (
											<tr
												key={row.key}
												className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors align-top"
											>
												<td className="px-3 sm:px-4 py-2 text-sm font-medium text-secondary-900 dark:text-white whitespace-nowrap">
													{row.label}
												</td>
												<td className="px-3 sm:px-4 py-2 text-sm text-secondary-900 dark:text-white">
													<ValueText row={row} />
													{sendAgain(row)}
													<LockNote row={row} />
												</td>
												<td className="px-3 sm:px-4 py-2 text-sm whitespace-nowrap">
													<SourceBadge source={row.source} />
												</td>
											</tr>
										))}
									</tbody>
								</table>
							</TableShell>
						</div>
					</section>
				))
			)}

			{locks.length > 0 && (
				<section className="card p-4 sm:p-6 flex flex-col">
					<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-1">
						Host's policy.yaml
					</h3>
					<p className="text-sm text-secondary-600 dark:text-secondary-300 mb-4">
						What the agent reported the host allows. Only someone with root on
						the host can change these.
					</p>
					<ul className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-2">
						{locks.map((l) => (
							<li
								key={l.key}
								className="flex items-center justify-between gap-2 rounded-lg border border-secondary-200 dark:border-secondary-600 px-3 py-2"
							>
								<span className="min-w-0">
									<span className="block text-sm text-secondary-900 dark:text-white">
										{l.label}
									</span>
									<span className="block text-xs font-mono text-secondary-500 dark:text-secondary-400 [overflow-wrap:anywhere]">
										{l.key}
									</span>
								</span>
								<span
									className={`${l.allowed ? "badge-success" : "badge-danger"} flex-shrink-0`}
								>
									{l.allowed ? "Allowed" : "Forbidden"}
								</span>
							</li>
						))}
					</ul>
				</section>
			)}
		</div>
	);
};

export default HostPolicyTab;

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { RefreshCw, RotateCcw } from "lucide-react";
import { useToast } from "../../contexts/ToastContext";
import { formatDate } from "../../utils/api";
import {
	ACTIVE_REBOOT_STATUSES,
	CANCELLABLE_REBOOT_STATUSES,
	hostRebootsQueryKey,
	REBOOT_SOURCE_LABELS,
	rebootAPI,
	rebootErrorMessage,
	rebootStatusMeta,
} from "../../utils/rebootApi";
import TableShell from "../ui/TableShell";

export const RebootStatusBadge = ({ status }) => {
	const meta = rebootStatusMeta(status);
	return <span className={`${meta.badge} w-fit`}>{meta.label}</span>;
};

const formatDelay = (seconds) => {
	const n = Number(seconds) || 0;
	if (n === 0) return "None";
	if (n < 60) return `${n}s`;
	if (n % 60 === 0) return `${n / 60} min`;
	return `${Math.floor(n / 60)} min ${n % 60}s`;
};

const when = (value) => (value ? formatDate(value) : "-");

const sourceLabel = (source) => REBOOT_SOURCE_LABELS[source] || source || "-";

const RebootHistory = ({ hostId, canReboot }) => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const { data, isLoading, isError, refetch, isFetching } = useQuery({
		queryKey: hostRebootsQueryKey(hostId),
		queryFn: () => rebootAPI.getHistory(hostId, 20),
		enabled: !!hostId,
		refetchInterval: (query) =>
			(query.state.data || []).some((r) =>
				ACTIVE_REBOOT_STATUSES.includes(r.status),
			)
				? 10000
				: false,
	});

	const cancelMutation = useMutation({
		mutationFn: (rebootId) => rebootAPI.cancel(rebootId),
		onSuccess: (data) =>
			toast.success(
				data?.cancel_requested ? "Cancel requested" : "Reboot cancelled",
			),
		onError: (err) => toast.error(rebootErrorMessage(err)),
		onSettled: () =>
			queryClient.invalidateQueries({ queryKey: hostRebootsQueryKey(hostId) }),
	});

	const reboots = data || [];

	const cancelButton = (reboot, mobile = false) =>
		canReboot && CANCELLABLE_REBOOT_STATUSES.includes(reboot.status) ? (
			<button
				type="button"
				onClick={() => cancelMutation.mutate(reboot.id)}
				disabled={cancelMutation.isPending}
				aria-label="Cancel reboot"
				className={`btn-outline text-xs px-2 py-1 disabled:opacity-50 disabled:cursor-not-allowed ${mobile ? "min-h-[44px] w-full" : ""}`}
			>
				Cancel
			</button>
		) : null;

	return (
		<div className="card p-4 sm:p-6 flex flex-col gap-4">
			<div className="flex items-center justify-between gap-3">
				<h3 className="text-base font-medium text-secondary-900 dark:text-white flex items-center gap-2">
					<RotateCcw className="h-4 w-4 text-secondary-500" />
					Reboot history
				</h3>
				<button
					type="button"
					onClick={() => refetch()}
					disabled={isFetching}
					aria-label="Refresh reboot history"
					className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center"
				>
					<RefreshCw
						className={`h-4 w-4 ${isFetching ? "animate-spin" : ""}`}
					/>
				</button>
			</div>

			{isLoading ? (
				<div className="flex justify-center py-6">
					<RefreshCw className="h-5 w-5 animate-spin text-secondary-400" />
				</div>
			) : isError ? (
				<p className="text-sm text-danger-600 dark:text-danger-400">
					Could not load reboot history.
				</p>
			) : reboots.length === 0 ? (
				<p className="text-sm text-secondary-500 dark:text-secondary-400">
					This host has not been rebooted from PatchMon yet.
				</p>
			) : (
				<>
					<TableShell className="hidden md:block">
						<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
							<thead className="bg-secondary-50 dark:bg-secondary-700">
								<tr>
									{[
										"Status",
										"Source",
										"Requested",
										"Delay",
										"Completed",
										"Details",
										"",
									].map((label, i) => (
										<th
											key={label || `col-${i}`}
											className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap"
										>
											{label}
										</th>
									))}
								</tr>
							</thead>
							<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
								{reboots.map((r) => (
									<tr
										key={r.id}
										className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors"
									>
										<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm">
											<RebootStatusBadge status={r.status} />
										</td>
										<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm text-secondary-900 dark:text-white">
											{sourceLabel(r.source)}
										</td>
										<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm text-secondary-900 dark:text-white">
											{when(r.created_at)}
											{r.requested_by_username && (
												<span className="block text-xs text-secondary-500 dark:text-secondary-400">
													{r.requested_by_username}
												</span>
											)}
										</td>
										<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm text-secondary-900 dark:text-white">
											{formatDelay(r.delay_seconds)}
										</td>
										<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm text-secondary-900 dark:text-white">
											{when(r.completed_at)}
										</td>
										<td className="px-3 sm:px-4 py-2 text-sm text-secondary-600 dark:text-secondary-300 max-w-xs">
											{r.error_message || "-"}
										</td>
										<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm text-right">
											{cancelButton(r)}
										</td>
									</tr>
								))}
							</tbody>
						</table>
					</TableShell>

					<div className="md:hidden flex flex-col gap-3" data-glass-table>
						{reboots.map((r) => (
							<div
								key={r.id}
								className="rounded-lg border border-secondary-200 dark:border-secondary-600 p-3 space-y-2"
							>
								<div className="flex items-center justify-between gap-2">
									<RebootStatusBadge status={r.status} />
									<span className="text-xs text-secondary-500 dark:text-secondary-400">
										{sourceLabel(r.source)}
									</span>
								</div>
								<dl className="grid grid-cols-2 gap-x-3 gap-y-1 text-sm">
									<dt className="text-secondary-500 dark:text-secondary-400">
										Requested
									</dt>
									<dd className="text-secondary-900 dark:text-white">
										{when(r.created_at)}
									</dd>
									<dt className="text-secondary-500 dark:text-secondary-400">
										Delay
									</dt>
									<dd className="text-secondary-900 dark:text-white">
										{formatDelay(r.delay_seconds)}
									</dd>
									<dt className="text-secondary-500 dark:text-secondary-400">
										Completed
									</dt>
									<dd className="text-secondary-900 dark:text-white">
										{when(r.completed_at)}
									</dd>
								</dl>
								{r.error_message && (
									<p className="text-sm text-secondary-600 dark:text-secondary-300">
										{r.error_message}
									</p>
								)}
								{cancelButton(r, true) && (
									<div className="pt-2 border-t border-secondary-200 dark:border-secondary-600">
										{cancelButton(r, true)}
									</div>
								)}
							</div>
						))}
					</div>
				</>
			)}
		</div>
	);
};

export default RebootHistory;

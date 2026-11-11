import { useMutation, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, RefreshCw, RotateCcw, X } from "lucide-react";
import { useId, useRef, useState } from "react";
import { useToast } from "../../contexts/ToastContext";
import {
	AGENT_UPDATE_REQUIRED_MESSAGE,
	clampSeconds,
	hostRebootsQueryKey,
	MAX_REBOOT_SECONDS,
	REBOOT_DELAY_OPTIONS,
	rebootAPI,
	rebootBlockReason,
	rebootErrorMessage,
} from "../../utils/rebootApi";
import ModalPortal from "../ui/ModalPortal";
import { useDialogFocus } from "../ui/useDialogFocus";

const hostLabel = (host) =>
	host?.friendly_name || host?.hostname || host?.id || "Unknown host";

const pluralHosts = (n) => `${n} ${n === 1 ? "host" : "hosts"}`;

const RebootHostsModal = ({ isOpen, onClose, hosts = [], onDone }) => {
	const titleId = useId();
	const delayId = useId();
	const staggerId = useId();
	const panelRef = useRef(null);
	const cancelRef = useRef(null);
	const queryClient = useQueryClient();
	const toast = useToast();
	const [delaySeconds, setDelaySeconds] = useState(0);
	const [staggerSeconds, setStaggerSeconds] = useState(0);
	const [error, setError] = useState(null);
	const [skippedRows, setSkippedRows] = useState(null);

	const isBulk = hosts.length > 1;
	const agentUpdateCount = hosts.filter(
		(h) => rebootBlockReason(h) === AGENT_UPDATE_REQUIRED_MESSAGE,
	).length;
	const policyBlockedCount = hosts.filter(
		(h) =>
			rebootBlockReason(h) !== null &&
			rebootBlockReason(h) !== AGENT_UPDATE_REQUIRED_MESSAGE,
	).length;
	const skippedUpFront = agentUpdateCount + policyBlockedCount;
	const hostById = new Map(hosts.map((h) => [h.id, h]));

	const close = () => {
		setError(null);
		setSkippedRows(null);
		setDelaySeconds(0);
		setStaggerSeconds(0);
		onClose?.();
	};

	useDialogFocus(panelRef, {
		isOpen,
		onClose: close,
		initialFocusRef: cancelRef,
	});

	const invalidate = (hostIds) => {
		for (const id of hostIds) {
			queryClient.invalidateQueries({ queryKey: hostRebootsQueryKey(id) });
			queryClient.invalidateQueries({ queryKey: ["host", id] });
		}
		queryClient.invalidateQueries({ queryKey: ["hosts"] });
	};

	const mutation = useMutation({
		mutationFn: () =>
			isBulk
				? rebootAPI.bulkReboot(
						hosts.map((h) => h.id),
						{ delay_seconds: delaySeconds, stagger_seconds: staggerSeconds },
					)
				: rebootAPI
						.rebootHost(hosts[0].id, { delay_seconds: delaySeconds })
						.then((data) => ({
							created: [{ host_id: hosts[0].id, reboot_id: data?.reboot?.id }],
							skipped: [],
						})),
		onSuccess: (result) => {
			invalidate(hosts.map((h) => h.id));
			const created = result.created.length;
			if (created > 0) {
				toast.success(
					isBulk
						? `Reboot requested for ${pluralHosts(created)}`
						: `Reboot requested for ${hostLabel(hosts[0])}`,
				);
			}
			onDone?.(result);
			if (result.skipped.length > 0) {
				if (created === 0) {
					toast.error(
						`No hosts were rebooted (${result.skipped.length} skipped)`,
					);
				} else {
					toast.warning(`${pluralHosts(result.skipped.length)} skipped`);
				}
				setSkippedRows(result.skipped);
				return;
			}
			close();
		},
		onError: (err) => setError(rebootErrorMessage(err)),
	});

	if (!isOpen || hosts.length === 0) return null;

	const showSummary = Array.isArray(skippedRows) && skippedRows.length > 0;
	const title = isBulk
		? `Reboot ${pluralHosts(hosts.length)}`
		: `Reboot ${hostLabel(hosts[0])}`;

	return (
		<ModalPortal>
			<div className="fixed inset-0 bg-black/50 flex items-center justify-center z-[120] p-4">
				<button
					type="button"
					onClick={close}
					className="fixed inset-0 cursor-default"
					aria-label="Close"
				/>
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-md w-full relative z-10 max-h-[85vh] flex flex-col"
				>
					<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex-shrink-0">
						<div className="flex items-center justify-between gap-3">
							<h3
								id={titleId}
								className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2 min-w-0"
							>
								<RotateCcw className="h-5 w-5 text-warning-600 flex-shrink-0" />
								<span className="truncate">
									{showSummary ? "Some hosts were skipped" : title}
								</span>
							</h3>
							<button
								type="button"
								onClick={close}
								aria-label="Close dialog"
								className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center"
							>
								<X className="h-5 w-5" />
							</button>
						</div>
					</div>

					<div className="px-6 py-4 space-y-4 flex-1 overflow-y-auto">
						{showSummary ? (
							<ul className="space-y-2" aria-label="Skipped hosts">
								{skippedRows.map((row) => (
									<li
										key={row.host_id}
										className="text-sm border border-secondary-200 dark:border-secondary-600 rounded-md px-3 py-2"
									>
										<p className="font-medium text-secondary-900 dark:text-white">
											{hostLabel(
												hostById.get(row.host_id) || { id: row.host_id },
											)}
										</p>
										<p className="text-secondary-600 dark:text-secondary-300">
											{row.reason || "Skipped"}
										</p>
									</li>
								))}
							</ul>
						) : (
							<>
								<p className="text-sm text-secondary-700 dark:text-secondary-300">
									{isBulk
										? "Each selected host will restart. Hosts with a reboot or patch run already in progress, or whose policy.yaml disallows reboots, are skipped."
										: "The host will restart and be unavailable until it boots again."}
								</p>
								<div className="p-3 bg-warning-50 dark:bg-warning-900/30 border border-warning-200 dark:border-warning-700 rounded-md flex gap-2">
									<AlertTriangle className="h-4 w-4 text-warning-600 dark:text-warning-400 flex-shrink-0 mt-0.5" />
									<p className="text-sm text-warning-800 dark:text-warning-200">
										Running services and user sessions will be interrupted.
									</p>
								</div>
								{isBulk && skippedUpFront > 0 && (
									<div className="text-xs text-secondary-600 dark:text-secondary-400">
										<p className="font-medium">
											{pluralHosts(skippedUpFront)} will be skipped:
										</p>
										<ul className="list-disc pl-5">
											{policyBlockedCount > 0 && (
												<li>
													{pluralHosts(policyBlockedCount)} with reboots
													disabled in policy.yaml
												</li>
											)}
											{agentUpdateCount > 0 && (
												<li>
													{pluralHosts(agentUpdateCount)} with an agent too old
													to reboot from PatchMon
												</li>
											)}
										</ul>
									</div>
								)}
								<div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
									<div>
										<label htmlFor={delayId} className="label mb-1">
											When
										</label>
										<select
											id={delayId}
											value={delaySeconds}
											onChange={(e) =>
												setDelaySeconds(clampSeconds(e.target.value))
											}
											className="w-full px-3 py-2 border border-secondary-300 dark:border-secondary-600 rounded-md bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white text-sm focus:ring-2 focus:ring-primary-500 focus:border-primary-500 min-h-[44px] sm:min-h-0"
										>
											{REBOOT_DELAY_OPTIONS.map((o) => (
												<option key={o.value} value={o.value}>
													{o.label}
												</option>
											))}
										</select>
									</div>
									{isBulk && (
										<div>
											<label htmlFor={staggerId} className="label mb-1">
												Seconds between hosts
											</label>
											<input
												id={staggerId}
												type="number"
												min={0}
												max={MAX_REBOOT_SECONDS}
												value={staggerSeconds}
												onChange={(e) =>
													setStaggerSeconds(clampSeconds(e.target.value))
												}
												className="input dark:bg-secondary-800 dark:text-white dark:border-secondary-600 min-h-[44px] sm:min-h-0"
											/>
										</div>
									)}
								</div>
								{error && (
									<div
										role="alert"
										className="p-3 bg-danger-50 dark:bg-danger-900 border border-danger-200 dark:border-danger-700 rounded-md"
									>
										<p className="text-sm text-danger-700 dark:text-danger-300">
											{error}
										</p>
									</div>
								)}
							</>
						)}
					</div>

					<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex justify-end gap-3 flex-shrink-0">
						{showSummary ? (
							<button
								ref={cancelRef}
								type="button"
								onClick={close}
								className="btn-primary min-h-[44px] sm:min-h-0"
							>
								Done
							</button>
						) : (
							<>
								<button
									ref={cancelRef}
									type="button"
									onClick={close}
									className="btn-outline min-h-[44px] sm:min-h-0"
								>
									Cancel
								</button>
								<button
									type="button"
									onClick={() => {
										setError(null);
										mutation.mutate();
									}}
									disabled={
										mutation.isPending ||
										(isBulk && skippedUpFront === hosts.length)
									}
									className="btn-danger gap-2 min-h-[44px] sm:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
								>
									{mutation.isPending && (
										<RefreshCw className="h-4 w-4 animate-spin" />
									)}
									{isBulk ? `Reboot ${pluralHosts(hosts.length)}` : "Reboot"}
								</button>
							</>
						)}
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

export default RebootHostsModal;

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { RefreshCw, Send, X } from "lucide-react";
import { useId, useRef, useState } from "react";
import {
	APPLY_DELIVERY,
	bulkApplySummary,
	CONNECTED_AGENTS_NOTE,
	MAX_BULK_APPLY_HOSTS,
	pendingConfigAPI,
} from "../../utils/pendingConfig";
import ModalPortal from "../ui/ModalPortal";
import { useDialogFocus } from "../ui/useDialogFocus";

const OUTCOMES = [
	{ key: APPLY_DELIVERY.SENT, label: "Sent now", badge: "badge-success" },
	{
		key: APPLY_DELIVERY.QUEUED,
		label: "Queued for next check-in",
		badge: "badge-primary",
	},
	{
		key: APPLY_DELIVERY.NOTHING,
		label: "Nothing pending",
		badge: "badge-secondary",
	},
	{
		key: APPLY_DELIVERY.DEFERRED,
		label: "Applying in the background",
		badge: "badge-warning",
	},
	{ key: APPLY_DELIVERY.FAILED, label: "Failed", badge: "badge-danger" },
];

const countKey = {
	[APPLY_DELIVERY.SENT]: "sent",
	[APPLY_DELIVERY.QUEUED]: "queued_for_next_check_in",
	[APPLY_DELIVERY.NOTHING]: "nothing_pending",
	[APPLY_DELIVERY.FAILED]: "failed",
	[APPLY_DELIVERY.DEFERRED]: "deferred",
};

const BulkApplyModal = ({
	isOpen,
	onClose,
	hostIds = [],
	hostNames,
	onDone,
}) => {
	const titleId = useId();
	const panelRef = useRef(null);
	const cancelRef = useRef(null);
	const queryClient = useQueryClient();
	const [result, setResult] = useState(null);
	const [error, setError] = useState(null);
	const ids = hostIds.slice(0, MAX_BULK_APPLY_HOSTS);

	const close = () => {
		setResult(null);
		setError(null);
		onClose?.();
	};

	useDialogFocus(panelRef, {
		isOpen,
		onClose: close,
		initialFocusRef: cancelRef,
	});

	const mutation = useMutation({
		mutationFn: () => pendingConfigAPI.applyHosts(ids),
		onSuccess: (data) => {
			setResult(data || {});
			queryClient.invalidateQueries({ queryKey: ["hosts"] });
			for (const id of ids) {
				queryClient.invalidateQueries({ queryKey: ["host-integrations", id] });
			}
			onDone?.(data);
		},
		onError: (err) =>
			setError(err?.response?.data?.error || "Failed to apply pending changes"),
	});

	if (!isOpen || ids.length === 0) return null;

	const summary = result ? bulkApplySummary(result) : null;
	const nameOf = (id) => hostNames?.get(id) || id;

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
					<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex-shrink-0 flex items-center justify-between gap-3">
						<h3
							id={titleId}
							className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2"
						>
							<Send className="h-5 w-5 text-warning-600" />
							{result ? "Apply results" : "Apply pending changes"}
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
					<div className="px-6 py-4 space-y-4 flex-1 overflow-y-auto">
						{summary ? (
							<>
								<p className="text-sm text-secondary-700 dark:text-secondary-200">
									{summary.message}
								</p>
								<ul className="flex flex-col gap-2" aria-label="Apply results">
									{OUTCOMES.map((o) => {
										const count = result[countKey[o.key]] || 0;
										if (!count) return null;
										const listed = result.host_ids?.[o.key] || [];
										return (
											<li
												key={o.key}
												className="border border-secondary-200 dark:border-secondary-600 rounded-md px-3 py-2"
											>
												<div className="flex items-center justify-between gap-2">
													<span className="text-sm font-medium text-secondary-900 dark:text-white">
														{o.label}
													</span>
													<span className={o.badge}>{count}</span>
												</div>
												{o.key !== APPLY_DELIVERY.NOTHING &&
													listed.length > 0 && (
														<p className="mt-1 text-xs text-secondary-600 dark:text-secondary-300 [overflow-wrap:anywhere]">
															{listed.map(nameOf).join(", ")}
															{count > listed.length
																? ` and ${count - listed.length} more`
																: ""}
														</p>
													)}
											</li>
										);
									})}
								</ul>
							</>
						) : (
							<>
								<p className="text-sm text-secondary-700 dark:text-secondary-200">
									Send the pending configuration changes of {ids.length}{" "}
									{ids.length === 1 ? "host" : "hosts"} to their agents. Hosts
									with nothing pending are left as they are.
								</p>
								<p className="text-sm text-secondary-600 dark:text-secondary-300">
									{CONNECTED_AGENTS_NOTE} Each agent updates config.yml and
									restarts.
								</p>
								{hostIds.length > MAX_BULK_APPLY_HOSTS && (
									<p className="text-xs text-warning-700 dark:text-warning-300">
										Only the first {MAX_BULK_APPLY_HOSTS} selected hosts are
										applied at once.
									</p>
								)}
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
						{result ? (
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
									disabled={mutation.isPending}
									className="btn-warning gap-2 min-h-[44px] sm:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
								>
									{mutation.isPending ? (
										<RefreshCw className="h-4 w-4 animate-spin" />
									) : (
										<Send className="h-4 w-4" />
									)}
									Apply
								</button>
							</>
						)}
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

export default BulkApplyModal;

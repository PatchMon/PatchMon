import { CheckCircle, RefreshCw, Send, X } from "lucide-react";
import { useId, useRef } from "react";
import {
	CONNECTED_AGENTS_NOTE,
	pendingChangeRows,
} from "../../utils/pendingConfig";
import ModalPortal from "../ui/ModalPortal";
import { useDialogFocus } from "../ui/useDialogFocus";

const ApplyPendingModal = ({
	isOpen,
	onClose,
	hostName,
	pendingConfig,
	connected,
	queued,
	onApply,
	isApplying,
}) => {
	const titleId = useId();
	const panelRef = useRef(null);
	const cancelRef = useRef(null);
	useDialogFocus(panelRef, { isOpen, onClose, initialFocusRef: cancelRef });

	if (!isOpen) return null;
	const rows = pendingChangeRows(pendingConfig || {});

	return (
		<ModalPortal>
			<div className="fixed inset-0 bg-black/50 flex items-center justify-center z-[120] p-4">
				<button
					type="button"
					onClick={onClose}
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
							Apply pending configuration
						</h3>
						<button
							type="button"
							onClick={onClose}
							aria-label="Close dialog"
							className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center"
						>
							<X className="h-5 w-5" />
						</button>
					</div>
					<div className="px-6 py-4 space-y-3 flex-1 overflow-y-auto">
						<p className="text-sm text-secondary-700 dark:text-secondary-200">
							These changes will be applied to the agent on{" "}
							<strong>{hostName}</strong>:
						</p>
						<ul className="space-y-1.5 text-sm text-secondary-700 dark:text-secondary-300">
							{rows.map((row) => (
								<li key={row.key} className="flex items-center gap-2">
									<CheckCircle className="h-4 w-4 text-warning-500 flex-shrink-0" />
									<span>
										{row.label}: <strong>{row.value}</strong>
									</span>
								</li>
							))}
						</ul>
						<p className="text-sm text-secondary-600 dark:text-secondary-300 border-t border-secondary-200 dark:border-secondary-600 pt-3">
							The agent&apos;s <strong>config.yml</strong> is updated and its{" "}
							<strong>service restarts</strong> on the host.
						</p>
						<p className="text-sm text-secondary-600 dark:text-secondary-300">
							{connected
								? CONNECTED_AGENTS_NOTE
								: "The agent is offline, so the changes are queued and applied when it next checks in."}
						</p>
						{queued && (
							<p className="text-xs text-secondary-500 dark:text-secondary-400">
								An Apply is already waiting for this host&apos;s agent to check
								in.
							</p>
						)}
					</div>
					<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex justify-end gap-3 flex-shrink-0">
						<button
							ref={cancelRef}
							type="button"
							onClick={onClose}
							className="btn-outline min-h-[44px] sm:min-h-0"
						>
							Cancel
						</button>
						<button
							type="button"
							onClick={onApply}
							disabled={isApplying}
							className="btn-warning gap-2 min-h-[44px] sm:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
						>
							{isApplying ? (
								<RefreshCw className="h-4 w-4 animate-spin" />
							) : (
								<Send className="h-4 w-4" />
							)}
							{isApplying ? "Applying..." : "Apply"}
						</button>
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

export default ApplyPendingModal;

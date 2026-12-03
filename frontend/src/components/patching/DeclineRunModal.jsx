import { Ban, RefreshCw, X } from "lucide-react";
import { useId, useRef, useState } from "react";
import ModalPortal from "../ui/ModalPortal";
import { useDialogFocus } from "../ui/useDialogFocus";

export const DECLINE_REASON_MAX = 500;

const DeclineRunModal = ({ hostName, onClose, onDecline, pending, error }) => {
	const panelRef = useRef(null);
	const titleId = useId();
	const fieldId = useId();
	const [reason, setReason] = useState("");
	const trimmed = reason.trim();
	const tooLong = [...trimmed].length > DECLINE_REASON_MAX;
	const close = () => {
		if (!pending) onClose();
	};
	useDialogFocus(panelRef, { isOpen: true, onClose: close });
	const submit = (e) => {
		e.preventDefault();
		if (!trimmed || tooLong || pending) return;
		onDecline(trimmed);
	};
	return (
		<ModalPortal>
			<div className="fixed inset-0 bg-black/50 flex items-center justify-center z-[120] p-4">
				<button
					type="button"
					onClick={close}
					className="fixed inset-0 cursor-default"
					aria-label="Close"
				/>
				<form
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					onSubmit={submit}
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-md w-full mx-4 relative z-10"
				>
					<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex items-center justify-between">
						<h3
							id={titleId}
							className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2"
						>
							<Ban className="h-5 w-5 text-danger-600 dark:text-danger-400" />
							Decline this run?
						</h3>
						<button
							type="button"
							onClick={close}
							disabled={pending}
							className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 disabled:opacity-50 disabled:cursor-not-allowed"
							aria-label="Close dialog"
						>
							<X className="h-5 w-5" />
						</button>
					</div>
					<div className="px-6 py-4 space-y-3">
						<p className="text-sm text-secondary-600 dark:text-white/80">
							{`${hostName} will not be patched by this run. The run is kept with your reason, and the person who asked for it can see why.`}
						</p>
						<div>
							<label htmlFor={fieldId} className="label">
								Reason
							</label>
							<textarea
								id={fieldId}
								value={reason}
								onChange={(e) => setReason(e.target.value)}
								rows={3}
								required
								aria-invalid={tooLong || undefined}
								className="input w-full"
								placeholder="For example: wait until after the release on Friday"
							/>
							<p
								className={`mt-1 text-xs ${
									tooLong
										? "text-danger-600 dark:text-danger-400"
										: "text-secondary-500 dark:text-secondary-400"
								}`}
							>
								{tooLong
									? `Keep the reason to ${DECLINE_REASON_MAX} characters.`
									: "Required."}
							</p>
						</div>
						{error && (
							<div
								role="alert"
								className="p-3 bg-danger-50 dark:bg-danger-900/40 border border-danger-300 dark:border-danger-700 rounded-md text-sm text-danger-700 dark:text-danger-200"
							>
								{error}
							</div>
						)}
					</div>
					<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex justify-end gap-3">
						<button
							type="button"
							onClick={close}
							disabled={pending}
							className="btn-outline min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed"
						>
							Cancel
						</button>
						<button
							type="submit"
							disabled={!trimmed || tooLong || pending}
							className="btn-danger inline-flex items-center gap-1.5 min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed"
						>
							{pending ? (
								<RefreshCw className="h-4 w-4 animate-spin" />
							) : (
								<Ban className="h-4 w-4" />
							)}
							{pending ? "Declining…" : "Decline run"}
						</button>
					</div>
				</form>
			</div>
		</ModalPortal>
	);
};

export default DeclineRunModal;

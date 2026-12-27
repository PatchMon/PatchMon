import { RefreshCw, X } from "lucide-react";
import { useId, useRef } from "react";
import ModalPortal from "../../../components/ui/ModalPortal";
import { useDialogFocus } from "../../../components/ui/useDialogFocus";

export const SubmitButton = ({ pending, disabled = false, children }) => (
	<button
		type="submit"
		disabled={pending || disabled}
		aria-busy={pending || undefined}
		className="btn-primary min-h-[44px] gap-2 disabled:cursor-not-allowed disabled:opacity-50 md:min-h-0"
	>
		{pending && <RefreshCw className="h-4 w-4 animate-spin" />}
		{children}
	</button>
);

export const CancelButton = ({ onClick, children = "Cancel" }) => (
	<button
		type="button"
		onClick={onClick}
		className="btn-outline min-h-[44px] md:min-h-0"
	>
		{children}
	</button>
);

const FleetDialog = ({
	title,
	icon: Icon,
	onClose,
	onSubmit,
	footer,
	wide = false,
	children,
}) => {
	const panelRef = useRef(null);
	const titleId = useId();
	useDialogFocus(panelRef, { isOpen: true, onClose });

	const submit = (event) => {
		event.preventDefault();
		event.stopPropagation();
		onSubmit?.();
	};

	return (
		<ModalPortal>
			<div className="fixed inset-0 z-[120] flex items-center justify-center bg-black/50 p-4">
				<button
					type="button"
					tabIndex={-1}
					onClick={onClose}
					className="fixed inset-0 cursor-default"
					aria-label="Close dialog"
				/>
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					className={`relative z-10 flex max-h-[90vh] w-full flex-col rounded-lg bg-white shadow-xl dark:bg-secondary-800 ${wide ? "max-w-2xl" : "max-w-lg"}`}
				>
					<form
						onSubmit={submit}
						noValidate
						className="flex min-h-0 flex-1 flex-col"
					>
						<div className="flex flex-shrink-0 items-center justify-between gap-3 border-b border-secondary-200 px-6 py-4 dark:border-secondary-600">
							<h3
								id={titleId}
								className="flex min-w-0 items-center gap-2 text-lg font-medium text-secondary-900 [overflow-wrap:anywhere] dark:text-white"
							>
								<Icon className="h-5 w-5 flex-shrink-0 text-primary-600 dark:text-primary-400" />
								{title}
							</h3>
							<button
								type="button"
								onClick={onClose}
								aria-label="Close"
								className="inline-flex min-h-[44px] min-w-[44px] flex-shrink-0 items-center justify-center rounded p-1 text-secondary-400 hover:bg-secondary-100 hover:text-secondary-600 dark:hover:bg-secondary-700 dark:hover:text-secondary-200 md:min-h-0 md:min-w-0"
							>
								<X className="h-5 w-5" />
							</button>
						</div>
						<div className="min-h-0 flex-1 space-y-4 overflow-y-auto px-6 py-5">
							{children}
						</div>
						<div className="flex flex-shrink-0 justify-end gap-3 border-t border-secondary-200 px-6 py-4 dark:border-secondary-600">
							{footer}
						</div>
					</form>
				</div>
			</div>
		</ModalPortal>
	);
};

export default FleetDialog;

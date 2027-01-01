import { X } from "lucide-react";
import { useId, useRef } from "react";
import ModalPortal from "../../components/ui/ModalPortal";
import { useDialogFocus } from "../../components/ui/useDialogFocus";

const NoticeDialog = ({ title, onClose, children }) => {
	const titleId = useId();
	const panelRef = useRef(null);
	useDialogFocus(panelRef, { isOpen: true, onClose });

	return (
		<ModalPortal>
			<div className="fixed inset-0 bg-black bg-opacity-50 flex items-center justify-center z-[120] p-4">
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-lg w-full max-h-[85vh] overflow-y-auto"
				>
					<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex items-start justify-between gap-3">
						<h3
							id={titleId}
							className="text-lg font-medium text-secondary-900 dark:text-white"
						>
							{title}
						</h3>
						<button
							type="button"
							onClick={onClose}
							aria-label="Close"
							className="text-secondary-400 hover:text-secondary-600 dark:text-white dark:hover:text-secondary-300 min-h-[44px] min-w-[44px] sm:min-h-0 sm:min-w-0 flex items-center justify-center"
						>
							<X className="h-5 w-5" />
						</button>
					</div>
					{children}
				</div>
			</div>
		</ModalPortal>
	);
};

export default NoticeDialog;

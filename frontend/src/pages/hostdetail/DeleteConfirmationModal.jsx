import { AlertTriangle } from "lucide-react";
import { useRef } from "react";
import OpenSnapshotsWarning from "../../components/host/OpenSnapshotsWarning";
import ModalPortal from "../../components/ui/ModalPortal";
import { useDialogFocus } from "../../components/ui/useDialogFocus";

const DeleteConfirmationModal = ({
	host,
	isOpen,
	onClose,
	onConfirm,
	isLoading,
}) => {
	const panelRef = useRef(null);
	const cancelRef = useRef(null);
	useDialogFocus(panelRef, {
		isOpen: Boolean(isOpen && host),
		onClose: () => {
			if (!isLoading) onClose();
		},
		initialFocusRef: cancelRef,
	});

	if (!isOpen || !host) return null;

	const modal = (
		<div className="fixed inset-0 bg-black bg-opacity-50 flex items-center justify-center z-[120]">
			<div
				ref={panelRef}
				role="alertdialog"
				aria-modal="true"
				aria-labelledby="delete-host-title"
				className="bg-white dark:bg-secondary-800 rounded-lg p-6 w-full max-w-md"
			>
				<div className="flex items-center gap-3 mb-4">
					<div className="w-10 h-10 bg-danger-100 dark:bg-danger-900 rounded-full flex items-center justify-center">
						<AlertTriangle className="h-5 w-5 text-danger-600 dark:text-danger-400" />
					</div>
					<div>
						<h3
							id="delete-host-title"
							className="text-lg font-semibold text-secondary-900 dark:text-white"
						>
							Delete Host
						</h3>
						<p className="text-sm text-secondary-600 dark:text-white">
							This action cannot be undone
						</p>
					</div>
				</div>

				<div className="mb-6">
					<p className="text-secondary-700 dark:text-white">
						Are you sure you want to delete the host{" "}
						<span className="font-semibold">"{host.friendly_name}"</span>?
					</p>
					<div className="mt-3 p-3 bg-danger-50 dark:bg-danger-900 border border-danger-200 dark:border-danger-700 rounded-md">
						<p className="text-sm text-danger-800 dark:text-danger-200">
							<strong>Warning:</strong> This will permanently remove the host
							and all its associated data, including package information and
							update history.
						</p>
					</div>
					<OpenSnapshotsWarning hostIds={[host.id]} />
				</div>

				<div className="flex justify-end gap-3">
					<button
						ref={cancelRef}
						type="button"
						onClick={onClose}
						className="btn-outline"
						disabled={isLoading}
					>
						Cancel
					</button>
					<button
						type="button"
						onClick={onConfirm}
						className="btn-danger"
						disabled={isLoading}
					>
						{isLoading ? "Deleting..." : "Delete Host"}
					</button>
				</div>
			</div>
		</div>
	);

	return <ModalPortal>{modal}</ModalPortal>;
};

export default DeleteConfirmationModal;

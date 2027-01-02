import { EyeIcon, EyeOffIcon, GripVertical, X } from "lucide-react";
import { useId, useRef, useState } from "react";
import ModalPortal from "./ModalPortal";
import { useDialogFocus } from "./useDialogFocus";

const ColumnSettingsModal = ({
	columns,
	onClose,
	onToggle,
	onReorder,
	onReset,
}) => {
	const titleId = useId();
	const panelRef = useRef(null);
	const [dragged, setDragged] = useState(null);
	useDialogFocus(panelRef, { isOpen: true, onClose });

	return (
		<ModalPortal>
			<div className="fixed inset-0 bg-black bg-opacity-50 flex items-center justify-center z-[120] p-4">
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-lg w-full max-h-[85vh] flex flex-col"
				>
					<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex-shrink-0">
						<div className="flex items-center justify-between">
							<h3
								id={titleId}
								className="text-lg font-medium text-secondary-900 dark:text-white"
							>
								Column Settings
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
						<p className="text-sm text-secondary-600 dark:text-white mt-2">
							Drag to reorder columns or toggle visibility
						</p>
					</div>
					<ul className="px-6 py-4 flex-1 overflow-y-auto space-y-1">
						{columns.map((column, index) => (
							<li
								key={column.id}
								draggable
								onDragStart={(e) => {
									setDragged(index);
									e.dataTransfer.effectAllowed = "move";
								}}
								onDragOver={(e) => {
									e.preventDefault();
									e.dataTransfer.dropEffect = "move";
								}}
								onDrop={(e) => {
									e.preventDefault();
									if (dragged !== null && dragged !== index)
										onReorder(dragged, index);
									setDragged(null);
								}}
								onDragEnd={() => setDragged(null)}
								className={`flex items-center justify-between p-2.5 border rounded-lg cursor-move w-full transition-colors border-secondary-200 dark:border-secondary-600 ${
									dragged === index
										? "opacity-50"
										: "hover:bg-secondary-50 dark:hover:bg-secondary-700"
								}`}
							>
								<span className="flex min-w-0 items-center gap-2.5">
									<GripVertical className="h-4 w-4 text-secondary-400 dark:text-white flex-shrink-0" />
									<span className="text-sm font-medium text-secondary-900 dark:text-white truncate">
										{column.label}
									</span>
								</span>
								<button
									type="button"
									onClick={() => onToggle(column.id)}
									aria-label={`${column.visible ? "Hide" : "Show"} ${column.label} column`}
									className={`p-1 rounded transition-colors flex-shrink-0 min-w-[44px] min-h-[44px] flex items-center justify-center ${
										column.visible
											? "text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300"
											: "text-secondary-400 hover:text-secondary-600 dark:text-white dark:hover:text-secondary-300"
									}`}
								>
									{column.visible ? (
										<EyeIcon className="h-4 w-4" />
									) : (
										<EyeOffIcon className="h-4 w-4" />
									)}
								</button>
							</li>
						))}
					</ul>
					<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex-shrink-0 flex justify-between">
						<button type="button" onClick={onReset} className="btn-outline">
							Reset to Default
						</button>
						<button type="button" onClick={onClose} className="btn-primary">
							Done
						</button>
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

export default ColumnSettingsModal;

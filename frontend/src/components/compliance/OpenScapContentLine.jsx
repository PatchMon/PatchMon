import { useQuery } from "@tanstack/react-query";
import { X } from "lucide-react";
import { useId, useRef, useState } from "react";
import ModalPortal from "../ui/ModalPortal";
import { useDialogFocus } from "../ui/useDialogFocus";
import OpenScapContentCard, { serverContentQuery } from "./OpenScapContentCard";

const contentText = (info) => {
	if (info.version) return `SSG ${info.version}`;
	return info.files?.length ? "version unknown" : "none on the server";
};

const ContentDialog = ({ onClose }) => {
	const panelRef = useRef(null);
	const titleId = useId();
	useDialogFocus(panelRef, { isOpen: true, onClose });
	return (
		<ModalPortal>
			<div className="fixed inset-0 bg-black/50 flex items-center justify-center z-[120] p-4">
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					tabIndex={-1}
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl w-full max-w-3xl max-h-[90vh] overflow-y-auto"
				>
					<div className="flex items-center justify-between gap-3 px-4 py-3 border-b border-secondary-200 dark:border-secondary-600">
						<h2
							id={titleId}
							className="text-lg font-medium text-secondary-900 dark:text-white"
						>
							OpenSCAP content on this server
						</h2>
						<button
							type="button"
							onClick={onClose}
							aria-label="Close"
							className="inline-flex items-center justify-center min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 text-secondary-500 hover:text-secondary-700 dark:text-secondary-300 dark:hover:text-white"
						>
							<X className="h-5 w-5" />
						</button>
					</div>
					<div className="p-4">
						<OpenScapContentCard />
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

const OpenScapContentLine = () => {
	const [open, setOpen] = useState(false);
	const { data: info } = useQuery(serverContentQuery);
	if (!info) return null;
	return (
		<>
			<button
				type="button"
				onClick={() => setOpen(true)}
				className="inline-flex items-center min-h-[44px] md:min-h-0 text-xs text-secondary-600 dark:text-secondary-300 hover:text-primary-600 dark:hover:text-primary-400 hover:underline"
			>
				OpenSCAP content: {contentText(info)}
			</button>
			{open && <ContentDialog onClose={() => setOpen(false)} />}
		</>
	);
};

export default OpenScapContentLine;

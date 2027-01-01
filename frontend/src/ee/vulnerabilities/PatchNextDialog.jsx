import { Wrench } from "lucide-react";
import NoticeDialog from "./NoticeDialog";

const hostsText = (n) =>
	n === 1 ? "1 host" : `${n.toLocaleString("en-GB")} hosts`;

const PatchNextDialog = ({ target, onClose, onPatch }) => {
	const n = target.presetHosts.length;
	return (
		<NoticeDialog title={`Still to do: ${hostsText(n)}`} onClose={onClose}>
			<p className="px-6 py-4 text-sm text-secondary-700 dark:text-secondary-200">
				{target.patchAll
					? `The first part is submitted. ${hostsText(n)} with more than one run can hold ${n === 1 ? "is" : "are"} left. Next you can install all pending updates there, including updates without a known CVE.`
					: `The first part is submitted. Next you can patch the other ${n === 1 ? "host" : hostsText(n)} with only the packages you chose.`}
			</p>
			<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex flex-wrap justify-end gap-2">
				<button
					type="button"
					onClick={onClose}
					className="btn-outline min-h-[44px] sm:min-h-0"
				>
					Not now
				</button>
				<button
					type="button"
					onClick={() => onPatch({ ...target, asNext: false })}
					className="btn-primary gap-2 min-h-[44px] sm:min-h-0"
				>
					<Wrench className="h-4 w-4" />
					{target.patchAll
						? `Patch all updates on ${hostsText(n)}`
						: `Patch ${hostsText(n)}`}
				</button>
			</div>
		</NoticeDialog>
	);
};

export default PatchNextDialog;

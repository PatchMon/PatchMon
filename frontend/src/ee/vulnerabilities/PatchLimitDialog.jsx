import { Wrench } from "lucide-react";
import NoticeDialog from "./NoticeDialog";
import { MAX_RUN_PACKAGES } from "./patchTarget";

const SHOWN_HOSTS = 5;
const count = (n) => n.toLocaleString("en-GB");
const hostsText = (n) => (n === 1 ? "1 host" : `${count(n)} hosts`);

const PatchLimitDialog = ({ target, onClose, onPatch }) => {
	const over = target.tooMany;
	const rest = target.presetHosts.length;
	const allOnOver = { patchAll: true, presetHosts: over };
	const others = { ...target, tooMany: [] };

	return (
		<NoticeDialog
			title={`More than ${MAX_RUN_PACKAGES} packages on ${hostsText(over.length)}`}
			onClose={onClose}
		>
			<div className="px-6 py-4 space-y-3 text-sm text-secondary-700 dark:text-secondary-200">
				<p>
					One patch run can install at most {MAX_RUN_PACKAGES} chosen packages.{" "}
					{over.length === 1 ? "This host needs" : "These hosts need"} more:
				</p>
				<ul className="space-y-1">
					{over.slice(0, SHOWN_HOSTS).map((h) => (
						<li key={h.id} className="flex justify-between gap-3">
							<span className="min-w-0 truncate" title={h.hostname}>
								{h.hostname || h.id}
							</span>
							<span className="tabular-nums whitespace-nowrap">
								{count(h.packages)} packages
							</span>
						</li>
					))}
					{over.length > SHOWN_HOSTS && (
						<li>and {count(over.length - SHOWN_HOSTS)} more</li>
					)}
				</ul>
				<p>
					You can install all their pending updates instead. That includes
					updates without a known CVE.
					{rest > 0 &&
						` The other ${rest === 1 ? "host" : hostsText(rest)} can be patched with only the packages you chose, in a separate step.`}
				</p>
			</div>
			<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex flex-wrap justify-end gap-2">
				<button
					type="button"
					onClick={onClose}
					className="btn-outline min-h-[44px] sm:min-h-0"
				>
					Cancel
				</button>
				{rest > 0 && (
					<button
						type="button"
						onClick={() => onPatch({ ...others, next: allOnOver })}
						className="btn-outline min-h-[44px] sm:min-h-0"
					>
						Patch the other {rest === 1 ? "host" : hostsText(rest)}
					</button>
				)}
				<button
					type="button"
					onClick={() =>
						onPatch({ ...allOnOver, next: rest > 0 ? others : undefined })
					}
					className="btn-primary gap-2 min-h-[44px] sm:min-h-0"
				>
					<Wrench className="h-4 w-4" />
					Patch all updates on {hostsText(over.length)}
				</button>
			</div>
		</NoticeDialog>
	);
};

export default PatchLimitDialog;

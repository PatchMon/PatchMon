import { Wrench } from "lucide-react";
import NoticeDialog from "./NoticeDialog";

const hostsText = (n) =>
	n === 1 ? "1 host" : `${n.toLocaleString("en-GB")} hosts`;

const SHOWN_HOSTS = 5;
const nameOf = (h) => h.hostname || h.id;
const more = (hosts) =>
	hosts.length > SHOWN_HOSTS
		? ` and ${(hosts.length - SHOWN_HOSTS).toLocaleString("en-GB")} more`
		: "";

const PatchNextDialog = ({ target, onClose, onPatch }) => {
	const hosts = target.presetHosts;
	const n = hosts.length;
	const notDone = target.notDone ?? [];
	const leftOut = target.leftOut ?? 0;
	const first =
		notDone.length > 0
			? "The rest of the first part is submitted."
			: "The first part is submitted.";
	return (
		<NoticeDialog
			title={`Still to do: ${hostsText(n + leftOut)}`}
			onClose={onClose}
		>
			<div className="px-6 py-4 space-y-3 text-sm text-secondary-700 dark:text-secondary-200">
				{notDone.length > 0 && (
					<p className="[overflow-wrap:anywhere]">
						No run was made for {hostsText(notDone.length)}:{" "}
						{notDone.slice(0, SHOWN_HOSTS).map(nameOf).join(", ")}
						{more(notDone)}. Patch {notDone.length === 1 ? "it" : "them"} again
						from the list.
					</p>
				)}
				<p>
					{target.patchAll
						? `${first} ${hostsText(n)} ${n === 1 ? "needs" : "need"} more packages than one run can install. Next you can install all pending updates there, including updates without a known CVE.`
						: `${first} Next you can patch the other ${n === 1 ? "host" : hostsText(n)} with only the packages you chose.`}
				</p>
				<ul>
					{hosts.slice(0, SHOWN_HOSTS).map((h) => (
						<li key={h.id} className="truncate" title={nameOf(h)}>
							{nameOf(h)}
						</li>
					))}
					{more(hosts) && <li>{more(hosts).trim()}</li>}
				</ul>
				{leftOut > 0 && (
					<p>
						{hostsText(leftOut)} outside the group you chose{" "}
						{leftOut === 1 ? "is" : "are"} not patched now. Come back for{" "}
						{leftOut === 1 ? "it" : "them"} with the next group.
					</p>
				)}
			</div>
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
					onClick={() =>
						onPatch({
							...target,
							asNext: false,
							notDone: undefined,
							leftOut: undefined,
						})
					}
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

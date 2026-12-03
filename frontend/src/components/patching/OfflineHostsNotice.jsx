import { WifiOff } from "lucide-react";

const MAX_NAMED = 5;

const targetName = (t) => t.friendly_name || t.hostname || t.hostId;

export default function OfflineHostsNotice({ targets, total, onLeaveOut }) {
	if (!targets?.length) return null;
	const names = Array.from(new Set(targets.map(targetName)));
	const shown = names.slice(0, MAX_NAMED);
	const more = names.length - shown.length;
	const single = total === 1;
	const oneOffline = targets.length === 1;
	return (
		<div
			role="status"
			className="flex flex-col sm:flex-row sm:items-start gap-3 p-3 rounded-lg bg-warning-50 dark:bg-warning-900/30 border border-warning-200 dark:border-warning-700"
		>
			<div className="flex items-start gap-2 min-w-0 flex-1">
				<WifiOff className="h-4 w-4 text-warning-600 dark:text-warning-400 mt-0.5 shrink-0" />
				<p className="text-sm text-warning-800 dark:text-warning-200 min-w-0 break-words">
					{single ? (
						<>
							<strong>This host is offline.</strong> The run is queued and
							starts when the host reconnects.
						</>
					) : (
						<>
							<strong>
								{targets.length} of {total} hosts {oneOffline ? "is" : "are"}{" "}
								offline:
							</strong>{" "}
							{shown.join(", ")}
							{more > 0 ? ` and ${more} more` : ""}.{" "}
							{oneOffline
								? "Its run is queued and starts when the host reconnects."
								: "Their runs are queued and start when each host reconnects."}
						</>
					)}
				</p>
			</div>
			{onLeaveOut && (
				<button
					type="button"
					onClick={onLeaveOut}
					className="btn-outline text-xs whitespace-nowrap min-h-[44px] sm:min-h-0 sm:py-1 shrink-0"
				>
					Leave offline hosts out
				</button>
			)}
		</div>
	);
}

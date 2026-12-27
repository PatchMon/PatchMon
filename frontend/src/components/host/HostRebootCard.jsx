import { useQuery } from "@tanstack/react-query";
import { ChevronRight, Power } from "lucide-react";
import { useId } from "react";
import { Link } from "react-router-dom";
import { useTick } from "../../hooks/useTick";
import { formatDate, formatRelativeTime } from "../../utils/api";
import {
	kernelMismatch,
	lastRebootSummary,
	rebootAction,
	rebootNeed,
} from "../../utils/hostRebootCard";
import { failedToLoad } from "../../utils/loadErrors";
import { rebootAPI } from "../../utils/rebootApi";
import { latestRebootQueryKey } from "../reboot/LatestRebootStatus";

const Row = ({ label, children }) => (
	<div>
		<p className="text-xs text-secondary-500 dark:text-white mb-1.5">{label}</p>
		<div className="text-sm text-secondary-900 dark:text-white">{children}</div>
	</div>
);

const NEED_BADGE = {
	yes: { className: "badge-warning", text: "Yes" },
	no: { className: "badge-success", text: "No" },
	unknown: { className: "badge-secondary", text: "Not known yet" },
};

const HostRebootCard = ({
	hostId,
	host,
	rebootState,
	canReboot,
	onReboot,
	framed = false,
}) => {
	const titleId = useId();
	const noteId = useId();
	const now = useTick(60000);
	const rebootsQuery = useQuery({
		queryKey: latestRebootQueryKey(hostId),
		queryFn: () => rebootAPI.listForHost(hostId, 1),
		enabled: Boolean(hostId),
	});
	const reboots = rebootsQuery.data;
	const need = rebootNeed(host);
	const kernels = kernelMismatch(host);
	const last = lastRebootSummary(reboots?.[0], now);
	const action = rebootAction(rebootState, canReboot, reboots?.[0]);
	const badge = NEED_BADGE[need.state];

	return (
		<section
			aria-labelledby={titleId}
			className={
				framed
					? "card p-4"
					: "pt-4 border-t border-secondary-200 dark:border-secondary-600"
			}
		>
			<div className="flex flex-wrap items-center justify-between gap-3 mb-4">
				<h3
					id={titleId}
					className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2"
				>
					<Power className="h-5 w-5 text-primary-600" />
					Reboot
				</h3>
				{action.show && (
					<button
						type="button"
						onClick={onReboot}
						disabled={!action.enabled}
						aria-describedby={action.note ? noteId : undefined}
						className="btn-outline gap-2 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
					>
						<Power className="h-4 w-4" />
						{rebootState?.available || !rebootState?.schedulable
							? "Reboot this host"
							: "Schedule a reboot"}
					</button>
				)}
			</div>
			{action.show && action.note && (
				<p
					id={noteId}
					className="text-sm text-secondary-600 dark:text-secondary-300 mb-4"
				>
					{action.note}
				</p>
			)}
			<div className="grid grid-cols-1 md:grid-cols-2 gap-4">
				<Row label="Reboot needed">
					<div className="flex flex-col gap-1">
						<span className={`${badge.className} w-fit`}>{badge.text}</span>
						{need.reason && (
							<span className="text-sm text-secondary-600 dark:text-secondary-300">
								{need.reason}
							</span>
						)}
					</div>
				</Row>
				<Row label="Last booted">
					{host?.boot_time ? (
						<span title={formatDate(host.boot_time)}>
							{formatRelativeTime(host.boot_time)}
						</span>
					) : (
						<span className="text-secondary-500 dark:text-secondary-300">
							Not reported by the agent
						</span>
					)}
				</Row>
				{kernels && (
					<Row label="Kernel">
						<span className="font-mono text-sm break-all">
							Running {kernels.running}, installed {kernels.installed}
						</span>
					</Row>
				)}
				<Row label="Last reboot request">
					{last ? (
						<div className="flex flex-col gap-1">
							<div className="flex flex-wrap items-center gap-2">
								<span className={`${last.badge} w-fit`}>{last.label}</span>
								{last.at && (
									<span
										className="text-xs text-secondary-600 dark:text-secondary-300"
										title={formatDate(last.at)}
									>
										{last.upcoming
											? formatDate(last.at)
											: formatRelativeTime(last.at)}
									</span>
								)}
								<span className="text-xs text-secondary-600 dark:text-secondary-300">
									{last.source}
								</span>
							</div>
							{last.reason && (
								<span className="text-sm text-secondary-600 dark:text-secondary-300">
									{last.reason}
								</span>
							)}
							{last.held && (
								<span className="text-sm text-warning-700 dark:text-warning-300">
									{last.held}{" "}
									{last.heldRunId && (
										<Link
											to={`/patching/runs/${encodeURIComponent(last.heldRunId)}`}
											className="font-medium underline"
										>
											Open the patch run
										</Link>
									)}
								</span>
							)}
							{last.error && (
								<span className="text-sm text-danger-700 dark:text-danger-300">
									{last.error}
								</span>
							)}
						</div>
					) : (
						<span className="text-secondary-500 dark:text-secondary-300">
							{failedToLoad(rebootsQuery)
								? "Could not be loaded"
								: "None requested from PatchMon"}
						</span>
					)}
				</Row>
			</div>
			<Link
				to="?tab=activity&type=reboot"
				className="mt-4 inline-flex items-center gap-1 min-h-[44px] md:min-h-0 text-sm font-medium text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 hover:underline"
			>
				Reboot history
				<ChevronRight className="h-4 w-4" />
			</Link>
		</section>
	);
};

export default HostRebootCard;

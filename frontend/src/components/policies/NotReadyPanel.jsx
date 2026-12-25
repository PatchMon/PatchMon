import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, ChevronDown, RefreshCw } from "lucide-react";
import { useId, useState } from "react";
import { readinessQuery } from "../../utils/hypervisorApi";
import {
	hostsCount,
	notReadySentences,
	outcomeCounts,
} from "../../utils/hypervisorText";
import NotReadyList from "./NotReadyList";

const NotReadyPanel = ({ policyId, count }) => {
	const listId = useId();
	const titleId = useId();
	const [open, setOpen] = useState(true);
	const { data, isFetching, isError, refetch } = useQuery({
		...readinessQuery({ policy_id: policyId }),
		enabled: count > 0,
	});
	const total = data?.total ?? count;
	if (!total) return null;
	const hosts = data?.hosts ?? [];
	const sentences = data ? notReadySentences(outcomeCounts(data)) : [];
	return (
		<section
			aria-labelledby={titleId}
			className="card p-4 border-l-4 border-l-warning-500 space-y-3"
		>
			<div className="flex flex-col md:flex-row md:items-start md:justify-between gap-3">
				<div className="flex items-start gap-3">
					<AlertTriangle className="h-5 w-5 text-warning-600 dark:text-warning-400 flex-shrink-0 mt-0.5" />
					<div>
						<h2
							id={titleId}
							className="text-sm font-medium text-secondary-900 dark:text-white"
						>
							{sentences[0] ??
								`${hostsCount(total)} ${total === 1 ? "is" : "are"} not ready for a snapshot`}
						</h2>
						{sentences.slice(1).map((s) => (
							<p
								key={s}
								className="text-sm font-medium text-secondary-900 dark:text-white"
							>
								{s}
							</p>
						))}
						<p className="text-sm text-secondary-600 dark:text-secondary-300">
							This policy takes a snapshot before patching, and PatchMon cannot
							take one for {total === 1 ? "this host" : "these hosts"}.
						</p>
					</div>
				</div>
				<div className="flex flex-wrap gap-2 flex-shrink-0">
					<button
						type="button"
						onClick={() => refetch()}
						disabled={isFetching}
						className="btn-outline gap-2 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
					>
						<RefreshCw
							className={`h-4 w-4 ${isFetching ? "animate-spin" : ""}`}
						/>
						Check again
					</button>
					<button
						type="button"
						aria-expanded={open}
						aria-controls={listId}
						onClick={() => setOpen((v) => !v)}
						className="btn-outline gap-2 min-h-[44px] md:min-h-0"
					>
						<ChevronDown
							className={`h-4 w-4 transition-transform duration-200 ${open ? "rotate-180" : ""}`}
						/>
						{open ? "Hide hosts" : "Show hosts"}
					</button>
				</div>
			</div>
			<div id={listId} hidden={!open} className="space-y-2">
				{isError && !data ? (
					<p className="text-sm text-danger-700 dark:text-danger-300">
						Could not load the list. Check again.
					</p>
				) : (
					hosts.length > 0 && (
						<div className="max-h-96 overflow-y-auto">
							<NotReadyList hosts={hosts} label="Hosts that are not ready" />
						</div>
					)
				)}
				{hosts.length > 0 && total > hosts.length && (
					<p className="text-sm text-secondary-600 dark:text-secondary-300">
						And {hostsCount(total - hosts.length)} more.
					</p>
				)}
			</div>
		</section>
	);
};

export default NotReadyPanel;

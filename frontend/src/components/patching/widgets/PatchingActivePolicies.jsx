import { formatDistanceToNow } from "date-fns";
import { ChevronRight, PlayCircle, RefreshCw } from "lucide-react";
import { Link } from "react-router-dom";
import { PatchRunStatusBadge } from "../../PatchRunStatusBadge";
import WidgetList from "../../ui/WidgetList";

const DISPLAY_LIMIT = 5;

const PatchingActivePolicies = ({ data }) => {
	const active_runs = data?.active_runs || [];
	const display_runs = active_runs.slice(0, DISPLAY_LIMIT);
	const has_more = active_runs.length > DISPLAY_LIMIT;

	return (
		<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
			<div className="flex flex-wrap items-center justify-between gap-2 mb-4 flex-shrink-0">
				<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
					Active Runs
				</h3>
				{active_runs.length > 0 && (
					<span className="inline-flex items-center gap-1.5 whitespace-nowrap text-xs font-medium px-2.5 py-1 rounded bg-blue-100 text-blue-800 dark:bg-blue-900/30 dark:text-blue-300">
						<RefreshCw className="h-3 w-3 animate-spin" />
						{active_runs.length} active
					</span>
				)}
			</div>

			{active_runs.length === 0 ? (
				<div className="flex flex-col items-center justify-center py-6 text-secondary-400 dark:text-white flex-1">
					<PlayCircle className="h-8 w-8 mb-2" />
					<p className="text-sm">No active runs</p>
				</div>
			) : (
				<div className="flex flex-col flex-1 min-h-0">
					<WidgetList
						rows={display_runs.map((run) => ({
							key: run.id,
							primary: (
								<Link
									to={`/patching/runs/${run.id}`}
									className="font-medium text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300 hover:underline break-words"
								>
									{run.hosts?.friendly_name ||
										run.hosts?.hostname ||
										run.host_id}
								</Link>
							),
							meta: (
								<>
									<PatchRunStatusBadge run={run} />
									<span className="whitespace-nowrap">
										{formatDistanceToNow(
											new Date(run.started_at || run.created_at),
											{ addSuffix: true },
										)}
									</span>
								</>
							),
						}))}
					/>
					<Link
						to="/patching?tab=runs"
						className="mt-3 flex items-center justify-center gap-1.5 w-full py-2 text-sm font-medium text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 hover:underline flex-shrink-0"
					>
						{has_more
							? `View all ${active_runs.length} active runs`
							: "View all runs"}
						<ChevronRight className="h-4 w-4" />
					</Link>
				</div>
			)}
		</div>
	);
};

export default PatchingActivePolicies;

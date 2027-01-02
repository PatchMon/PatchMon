import { useQuery } from "@tanstack/react-query";
import { Clock, History } from "lucide-react";
import { Link } from "react-router-dom";
import { formatDate } from "../../utils/api";
import { failedToLoad } from "../../utils/loadErrors";
import { patchingAPI } from "../../utils/patchingApi";
import LoadError from "../LoadError";
import { CompactPackageSummary } from "../PackageListDisplay";
import { PatchRunStatusBadge } from "../PatchRunStatusBadge";
import Tooltip from "../ui/Tooltip";
import OverviewCard from "./OverviewCard";

const SHOWN = 4;
const APPROVAL = "group:approval";

export const hostRunsPath = (hostId, status) => {
	const params = new URLSearchParams({ tab: "runs", host: hostId });
	if (status) params.set("status", status);
	return `/patching?${params}`;
};

const packageNames = (run) =>
	run.patch_type === "patch_package"
		? (run.package_names?.length ? run.package_names : [run.package_name])
				.filter(Boolean)
				.join(", ")
		: null;

const HostRunsCard = ({ hostId, actions, className }) => {
	const recent = useQuery({
		queryKey: ["patching-runs", hostId, "recent"],
		queryFn: () => patchingAPI.getRuns({ host_id: hostId, limit: SHOWN }),
		staleTime: 15 * 1000,
	});
	const waiting = useQuery({
		queryKey: ["patching-runs", hostId, "waiting-approval"],
		queryFn: () =>
			patchingAPI.getRuns({ host_id: hostId, status: APPROVAL, limit: 1 }),
		staleTime: 15 * 1000,
	});
	const waitingCount = waiting.data?.pagination?.total ?? 0;
	const runs = (recent.data?.runs ?? []).slice(
		0,
		waitingCount > 0 ? SHOWN - 1 : SHOWN,
	);

	return (
		<OverviewCard
			title="Recent patch runs"
			className={className}
			actions={actions}
			link={{ to: hostRunsPath(hostId), label: "View all runs of this host" }}
		>
			{waitingCount > 0 && (
				<Link
					to={hostRunsPath(hostId, APPROVAL)}
					className="mb-1 inline-flex items-center gap-1.5 min-h-[44px] md:min-h-0 text-sm font-medium text-warning-700 dark:text-warning-300 hover:underline"
				>
					<Clock className="h-4 w-4" aria-hidden="true" />
					{waitingCount === 1
						? "1 run is waiting for approval"
						: `${waitingCount} runs are waiting for approval`}
				</Link>
			)}
			<LoadError query={recent} what="the patch runs" compact />
			{recent.data && runs.length === 0 && (
				<div className="flex h-full flex-col items-center justify-center py-4 text-center">
					<History className="h-8 w-8 text-secondary-400 mb-2" />
					<p className="text-sm text-secondary-500 dark:text-white">
						No patch runs for this host yet
					</p>
				</div>
			)}
			{!failedToLoad(recent) && runs.length > 0 && (
				<ul className="divide-y divide-secondary-200 dark:divide-secondary-700">
					{runs.map((run) => {
						const at = run.completed_at || run.started_at || run.created_at;
						return (
							<li
								key={run.id}
								className="flex flex-wrap items-center gap-x-3 gap-y-1 py-1.5 text-sm xl:flex-nowrap xl:[&>*:not(:first-child)]:shrink-0 xl:[&>*]:whitespace-nowrap"
							>
								<span className="min-w-0 flex-1 basis-40 lg:basis-24 text-secondary-900 dark:text-white">
									<CompactPackageSummary run={run} />
								</span>
								<PatchRunStatusBadge run={run} />
								<span className="text-xs text-secondary-600 dark:text-secondary-300">
									{at ? formatDate(at) : "-"}
								</span>
								<Tooltip
									content={packageNames(run)}
									className="[overflow-wrap:anywhere]"
								>
									<Link
										to={`/patching/runs/${run.id}`}
										aria-label={`View run details, ${at ? formatDate(at) : run.id}`}
										className="inline-flex items-center min-h-[44px] md:min-h-0 font-medium text-primary-600 dark:text-primary-400 hover:underline"
									>
										View
									</Link>
								</Tooltip>
							</li>
						);
					})}
				</ul>
			)}
		</OverviewCard>
	);
};

export default HostRunsCard;

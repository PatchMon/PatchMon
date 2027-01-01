import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, ShieldCheck } from "lucide-react";
import { failedUnknown } from "../../utils/loadErrors";
import { patchingAPI } from "../../utils/patchingApi";
import { RUN_GROUPS } from "../../utils/runOutcome";
import LoadError from "../LoadError";

const approvalGroup = RUN_GROUPS.find((g) => g.id === "approval");
const failedGroup = RUN_GROUPS.find((g) => g.id === "failed");

export const needsYouCounts = (data) => ({
	approve: Number(data?.approve) || 0,
	failed: Number(data?.failed) || 0,
});

const RunsNeedYou = ({ onShowGroup }) => {
	const query = useQuery({
		queryKey: ["patching-runs", "needs-you"],
		queryFn: () => patchingAPI.getRunsNeedingYou(),
		staleTime: 15 * 1000,
	});
	if (failedUnknown(query)) {
		return <LoadError query={query} what="the runs that need you" compact />;
	}
	const counts = needsYouCounts(query.data);
	if (counts.approve === 0 && counts.failed === 0) return null;
	return (
		<section
			aria-label="Runs that need you"
			className="card p-3 sm:p-4 flex flex-col gap-2 sm:flex-row sm:flex-wrap sm:items-center sm:gap-4"
		>
			<h2 className="text-sm font-semibold text-secondary-900 dark:text-white">
				Needs you
			</h2>
			{counts.approve > 0 && (
				<button
					type="button"
					onClick={() => onShowGroup(approvalGroup)}
					className="inline-flex items-center gap-2 text-sm text-left text-primary-700 hover:underline dark:text-primary-300 min-h-[44px] md:min-h-0"
				>
					<ShieldCheck className="h-4 w-4 flex-shrink-0" />
					{counts.approve === 1
						? "1 run is waiting for your approval"
						: `${counts.approve} runs are waiting for your approval`}
				</button>
			)}
			{counts.failed > 0 && (
				<button
					type="button"
					onClick={() => onShowGroup(failedGroup)}
					className="inline-flex items-center gap-2 text-sm text-left text-danger-700 hover:underline dark:text-danger-300 min-h-[44px] md:min-h-0"
				>
					<AlertTriangle className="h-4 w-4 flex-shrink-0" />
					{counts.failed === 1
						? "1 run or dry run failed in the last 24 hours"
						: `${counts.failed} runs or dry runs failed in the last 24 hours`}
				</button>
			)}
		</section>
	);
};

export default RunsNeedYou;

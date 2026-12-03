import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, ShieldCheck } from "lucide-react";
import { patchingAPI } from "../../utils/patchingApi";
import { groupStatusValue, RUN_GROUPS } from "../../utils/runOutcome";

const DAY_MS = 24 * 60 * 60 * 1000;
const approvalGroup = RUN_GROUPS.find((g) => g.id === "approval");
const failedGroup = RUN_GROUPS.find((g) => g.id === "failed");

export const needsYouCounts = (approvalRuns, failedRuns, now = Date.now()) => ({
	approve: (approvalRuns || []).filter((r) => r.approval?.can_approve === true)
		.length,
	failed: (failedRuns || []).filter((r) => {
		const t = Date.parse(r.completed_at || r.updated_at || "");
		return Number.isFinite(t) && now - t < DAY_MS;
	}).length,
});

const RunsNeedYou = ({ onShowGroup }) => {
	const { data: approvalData } = useQuery({
		queryKey: ["patching-runs", "needs-you", "approval"],
		queryFn: () =>
			patchingAPI.getRuns({
				status: groupStatusValue(approvalGroup),
				limit: 200,
			}),
		staleTime: 15 * 1000,
	});
	const { data: failedData } = useQuery({
		queryKey: ["patching-runs", "needs-you", "failed"],
		queryFn: () =>
			patchingAPI.getRuns({
				status: groupStatusValue(failedGroup),
				limit: 100,
				sort_by: "completed_at",
				sort_dir: "desc",
			}),
		staleTime: 15 * 1000,
	});
	const counts = needsYouCounts(approvalData?.runs, failedData?.runs);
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
						? "1 run failed in the last 24 hours"
						: `${counts.failed} runs failed in the last 24 hours`}
				</button>
			)}
		</section>
	);
};

export default RunsNeedYou;

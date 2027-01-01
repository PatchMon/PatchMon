import {
	CheckCircle,
	ChevronRight,
	Clock,
	ListChecks,
	Shield,
	XCircle,
} from "lucide-react";
import { useNavigate } from "react-router-dom";
import CountUp from "../glass/CountUp";
import PageStats from "../layout/PageStats";
import StatPill from "../ui/StatPill";

const PatchingStats = ({
	summary = {},
	failed = false,
	showPolicies = true,
}) => {
	const navigate = useNavigate();
	return (
		<PageStats count={showPolicies ? 5 : 4}>
			<StatPill
				icon={ListChecks}
				iconClass="text-primary-600"
				label="Runs"
				value={<CountUp value={failed ? "-" : (summary.total_runs ?? 0)} />}
				onClick={() => navigate("/patching?tab=runs")}
				title="Runs without dry runs. View all runs"
			/>
			<StatPill
				icon={Clock}
				iconClass="text-blue-600"
				label="Active"
				value={
					<CountUp
						value={
							failed
								? "-"
								: (summary.queued ?? 0) +
									(summary.pending_validation ?? 0) +
									(summary.running ?? 0)
						}
					/>
				}
				onClick={() => navigate("/patching?tab=runs&status=active")}
				title="View queued, validating and running runs"
			/>
			<StatPill
				icon={CheckCircle}
				iconClass="text-green-600"
				label="Completed"
				short="Done"
				value={<CountUp value={failed ? "-" : (summary.completed ?? 0)} />}
				onClick={() => navigate("/patching?tab=runs&status=completed")}
				title="View completed runs"
			/>
			<StatPill
				icon={XCircle}
				iconClass="text-red-600"
				label="Failed"
				value={<CountUp value={failed ? "-" : (summary.failed ?? 0)} />}
				onClick={() => navigate("/patching?tab=runs&status=failed")}
				title="View failed runs"
			/>
			{showPolicies && (
				<StatPill
					icon={Shield}
					iconClass="text-secondary-600"
					label="Host Policies"
					short="Policies"
					value={<ChevronRight className="h-5 w-5" />}
					valueClass="text-primary-600 dark:text-primary-400"
					onClick={() => navigate("/policies")}
					title="Open Host Policies"
				/>
			)}
		</PageStats>
	);
};

export default PatchingStats;

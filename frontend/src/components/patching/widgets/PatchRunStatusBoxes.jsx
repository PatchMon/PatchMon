import { CheckCircle, Clock, ListChecks, XCircle } from "lucide-react";
import StatTileGrid from "../../compliance/widgets/StatTileGrid";

const PatchRunStatusBoxes = ({ data }) => {
	const summary = data?.summary || {};
	const total = summary.total_runs ?? 0;
	const active =
		(summary.queued ?? 0) +
		(summary.pending_validation ?? 0) +
		(summary.running ?? 0);
	const completed = summary.completed ?? 0;
	const failed = summary.failed ?? 0;

	const boxes = [
		{
			label: "Total Runs",
			short: "Total",
			value: total,
			Icon: ListChecks,
			icon_class: "text-primary-600",
			to: "/patching?tab=runs",
		},
		{
			label: "Active",
			value: active,
			Icon: Clock,
			icon_class: "text-blue-600",
			to: "/patching?tab=runs&status=active",
		},
		{
			label: "Completed",
			short: "Done",
			value: completed,
			Icon: CheckCircle,
			icon_class: "text-green-600",
			to: "/patching?tab=runs&status=completed",
		},
		{
			label: "Failed",
			value: failed,
			Icon: XCircle,
			icon_class: "text-red-600",
			to: "/patching?tab=runs&status=failed",
		},
	];

	return (
		<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
			<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-4 flex-shrink-0">
				Patch Run Status
			</h3>
			<StatTileGrid
				boxes={boxes}
				tileClassName="hover:shadow-card-hover dark:hover:shadow-card-hover-dark transition-shadow duration-200"
			/>
		</div>
	);
};

export default PatchRunStatusBoxes;

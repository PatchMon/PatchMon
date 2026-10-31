import { CheckCircle, Clock, ListChecks, XCircle } from "lucide-react";
import { Link } from "react-router-dom";
import CountUp from "../../glass/CountUp";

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
			<div className="grid grid-cols-2 gap-3 flex-1 min-h-0">
				{boxes.map((box) => {
					const Icon = box.Icon;
					return (
						<Link
							key={box.label}
							to={box.to}
							className="card p-4 text-left w-full hover:shadow-card-hover dark:hover:shadow-card-hover-dark transition-shadow duration-200"
						>
							<div className="flex items-center">
								<Icon
									className={`h-5 w-5 ${box.icon_class} mr-2 flex-shrink-0`}
								/>
								<div>
									<p className="text-sm text-secondary-500 dark:text-white">
										{box.label}
									</p>
									<p className="text-xl font-semibold text-secondary-900 dark:text-white">
										<CountUp value={box.value} />
									</p>
								</div>
							</div>
						</Link>
					);
				})}
			</div>
		</div>
	);
};

export default PatchRunStatusBoxes;

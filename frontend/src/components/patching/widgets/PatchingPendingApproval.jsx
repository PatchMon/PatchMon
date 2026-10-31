import { AlertTriangle, CheckSquare, Clock, Play } from "lucide-react";
import { Link } from "react-router-dom";
import StatTileGrid from "../../compliance/widgets/StatTileGrid";

const PatchingPendingApproval = ({ data }) => {
	const summary = data?.summary || {};
	const pending_validation = summary.pending_validation ?? 0;
	const pending_approval = summary.pending_approval ?? 0;
	const validated = summary.validated ?? 0;
	const running = summary.running ?? 0;

	// "Needs action" groups every run that's waiting for a human decision:
	// a validated dry-run that needs sign-off, an approval submission that
	// hasn't been acted on, and a stalled dry-run that may need retrying.
	const needs_action = pending_validation + pending_approval + validated;

	const boxes = [
		{
			label: "Pending Validation",
			short: "Validation",
			value: pending_validation,
			Icon: Clock,
			icon_class: "text-amber-500",
			highlight: pending_validation > 0,
			to: "/patching?tab=runs&status=pending_validation",
		},
		{
			label: "Pending Approval",
			short: "Approval",
			value: pending_approval,
			Icon: CheckSquare,
			icon_class: "text-amber-500",
			highlight: pending_approval > 0,
			to: "/patching?tab=runs&status=pending_approval",
		},
		{
			label: "Awaiting Approval",
			short: "Awaiting",
			value: validated,
			Icon: AlertTriangle,
			icon_class: "text-amber-600",
			highlight: validated > 0,
			to: "/patching?tab=runs&status=validated",
		},
		{
			label: "Running",
			value: running,
			Icon: Play,
			icon_class: "text-green-500",
			highlight: false,
			to: "/patching?tab=runs&status=running",
		},
	];

	return (
		<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
			<div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1 mb-4 flex-shrink-0">
				<h3 className="min-w-0 text-lg font-medium text-secondary-900 dark:text-white">
					Pending Approval
				</h3>
				{needs_action > 0 && (
					<span className="inline-flex flex-shrink-0 items-center gap-1 whitespace-nowrap px-2 py-0.5 rounded text-xs font-medium bg-amber-100 text-amber-800 dark:bg-amber-900/30 dark:text-amber-300">
						<AlertTriangle className="h-3 w-3" />
						{needs_action} {needs_action === 1 ? "needs" : "need"} action
					</span>
				)}
			</div>
			<StatTileGrid
				boxes={boxes.map((box) => ({
					...box,
					className: box.highlight
						? "border border-amber-400 dark:border-amber-600 bg-amber-50 dark:bg-amber-900/10"
						: "",
				}))}
				tileClassName="hover:shadow-card-hover dark:hover:shadow-card-hover-dark transition-shadow duration-200"
			/>
			{needs_action > 0 && (
				<Link
					to="/patching?tab=runs&status=validated"
					className="mt-3 flex items-center justify-center gap-1.5 w-full py-2 text-sm font-medium text-amber-600 hover:text-amber-700 dark:text-amber-400 dark:hover:text-amber-300 hover:underline flex-shrink-0"
				>
					Review {needs_action} run{needs_action !== 1 ? "s" : ""} needing
					action
				</Link>
			)}
		</div>
	);
};

export default PatchingPendingApproval;

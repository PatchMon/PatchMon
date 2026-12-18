import { formatDistanceToNow } from "date-fns";
import { BellOff, ChevronRight } from "lucide-react";
import { Link, useNavigate } from "react-router-dom";
import { humaniseIdentifier } from "../../../utils/humanise";
import WidgetList from "../../ui/WidgetList";

const DISPLAY_LIMIT = 5;

const SEVERITY_COLORS = {
	critical: "bg-red-100 text-red-700 dark:bg-red-900/30 dark:text-red-400",
	error:
		"bg-orange-100 text-orange-700 dark:bg-orange-900/30 dark:text-orange-400",
	warning:
		"bg-amber-100 text-amber-700 dark:bg-amber-900/30 dark:text-amber-400",
	informational:
		"bg-blue-100 text-blue-700 dark:bg-blue-900/30 dark:text-blue-400",
};

const STATUS_INDICATORS = {
	open: { color: "bg-red-500", pulse: true, label: "Open" },
	acknowledged: { color: "bg-blue-500", pulse: false, label: "Acked" },
	investigating: {
		color: "bg-indigo-500",
		pulse: false,
		label: "Investigating",
	},
	escalated: { color: "bg-orange-500", pulse: true, label: "Escalated" },
	silenced: { color: "bg-yellow-500", pulse: false, label: "Silenced" },
	done: { color: "bg-green-500", pulse: false, label: "Done" },
	resolved: { color: "bg-gray-400", pulse: false, label: "Resolved" },
};

const RecentAlerts = ({ alerts }) => {
	const navigate = useNavigate();
	const recent = (alerts || [])
		.sort((a, b) => new Date(b.created_at) - new Date(a.created_at))
		.slice(0, DISPLAY_LIMIT);

	const getStatus = (alert) => {
		const action = alert.current_state?.action?.toLowerCase() || "open";
		return STATUS_INDICATORS[action] || STATUS_INDICATORS.open;
	};

	return (
		<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
			<div className="flex items-center justify-between mb-4 flex-shrink-0">
				<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
					Recent Alerts
				</h3>
			</div>

			{recent.length === 0 ? (
				<div className="flex flex-col items-center justify-center py-6 text-secondary-400 dark:text-white flex-1">
					<BellOff className="h-8 w-8 mb-2" />
					<p className="text-sm">No recent alerts</p>
				</div>
			) : (
				<div className="flex flex-col flex-1 min-h-0">
					<WidgetList
						rows={recent.map((alert) => {
							const severity_lower =
								alert.severity?.toLowerCase() || "informational";
							const status = getStatus(alert);
							return {
								key: alert.id,
								onClick: () => navigate("/reporting?tab=alerts"),
								primary: (
									<span className="font-medium text-secondary-900 dark:text-white">
										{alert.title}
									</span>
								),
								meta: (
									<>
										<span
											className={`font-medium px-2 py-0.5 rounded ${
												SEVERITY_COLORS[severity_lower] ||
												SEVERITY_COLORS.informational
											}`}
										>
											{humaniseIdentifier(alert.severity)}
										</span>
										<span className="flex items-center gap-1.5">
											<span
												className={`h-2 w-2 rounded-full ${status.color} ${
													status.pulse ? "animate-pulse" : ""
												}`}
											/>
											<span className="text-secondary-600 dark:text-secondary-300">
												{status.label}
											</span>
										</span>
										<span className="whitespace-nowrap">
											{formatDistanceToNow(new Date(alert.created_at), {
												addSuffix: true,
											})}
										</span>
									</>
								),
							};
						})}
					/>
					<Link
						to="/reporting?tab=alerts"
						className="mt-3 flex items-center justify-center gap-1.5 w-full py-2 text-sm font-medium text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 hover:underline flex-shrink-0"
					>
						View all alerts
						<ChevronRight className="h-4 w-4" />
					</Link>
				</div>
			)}
		</div>
	);
};

export default RecentAlerts;

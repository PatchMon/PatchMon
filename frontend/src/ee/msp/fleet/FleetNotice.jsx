import { AlertTriangle, Info } from "lucide-react";

const TONES = {
	info: "bg-primary-50 border-primary-200 text-primary-800 dark:bg-primary-900/20 dark:border-primary-800 dark:text-primary-200",
	warning:
		"bg-warning-50 border-warning-200 text-warning-800 dark:bg-warning-900/30 dark:border-warning-700 dark:text-warning-200",
	danger:
		"bg-danger-50 border-danger-200 text-danger-800 dark:bg-danger-900/30 dark:border-danger-700 dark:text-danger-200",
};

const FleetNotice = ({ tone = "warning", role, children }) => {
	const Icon = tone === "info" ? Info : AlertTriangle;
	return (
		<div
			role={role}
			className={`flex items-start gap-2 rounded-md border p-3 text-sm ${TONES[tone]}`}
		>
			<Icon className="mt-0.5 h-4 w-4 flex-shrink-0" aria-hidden="true" />
			<div className="min-w-0 flex-1 [overflow-wrap:anywhere]">{children}</div>
		</div>
	);
};

export default FleetNotice;

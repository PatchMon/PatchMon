import { RotateCcw } from "lucide-react";
import { formatAlertType } from "../../utils/alertLabels";
import { humaniseIdentifier } from "../../utils/humanise";

const BADGE = "px-2 py-1 text-xs font-medium rounded";
const NEUTRAL = "bg-gray-100 text-gray-800 dark:bg-gray-700 dark:text-gray-200";

const SEVERITY_STYLES = {
	informational:
		"bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200",
	warning:
		"bg-yellow-100 text-yellow-800 dark:bg-yellow-900 dark:text-yellow-200",
	error:
		"bg-orange-100 text-orange-800 dark:bg-orange-900 dark:text-orange-200",
	critical:
		"bg-danger-100 text-danger-800 dark:bg-danger-900 dark:text-danger-200",
};

export const SeverityBadge = ({ severity }) => {
	const key = severity?.toLowerCase() || "informational";
	return (
		<span
			className={`${BADGE} ${SEVERITY_STYLES[key] || SEVERITY_STYLES.informational}`}
		>
			{severity}
		</span>
	);
};

const STATUS_STYLES = {
	acknowledged: "bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200",
	investigating:
		"bg-indigo-100 text-indigo-800 dark:bg-indigo-900 dark:text-indigo-200",
	escalated:
		"bg-orange-100 text-orange-800 dark:bg-orange-900 dark:text-orange-200",
	silenced:
		"bg-yellow-100 text-yellow-800 dark:bg-yellow-900 dark:text-yellow-200",
	done: "bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200",
	resolved: NEUTRAL,
};

export const StatusBadge = ({ alert }) => {
	const action = alert?.current_state?.action?.toLowerCase();
	if (!action) return <span className={`${BADGE} ${NEUTRAL}`}>Open</span>;
	return (
		<span
			className={`${BADGE} ${STATUS_STYLES[action] || STATUS_STYLES.acknowledged}`}
		>
			{humaniseIdentifier(action)}
		</span>
	);
};

const TYPE_STYLES = {
	server_update:
		"bg-purple-100 text-purple-800 dark:bg-purple-900 dark:text-purple-200",
	agent_update:
		"bg-indigo-100 text-indigo-800 dark:bg-indigo-900 dark:text-indigo-200",
	host_down:
		"bg-danger-100 text-danger-800 dark:bg-danger-900 dark:text-danger-200",
	host_reenrolled:
		"bg-amber-100 text-amber-800 dark:bg-amber-900 dark:text-amber-200",
};

const TYPE_ICONS = { host_reenrolled: RotateCcw };

export const TypeBadge = ({ type }) => {
	if (type == null || typeof type !== "string") {
		return <span className={`${BADGE} ${NEUTRAL}`}>-</span>;
	}
	const Icon = TYPE_ICONS[type];
	return (
		<span
			className={`inline-flex items-center gap-1 ${BADGE} ${TYPE_STYLES[type] || NEUTRAL}`}
		>
			{Icon && <Icon className="h-3 w-3" />}
			{formatAlertType(type)}
		</span>
	);
};

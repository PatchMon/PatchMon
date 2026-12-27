import InfoTooltip from "../../../components/ui/InfoTooltip";
import { statTone } from "../../../components/ui/StatPill";
import { ACTIVE_HOSTS_TEXT } from "./fleetText";

export const TH =
	"px-3 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap";
export const TD = "px-3 py-2 text-sm text-secondary-900 dark:text-white";
export const MUTED = "text-xs text-secondary-500 dark:text-secondary-400";

export const Count = ({ value, tone }) =>
	value == null ? (
		<span className={MUTED}>-</span>
	) : (
		<span
			className={`tabular-nums ${tone ? statTone(value > 0, tone).valueClass : ""}`}
		>
			{value}
		</span>
	);

export const ActiveHostsInfo = () => (
	<InfoTooltip
		content={ACTIVE_HOSTS_TEXT}
		label="About hosts in the last 30 days"
	/>
);

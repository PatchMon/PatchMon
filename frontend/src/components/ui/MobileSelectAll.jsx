import { CheckSquare, Square } from "lucide-react";

const TONES = {
	primary: "text-primary-600",
	danger: "text-danger-600",
};

const MobileSelectAll = ({
	checked,
	onToggle,
	label,
	checkedLabel = "Deselect all",
	disabled = false,
	tone = "primary",
	className = "",
}) => (
	<button
		type="button"
		onClick={onToggle}
		disabled={disabled}
		className={`md:hidden flex items-center gap-2 min-h-[44px] px-2 rounded-md text-sm font-medium text-secondary-700 dark:text-white disabled:opacity-40 disabled:cursor-not-allowed ${className}`}
	>
		{checked ? (
			<CheckSquare className={`h-5 w-5 flex-shrink-0 ${TONES[tone]}`} />
		) : (
			<Square className="h-5 w-5 flex-shrink-0 text-secondary-400" />
		)}
		<span>{checked ? checkedLabel : label}</span>
	</button>
);

export default MobileSelectAll;

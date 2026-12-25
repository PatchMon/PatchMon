import { CheckSquare, Square } from "lucide-react";

const OptionToggle = ({ checked, onChange, label, hint, disabled = false }) => (
	<button
		type="button"
		aria-pressed={checked}
		onClick={() => onChange(!checked)}
		disabled={disabled}
		className="flex items-start gap-2 text-left min-h-[44px] py-1 disabled:opacity-50 disabled:cursor-not-allowed"
	>
		{checked ? (
			<CheckSquare className="h-4 w-4 mt-0.5 flex-shrink-0 text-primary-600" />
		) : (
			<Square className="h-4 w-4 mt-0.5 flex-shrink-0 text-secondary-400" />
		)}
		<span>
			<span className="block text-xs font-medium text-secondary-700 dark:text-white">
				{label}
			</span>
			{hint && (
				<span className="block text-xs text-secondary-500 dark:text-secondary-300">
					{hint}
				</span>
			)}
		</span>
	</button>
);

export default OptionToggle;

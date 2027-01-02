import { Info, RefreshCw, Send } from "lucide-react";

const PendingApplyBar = ({
	onApply,
	applying,
	disabled,
	disabledReason,
	result,
	detail,
	scope = "this policy's hosts",
}) => (
	<div
		role="status"
		className="card p-4 flex flex-col md:flex-row md:items-center md:justify-between gap-3 border-l-4 border-l-warning-500"
	>
		<div className="flex items-start gap-3 min-w-0">
			<Info className="h-5 w-5 text-warning-600 dark:text-warning-400 flex-shrink-0 mt-0.5" />
			<div className="min-w-0">
				<p className="text-sm font-medium text-secondary-900 dark:text-white">
					Pending changes
				</p>
				<p className="text-sm text-secondary-600 dark:text-secondary-300">
					{detail || `Integration changes are waiting for ${scope}.`} Apply
					sends them: connected agents get the change now, offline agents at
					their next check-in, and hosts that are being patched or rebooted once
					that has finished.
				</p>
				{result && (
					<p
						className={`mt-1 text-sm ${
							result.kind === "warning"
								? "text-warning-700 dark:text-warning-300"
								: result.kind === "error"
									? "text-danger-600 dark:text-danger-400"
									: "text-secondary-700 dark:text-secondary-200"
						}`}
					>
						{result.text}
					</p>
				)}
				{disabled && disabledReason && (
					<p className="mt-1 text-xs text-secondary-500 dark:text-secondary-300">
						{disabledReason}
					</p>
				)}
			</div>
		</div>
		<button
			type="button"
			onClick={onApply}
			disabled={disabled || applying}
			className="btn-primary gap-2 min-h-[44px] md:min-h-0 flex-shrink-0 disabled:opacity-50 disabled:cursor-not-allowed"
		>
			{applying ? (
				<RefreshCw className="h-4 w-4 animate-spin" />
			) : (
				<Send className="h-4 w-4" />
			)}
			{applying ? "Applying" : "Apply"}
		</button>
	</div>
);

export default PendingApplyBar;

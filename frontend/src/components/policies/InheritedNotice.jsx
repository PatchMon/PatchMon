import { AlertTriangle, RefreshCw } from "lucide-react";

const InheritedNotice = ({ failed, onRetry, what }) =>
	failed ? (
		<div
			role="alert"
			className="p-3 bg-danger-50 dark:bg-danger-900 border border-danger-200 dark:border-danger-700 rounded-md flex flex-col sm:flex-row sm:items-center gap-2"
		>
			<AlertTriangle className="h-5 w-5 text-danger-600 dark:text-danger-400 flex-shrink-0" />
			<p className="text-sm text-danger-700 dark:text-danger-300 flex-1">
				Could not load the inherited settings from {what}. Saving waits until
				they load, so no setting is dropped.
			</p>
			<button
				type="button"
				onClick={onRetry}
				className="btn-danger text-xs min-h-[44px] md:min-h-0"
			>
				Try again
			</button>
		</div>
	) : (
		<p
			role="status"
			className="flex items-center gap-2 text-sm text-secondary-600 dark:text-secondary-300"
		>
			<RefreshCw className="h-4 w-4 animate-spin" />
			Loading inherited settings. Saving is available once they load.
		</p>
	);

export default InheritedNotice;

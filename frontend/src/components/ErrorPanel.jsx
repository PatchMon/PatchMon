import { AlertTriangle } from "lucide-react";
import { loadErrorText } from "../utils/loadErrors";

const ErrorPanel = ({
	error,
	onRetry,
	title = "Could not load data",
	children,
}) => (
	<div
		role="alert"
		className="bg-danger-50 dark:bg-danger-900/20 border border-danger-200 dark:border-danger-700 rounded-md p-4"
	>
		<div className="flex">
			<AlertTriangle className="h-5 w-5 flex-shrink-0 text-danger-400" />
			<div className="ml-3 min-w-0 flex-1">
				<h3 className="text-sm font-medium text-danger-800 dark:text-danger-200">
					{title}
				</h3>
				<p className="text-sm text-danger-700 dark:text-danger-300 mt-1 [overflow-wrap:anywhere]">
					{loadErrorText(error)}
				</p>
				{children}
				{onRetry && (
					<button
						type="button"
						onClick={() => onRetry()}
						className="mt-2 btn-danger text-xs min-h-[44px] sm:min-h-0"
					>
						Try again
					</button>
				)}
			</div>
		</div>
	</div>
);

export default ErrorPanel;

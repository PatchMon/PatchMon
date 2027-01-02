import { AlertTriangle, RefreshCw } from "lucide-react";

export const LicencePageLoading = () => (
	<div className="page-fallback-delayed flex items-center justify-center h-64">
		<RefreshCw
			className="h-8 w-8 animate-spin text-primary-600"
			aria-label="Loading"
		/>
	</div>
);

export const LicencePageError = ({
	title,
	message,
	onRetry,
	retryDisabled = false,
}) => (
	<div className="bg-danger-50 border border-danger-200 rounded-md p-4 dark:bg-danger-900/30 dark:border-danger-700">
		<div className="flex">
			<AlertTriangle className="h-5 w-5 text-danger-400" />
			<div className="ml-3">
				<h3 className="text-sm font-medium text-danger-800 dark:text-danger-200">
					{title}
				</h3>
				<p className="text-sm text-danger-700 dark:text-danger-300 mt-1">
					{message}
				</p>
				{onRetry && (
					<button
						type="button"
						onClick={onRetry}
						disabled={retryDisabled}
						className="mt-2 btn-danger text-xs min-h-[44px] md:min-h-0"
					>
						Try again
					</button>
				)}
			</div>
		</div>
	</div>
);

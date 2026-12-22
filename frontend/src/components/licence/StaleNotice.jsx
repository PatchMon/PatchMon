import { RefreshCw } from "lucide-react";
import { rateLimitText } from "../../utils/accountLink";
import { formatDate } from "../../utils/api";

const StaleNotice = ({ since, text, waitMs, fetching, onRetry }) => (
	<div className="flex flex-col gap-3 rounded-md border border-warning-200 bg-warning-50 p-3 text-sm text-warning-800 sm:flex-row sm:items-center sm:justify-between dark:border-warning-700 dark:bg-warning-900/30 dark:text-warning-200">
		<p role="status">
			As of {formatDate(since)}.{" "}
			{waitMs > 0 ? rateLimitText(Math.ceil(waitMs / 1000)) : text}
		</p>
		<button
			type="button"
			onClick={onRetry}
			disabled={fetching || waitMs > 0}
			className="btn-outline inline-flex min-h-[44px] w-fit flex-shrink-0 items-center gap-2"
		>
			{fetching && (
				<RefreshCw className="h-4 w-4 animate-spin" aria-hidden="true" />
			)}
			Try again
		</button>
	</div>
);

export default StaleNotice;

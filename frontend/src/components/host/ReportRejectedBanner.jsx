import { FileWarning } from "lucide-react";
import { formatDate, formatRelativeTime } from "../../utils/api";
import { hasRejectedReport } from "../../utils/hostStatus";

const ReportRejectedBanner = ({ host }) => {
	if (!hasRejectedReport(host)) return null;
	const limitIsFixed = [
		"report_too_many_packages",
		"report_too_many_entries",
		"report_text_too_long",
	].includes(host.report_rejected_reason);
	const lastInventory = host.last_full_report_at
		? formatRelativeTime(host.last_full_report_at)
		: null;

	return (
		<div
			role="alert"
			className="mb-4 p-3 sm:p-4 bg-warning-50 dark:bg-warning-900/20 border border-warning-300 dark:border-warning-600 rounded-lg"
		>
			<div className="flex items-start gap-2">
				<FileWarning className="h-5 w-5 text-warning-600 dark:text-warning-400 flex-shrink-0 mt-0.5" />
				<div className="min-w-0">
					<p className="text-sm font-medium text-warning-800 dark:text-warning-200">
						Package data is out of date
					</p>
					<p className="text-sm text-warning-700 dark:text-warning-300 mt-1 [overflow-wrap:anywhere]">
						The server has refused this host's package report since{" "}
						{formatDate(host.report_rejected_at)}.{" "}
						{host.report_rejected_message}
					</p>
					<p className="text-sm text-warning-700 dark:text-warning-300 mt-1">
						{lastInventory
							? `The last report the server accepted arrived ${lastInventory}. `
							: ""}
						{limitIsFixed
							? "The agent keeps checking in and retries the report at longer intervals."
							: "After raising the limit, press the Fetch Report button at the top of this page to send a new report now; otherwise the agent retries at longer intervals."}
					</p>
				</div>
			</div>
		</div>
	);
};

export default ReportRejectedBanner;

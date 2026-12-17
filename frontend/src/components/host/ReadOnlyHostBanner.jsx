import { useQuery } from "@tanstack/react-query";
import { Lock } from "lucide-react";
import { readOnlyHostsQuery } from "../../queries/pageQueries";
import { formatDate, formatDateOnly } from "../../utils/api";
import { isReadOnlyHost } from "../../utils/hostStatus";

export const hostRemovalDate = (host, summary) => {
	if (!summary?.removal_enabled || !summary.removal_after_days) return null;
	const since = new Date(host.read_only_at).getTime();
	if (!Number.isFinite(since)) return null;
	return new Date(since + summary.removal_after_days * 24 * 60 * 60 * 1000);
};

const ReadOnlyHostBanner = ({ host }) => {
	const readOnly = isReadOnlyHost(host);
	const { data: summary } = useQuery({
		...readOnlyHostsQuery,
		enabled: readOnly,
	});
	if (!readOnly) return null;
	const removal = hostRemovalDate(host, summary);

	return (
		<div
			role="status"
			className="mb-4 p-3 sm:p-4 bg-warning-50 dark:bg-warning-900/20 border border-warning-300 dark:border-warning-600 rounded-lg"
		>
			<div className="flex items-start gap-2">
				<Lock className="h-5 w-5 text-warning-600 dark:text-warning-400 flex-shrink-0 mt-0.5" />
				<div className="min-w-0">
					<p className="text-sm font-medium text-warning-800 dark:text-warning-200">
						This host is read-only
					</p>
					<p className="text-sm text-warning-700 dark:text-warning-300 mt-1">
						Your plan's host limit is exceeded, so PatchMon has accepted no
						reports from this host since {formatDate(host.read_only_at)} and
						runs no patching, scans or commands on it. The data on this page is
						from its last accepted report.
					</p>
					<p className="text-sm text-warning-700 dark:text-warning-300 mt-1">
						{removal
							? `It will be removed on ${formatDateOnly(removal)} unless it returns to service first. `
							: ""}
						It returns to service when the host limit is raised or older hosts
						are removed. The agent then reconnects within a few hours, or at
						once if you restart it.
					</p>
				</div>
			</div>
		</div>
	);
};

export default ReadOnlyHostBanner;

import { Lock } from "lucide-react";
import { formatDate } from "../../../utils/api";
import { isReadOnlyHost } from "../../../utils/hostStatus";

const ClientReadOnlyNotice = ({ host }) =>
	isReadOnlyHost(host) ? (
		<div
			role="status"
			className="flex items-start gap-2 rounded-lg border border-warning-300 bg-warning-50 p-3 dark:border-warning-600 dark:bg-warning-900/20 sm:p-4"
		>
			<Lock
				className="mt-0.5 h-5 w-5 flex-shrink-0 text-warning-600 dark:text-warning-400"
				aria-hidden="true"
			/>
			<div className="min-w-0 text-sm">
				<p className="font-medium text-warning-800 dark:text-warning-200">
					This host is read-only
				</p>
				<p className="mt-1 text-warning-700 dark:text-warning-300">
					PatchMon has accepted no reports from this host since{" "}
					{formatDate(host.read_only_at)}, and does not patch or scan it. The
					data on this page is from its last accepted report. Ask your provider
					about it.
				</p>
			</div>
		</div>
	) : null;

export default ClientReadOnlyNotice;

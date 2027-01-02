import { useQuery } from "@tanstack/react-query";
import { Lock } from "lucide-react";
import { Link } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useInWorkspace } from "../../ee/msp/workspaces/useInWorkspace";
import { readOnlyHostsQuery } from "../../queries/pageQueries";
import { formatDateOnly } from "../../utils/api";
import { LICENCE_SETTINGS_PATH } from "../../utils/license";

export const readOnlyHostsMessage = (
	summary,
	formatDay = formatDateOnly,
	inWorkspace = false,
) => {
	const count = summary?.read_only_hosts ?? 0;
	if (count < 1) return "";
	const hosts = count === 1 ? "1 host is" : `${count} hosts are`;
	const kept =
		"PatchMon keeps their last data but accepts no new reports from them.";
	if (inWorkspace) {
		return `${hosts} read-only because your licence has no room for more hosts. ${kept} Remove hosts you no longer need, or ask your provider.`;
	}
	const limit =
		typeof summary.max_hosts === "number"
			? `your plan allows ${summary.max_hosts} ${summary.max_hosts === 1 ? "host" : "hosts"}`
			: "your plan's host limit is exceeded";
	const removal =
		summary.removal_enabled && summary.removal_at
			? ` The first will be removed on ${formatDay(summary.removal_at)}.`
			: "";
	return `${hosts} read-only because ${limit}. ${kept}${removal} Upgrade your plan, or remove hosts you no longer need, to bring them back.`;
};

const ReadOnlyHostsBanner = () => {
	const { canManageLicense, canViewHosts } = useAuth();
	const inWorkspace = useInWorkspace();
	const allowed = canManageLicense() && canViewHosts();
	const { data: summary } = useQuery({
		...readOnlyHostsQuery,
		enabled: allowed,
	});
	const message = allowed
		? readOnlyHostsMessage(summary, undefined, inWorkspace)
		: "";
	if (!message) return null;

	return (
		<div
			role="status"
			className="mb-4 flex items-start gap-3 rounded-md border p-3 text-sm bg-warning-50 border-warning-200 text-warning-800 dark:bg-warning-900/30 dark:border-warning-700 dark:text-warning-200"
		>
			<Lock className="h-5 w-5 flex-shrink-0" />
			<p className="flex-1 min-w-0">
				{message}{" "}
				{inWorkspace ? null : summary.upgrade_url ? (
					<a
						href={summary.upgrade_url}
						target="_blank"
						rel="noopener noreferrer"
						className="underline font-medium"
					>
						Upgrade your plan
					</a>
				) : (
					<Link to={LICENCE_SETTINGS_PATH} className="underline font-medium">
						Open Licence settings
					</Link>
				)}
			</p>
		</div>
	);
};

export default ReadOnlyHostsBanner;

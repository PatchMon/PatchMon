import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, RefreshCw } from "lucide-react";
import { Link } from "react-router-dom";
import { latestRebootNotice, rebootAPI } from "../../utils/rebootApi";
import Tooltip from "../ui/Tooltip";

export const latestRebootQueryKey = (hostId) => [
	"host-reboots",
	hostId,
	"latest",
];

const pollInterval = (reboot) => {
	if (!reboot) return false;
	if (reboot.status === "sent" || reboot.status === "rebooting") return 5000;
	if (reboot.status === "queued") return 30000;
	return false;
};

const LatestRebootStatus = ({ hostId }) => {
	const { data } = useQuery({
		queryKey: latestRebootQueryKey(hostId),
		queryFn: () => rebootAPI.listForHost(hostId, 1),
		enabled: Boolean(hostId),
		refetchInterval: (query) => pollInterval(query.state.data?.[0]),
	});
	const notice = latestRebootNotice(data?.[0]);
	if (!notice) return null;
	const failed = notice.kind === "failed";
	const Icon = failed ? AlertTriangle : RefreshCw;
	return (
		<Tooltip content={notice.message} side="bottom">
			<Link
				to="?tab=activity&type=reboot"
				aria-label={`${notice.label}. ${notice.message} Open the reboot history.`}
				className={`inline-flex items-center gap-1 px-2 py-0.5 rounded text-xs font-medium min-h-[44px] md:min-h-0 transition-colors ${
					failed
						? "bg-danger-100 text-danger-800 dark:bg-danger-900 dark:text-danger-200 hover:bg-danger-200 dark:hover:bg-danger-800"
						: "bg-warning-100 text-warning-800 dark:bg-warning-900 dark:text-warning-200 hover:bg-warning-200 dark:hover:bg-warning-800"
				}`}
			>
				<Icon
					className={`h-3 w-3 ${!failed && notice.label === "Rebooting" ? "animate-spin" : ""}`}
				/>
				{notice.label}
			</Link>
		</Tooltip>
	);
};

export default LatestRebootStatus;

import { useQuery } from "@tanstack/react-query";
import { BellOff } from "lucide-react";
import { Link } from "react-router-dom";
import { alertsPageQuery } from "../../queries/pageQueries";
import { formatRelativeTime } from "../../utils/api";
import { SeverityBadge, StatusBadge } from "../alerting/alertBadges";
import LoadError from "../LoadError";
import Tooltip from "../ui/Tooltip";
import OverviewCard from "./OverviewCard";

const SHOWN = 3;

const HostAlertsCard = ({ hostId, className, shown = SHOWN }) => {
	const query = useQuery(
		alertsPageQuery({ host_id: hostId, page: 1, limit: SHOWN }),
	);
	const alerts = (query.data?.data ?? []).slice(0, shown);
	return (
		<OverviewCard
			title="Recent alerts"
			className={className}
			link={{
				to: `/reporting?tab=alerts&host=${encodeURIComponent(hostId)}`,
				label: "View all alerts of this host",
			}}
		>
			<LoadError query={query} what="the alerts" compact />
			{query.data && alerts.length === 0 && (
				<div className="flex h-full flex-col items-center justify-center py-4 text-center">
					<BellOff className="h-8 w-8 text-secondary-400 mb-2" />
					<p className="text-sm text-secondary-500 dark:text-white">
						No alerts for this host
					</p>
				</div>
			)}
			{alerts.length > 0 && (
				<ul className="divide-y divide-secondary-200 dark:divide-secondary-700">
					{alerts.map((alert) => (
						<li
							key={alert.id}
							className="flex flex-wrap items-center gap-x-3 gap-y-1 py-1.5 text-sm xl:flex-nowrap xl:[&>*:not(:first-child)]:shrink-0 xl:[&>*]:whitespace-nowrap"
						>
							<Tooltip
								content={alert.title}
								className="[overflow-wrap:anywhere]"
							>
								<Link
									to={`/reporting?tab=alerts&alert=${encodeURIComponent(alert.id)}`}
									className="flex items-center min-h-[44px] md:min-h-0 min-w-0 flex-1 basis-40 break-words lg:block lg:truncate font-medium text-primary-600 dark:text-primary-400 hover:underline"
								>
									{alert.title}
								</Link>
							</Tooltip>
							<SeverityBadge severity={alert.severity} />
							<StatusBadge alert={alert} />
							<span className="text-xs text-secondary-600 dark:text-secondary-300">
								{formatRelativeTime(alert.created_at)}
							</span>
						</li>
					))}
				</ul>
			)}
		</OverviewCard>
	);
};

export default HostAlertsCard;

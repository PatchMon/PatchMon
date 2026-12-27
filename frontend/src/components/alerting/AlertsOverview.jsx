import { useQuery } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react";
import { useNavigate } from "react-router-dom";
import { usePageRefresh } from "../../hooks/usePageRefresh";
import {
	alertAssigneesQuery,
	alertStatsQuery,
	alertsOverviewQuery,
} from "../../queries/pageQueries";
import { failedUnknown } from "../../utils/loadErrors";
import FailedCard from "../FailedCard";
import PageHeader, { HeaderIconButton } from "../layout/PageHeader";
import AlertStats from "./AlertStats";
import {
	AlertResponderWorkload,
	AlertSeverityDoughnut,
	AlertsByType,
	AlertVolumeTrend,
	DeliveryByDestination,
	RecentAlerts,
} from "./widgets";

const OVERVIEW_TITLES = [
	"Alert Volume Trend",
	"Alerts by Type",
	"Recent Alerts",
	"Responder Workload",
];

const AlertsOverview = () => {
	const navigate = useNavigate();
	const overviewQuery = useQuery(alertsOverviewQuery);
	const overview = overviewQuery.data;
	const noOverview = failedUnknown(overviewQuery);
	const statsQuery = useQuery(alertStatsQuery);
	const { data: statsData, isLoading: statsLoading } = statsQuery;
	const noStats = failedUnknown(statsQuery);
	const { data: usersData } = useQuery(alertAssigneesQuery);
	const { refresh, isRefreshing } = usePageRefresh([
		["alerts"],
		["alert-stats"],
	]);

	const stats = statsData || {};

	const openAlerts = (severity) => {
		const params = new URLSearchParams({ tab: "alerts" });
		if (severity !== "all") params.set("severity", severity);
		params.set("status", "open");
		navigate(`/reporting?${params.toString()}`);
	};

	return (
		<div className="space-y-6">
			<PageHeader
				actions={
					<HeaderIconButton
						icon={RefreshCw}
						label="Refresh alerts data"
						onClick={() => refresh()}
						disabled={isRefreshing}
						spinning={isRefreshing}
					/>
				}
			/>
			<AlertStats
				failed={noStats}
				stats={stats}
				loading={statsLoading}
				onSelect={openAlerts}
			/>
			<div className="motion-stagger grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4 sm:gap-6 auto-rows-[320px]">
				<DeliveryByDestination />
				{noStats ? (
					<FailedCard title="Alerts by Severity" query={statsQuery} />
				) : (
					<AlertSeverityDoughnut stats={stats} />
				)}
				{noOverview ? (
					OVERVIEW_TITLES.map((title) => (
						<FailedCard key={title} title={title} query={overviewQuery} />
					))
				) : (
					<>
						<AlertVolumeTrend overview={overview} />
						<AlertsByType overview={overview} />
						<RecentAlerts overview={overview} />
						<AlertResponderWorkload overview={overview} users={usersData} />
					</>
				)}
			</div>
		</div>
	);
};

export default AlertsOverview;

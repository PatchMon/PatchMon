import { useQuery } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react";
import { useNavigate } from "react-router-dom";
import { usePageRefresh } from "../../hooks/usePageRefresh";
import {
	alertAssigneesQuery,
	alertStatsQuery,
	alertsAllQuery,
} from "../../queries/pageQueries";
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

const AlertsOverview = () => {
	const navigate = useNavigate();
	const { data: allAlertsData } = useQuery(alertsAllQuery);
	const { data: statsData, isLoading: statsLoading } =
		useQuery(alertStatsQuery);
	const { data: usersData } = useQuery(alertAssigneesQuery);
	const { refresh, isRefreshing } = usePageRefresh([
		["alerts"],
		["alert-stats"],
	]);

	const allAlerts = allAlertsData || [];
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
			<AlertStats stats={stats} loading={statsLoading} onSelect={openAlerts} />
			<div className="motion-stagger grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4 sm:gap-6 auto-rows-[320px]">
				<DeliveryByDestination />
				<AlertSeverityDoughnut stats={stats} />
				<AlertVolumeTrend alerts={allAlerts} />
				<AlertsByType alerts={allAlerts} />
				<RecentAlerts alerts={allAlerts} />
				<AlertResponderWorkload alerts={allAlerts} users={usersData} />
			</div>
		</div>
	);
};

export default AlertsOverview;

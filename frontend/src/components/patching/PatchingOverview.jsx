import { useQuery } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react";
import { usePageRefresh } from "../../hooks/usePageRefresh";
import { patchingDashboardQuery } from "../../queries/pageQueries";
import ErrorPanel from "../ErrorPanel";
import PageHeader, { HeaderIconButton } from "../layout/PageHeader";
import PatchingStats from "./PatchingStats";
import {
	PatchingActivePolicies,
	PatchingPendingApproval,
	PatchingRecentRuns,
	PatchRunOutcomesDoughnut,
	PatchRunStatusBoxes,
	PatchRunsByType,
} from "./widgets";

const PatchingOverview = () => {
	const {
		data: dashboard,
		isLoading,
		error,
	} = useQuery(patchingDashboardQuery);
	const { refresh, isRefreshing } = usePageRefresh([
		patchingDashboardQuery.queryKey,
	]);

	const header = (
		<PageHeader
			actions={
				<HeaderIconButton
					icon={RefreshCw}
					label="Refresh patching data"
					onClick={() => refresh()}
					disabled={isRefreshing}
					spinning={isRefreshing}
				/>
			}
		/>
	);

	if (isLoading) {
		return (
			<>
				{header}
				<div className="page-fallback-delayed flex items-center justify-center h-64">
					<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
				</div>
			</>
		);
	}

	if (error && !dashboard) {
		return (
			<>
				{header}
				<ErrorPanel
					title="Could not load patching dashboard"
					error={error}
					onRetry={refresh}
				/>
			</>
		);
	}

	return (
		<div className="space-y-6">
			{header}
			<PatchingStats summary={dashboard?.summary || {}} />
			<div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4 sm:gap-6 motion-stagger">
				<PatchRunStatusBoxes data={dashboard} />
				<PatchRunOutcomesDoughnut data={dashboard} />
				<PatchingRecentRuns data={dashboard} />
				<PatchingPendingApproval data={dashboard} />
				<PatchRunsByType data={dashboard} />
				<PatchingActivePolicies data={dashboard} />
			</div>
		</div>
	);
};

export default PatchingOverview;

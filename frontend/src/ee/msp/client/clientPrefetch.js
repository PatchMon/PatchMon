import {
	dashboardStatsQuery,
	hostCountsQuery,
	hostFilterOptionsQuery,
	patchingDashboardQuery,
	vulnSummaryQuery,
} from "../../../queries/pageQueries";

const PAGES = {
	"/": ["can_view_dashboard", () => [dashboardStatsQuery]],
	"/hosts": ["can_view_hosts", () => [hostCountsQuery, hostFilterOptionsQuery]],
	"/patching": ["can_view_hosts", () => [patchingDashboardQuery]],
	"/vulnerabilities": ["can_view_hosts", () => [vulnSummaryQuery]],
};

export const clientPrefetchQueries = (pathname, permissions) => {
	const [permission, queries] = PAGES[pathname] ?? [];
	return permissions?.[permission] === true ? queries() : [];
};

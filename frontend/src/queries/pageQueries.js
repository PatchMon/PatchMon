import { dashboardAPI } from "../utils/api";

export const dashboardStatsQuery = {
	queryKey: ["dashboardStats"],
	queryFn: () => dashboardAPI.getStats().then((res) => res.data),
};

export const hostFilterOptionsQuery = {
	queryKey: ["hostFilterOptions"],
	queryFn: () => dashboardAPI.getHostFilterOptions().then((res) => res.data),
	staleTime: 5 * 60 * 1000,
};

export const hostCountsQuery = {
	queryKey: ["hostCounts"],
	queryFn: () => dashboardAPI.getHostCounts().then((res) => res.data),
};

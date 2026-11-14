import { dashboardAPI, hostGroupsAPI, licenseAPI } from "../utils/api";
import { fetchMcpStatus, mcpAPI, mcpKeys } from "../utils/mcpApi";
import { coordinationAPI, policiesAPI, policyKeys } from "../utils/policiesApi";
import { vulnAPI, vulnKeys } from "../utils/vulnApi";

export const licenseEntitlementsQuery = {
	queryKey: ["license", "entitlements"],
	queryFn: () => licenseAPI.getEntitlements().then((res) => res.data),
	staleTime: 5 * 60 * 1000,
};

export const licenseStatusQuery = {
	queryKey: ["license", "status"],
	queryFn: () => licenseAPI.getStatus().then((res) => res.data),
};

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

export const HOSTS_CHUNK_SIZE = 500;

export const HOSTS_ALL_STALE_TIME = 5 * 60 * 1000;

export const flattenHostChunks = (pages) => {
	const seen = new Set();
	const items = [];
	for (const page of pages || []) {
		for (const item of page?.items || []) {
			if (seen.has(item.id)) continue;
			seen.add(item.id);
			items.push(item);
		}
	}
	return items;
};

export const nextHostChunkOffset = (lastPage, allPages) => {
	const received = allPages.reduce(
		(sum, page) => sum + (page?.items?.length || 0),
		0,
	);
	const total = lastPage?.total ?? 0;
	if (!lastPage?.items?.length || received >= total) return undefined;
	return received;
};

export const hostsAllQuery = (params) => ({
	queryKey: ["hosts", "all", params],
	queryFn: ({ pageParam, signal }) =>
		dashboardAPI
			.getHosts(
				{ ...params, limit: HOSTS_CHUNK_SIZE, offset: pageParam },
				{ signal },
			)
			.then((res) => res.data),
	initialPageParam: 0,
	getNextPageParam: nextHostChunkOffset,
	staleTime: HOSTS_ALL_STALE_TIME,
	refetchOnWindowFocus: false,
	refetchOnReconnect: false,
});

export const hostFacetQuery = (column, params, search) => ({
	queryKey: ["hosts", "facets", column, params, search],
	queryFn: ({ signal }) =>
		dashboardAPI
			.getHostFacets({ ...params, column, q: search || undefined }, { signal })
			.then((res) => res.data),
	staleTime: 30 * 1000,
});

export const vulnSummaryQuery = {
	queryKey: vulnKeys.summary,
	queryFn: vulnAPI.getSummary,
	staleTime: 30 * 1000,
};

export const vulnActionsQuery = {
	queryKey: vulnKeys.actions,
	queryFn: vulnAPI.getActions,
	staleTime: 30 * 1000,
};

export const policiesListQuery = {
	queryKey: policyKeys.list,
	queryFn: policiesAPI.list,
};

export const policyUpgradeNotesQuery = {
	queryKey: policyKeys.upgradeNotes,
	queryFn: policiesAPI.upgradeNotes,
};

export const coordinationRulesQuery = {
	queryKey: policyKeys.coordination,
	queryFn: coordinationAPI.list,
};

export const hostGroupsQuery = {
	queryKey: ["hostGroups"],
	queryFn: () => hostGroupsAPI.list().then((res) => res.data),
};

export const HOST_NAME_LIMIT = 5000;

export const hostNamesQuery = {
	queryKey: ["hostOptions"],
	queryFn: () =>
		dashboardAPI
			.getHostOptions({ limit: HOST_NAME_LIMIT })
			.then((res) => res.data),
	staleTime: 5 * 60 * 1000,
};

export const mcpStatusQuery = {
	queryKey: mcpKeys.status,
	queryFn: fetchMcpStatus,
	staleTime: 60 * 1000,
	retry: false,
};

export const mcpSettingsQuery = {
	queryKey: mcpKeys.settings,
	queryFn: () => mcpAPI.getSettings().then((res) => res.data),
};

export const mcpClientsQuery = {
	queryKey: mcpKeys.clients,
	queryFn: () => mcpAPI.listClients().then((res) => res.data ?? []),
};

export const mcpActivityQuery = {
	queryKey: mcpKeys.activity,
	queryFn: () => mcpAPI.getActivity().then((res) => res.data),
	staleTime: 15 * 1000,
};

export const mcpConnectionsQuery = {
	queryKey: mcpKeys.connections,
	queryFn: () => mcpAPI.listConnections().then((res) => res.data ?? []),
};

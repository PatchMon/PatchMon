import { vulnAPI, vulnKeys } from "../ee/vulnerabilities/vulnApi";
import {
	ageOnArrival,
	billingRefusal,
	browserView,
} from "../utils/accountLink";
import {
	accountLinkAPI,
	adminUsersAPI,
	alertsAPI,
	dashboardAPI,
	hostGroupsAPI,
	licenseAPI,
	readOnlyHostsAPI,
	serverStatusAPI,
	setGlobalTimezone,
	settingsAPI,
	supportTicketsAPI,
	userPreferencesAPI,
} from "../utils/api";
import { calendarAPI, calendarKeys } from "../utils/calendarApi";
import { complianceAPI } from "../utils/complianceApi";
import { ACCOUNT_LINK_QUERY_KEY } from "../utils/license";
import { fetchMcpStatus, mcpAPI, mcpKeys } from "../utils/mcpApi";
import { patchingAPI } from "../utils/patchingApi";
import { coordinationAPI, policiesAPI, policyKeys } from "../utils/policiesApi";
import { readServerHealth } from "../utils/serverHealth";
import { supportRefusal, withArrival } from "../utils/supportTickets";

export const publicSettingsQuery = {
	queryKey: ["settings", "public"],
	queryFn: async () => {
		const { data } = await settingsAPI.getPublic();
		if (data?.timezone) setGlobalTimezone(data.timezone);
		return data;
	},
};

export const licenseEntitlementsQuery = {
	queryKey: ["license", "entitlements"],
	queryFn: () => licenseAPI.getEntitlements().then((res) => res.data),
	staleTime: 30 * 1000,
};

export const readOnlyHostsQuery = {
	queryKey: ["license", "read-only-hosts"],
	queryFn: () => readOnlyHostsAPI.getSummary().then((res) => res.data),
	staleTime: 5 * 60 * 1000,
};

export const licenseStatusQuery = {
	queryKey: ["license", "status"],
	queryFn: () => licenseAPI.getStatus().then((res) => res.data),
};

export const licenseSupportQuery = {
	queryKey: ["license", "support"],
	queryFn: () => licenseAPI.getSupport().then((res) => res.data),
};

// Under "license" so signing out drops them: they belong to one person.
export const accountLinkStatusQuery = (userId) => ({
	queryKey: [...ACCOUNT_LINK_QUERY_KEY, userId, "status"],
	queryFn: () => accountLinkAPI.getStatus().then((res) => res.data),
	// Read again on every return to the tab, because another tab may have settled it.
	staleTime: ({ state: { data } }) =>
		browserView(data?.me) || data?.me?.can_enrol === true ? 0 : 60 * 1000,
	retry: false,
});

// Keyed by the connected account too: the session cookie can change hands in another tab while userId here stays the same.
export const accountLinkBillingQuery = (userId, connectedAs, page) => ({
	queryKey: [...ACCOUNT_LINK_QUERY_KEY, userId, "billing", connectedAs, page],
	queryFn: () =>
		accountLinkAPI.getBilling(page).then(
			({ data, headers }) => ({
				...data,
				age_on_arrival: ageOnArrival(data.as_of, headers?.date),
			}),
			(error) => {
				const refusal = billingRefusal(error);
				if (refusal) return { refusal };
				throw error;
			},
		),
	staleTime: 0,
	retry: false,
});

const orSupportRefusal = (error) => {
	const refusal = supportRefusal(error);
	if (refusal) return { refusal };
	throw error;
};

const staleUnlessRefused = (query) =>
	query.state.data?.refusal ? 0 : 60 * 1000;

export const supportCoverQuery = (userId) => ({
	queryKey: [...ACCOUNT_LINK_QUERY_KEY, userId, "cover"],
	queryFn: () => supportTicketsAPI.getCover().then(withArrival),
	retry: false,
});

export const supportTicketsQuery = (userId, connectedAs, state, page) => ({
	queryKey: [
		...ACCOUNT_LINK_QUERY_KEY,
		userId,
		"tickets",
		connectedAs,
		state,
		page,
	],
	queryFn: () =>
		supportTicketsAPI.list({ state, page }).then(withArrival, orSupportRefusal),
	staleTime: staleUnlessRefused,
	retry: false,
});

export const supportTicketQuery = (userId, connectedAs, reference) => ({
	queryKey: [
		...ACCOUNT_LINK_QUERY_KEY,
		userId,
		"ticket",
		connectedAs,
		reference,
	],
	queryFn: () =>
		supportTicketsAPI.get(reference).then((res) => res.data, orSupportRefusal),
	staleTime: 0,
	retry: false,
});

export const dashboardStatsQuery = {
	queryKey: ["dashboardStats"],
	queryFn: () => dashboardAPI.getStats().then((res) => res.data),
};

export const dashboardAttentionQuery = {
	queryKey: ["dashboardAttention"],
	queryFn: () => dashboardAPI.getAttention().then((res) => res.data),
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

export const notReportingCount = (counts) =>
	counts
		? (counts.stale ?? 0) + (counts.down ?? 0) + (counts.inactive ?? 0)
		: undefined;

export const serverHealthQuery = {
	queryKey: ["serverHealth"],
	queryFn: readServerHealth,
	staleTime: 60 * 1000,
	refetchInterval: 60 * 1000,
	refetchIntervalInBackground: false,
};

export const serverStatusQuery = {
	queryKey: ["serverStatus"],
	queryFn: () => serverStatusAPI.get().then((res) => res.data),
	staleTime: 60 * 1000,
	refetchInterval: ({ state }) =>
		state.data?.available === false ? false : 60 * 1000,
	refetchIntervalInBackground: false,
	retry: false,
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

export const patchingDashboardQuery = {
	queryKey: ["patching-dashboard"],
	queryFn: () => patchingAPI.getDashboard(),
	staleTime: 30 * 1000,
	refetchInterval: 30 * 1000,
};

export const complianceActiveScansQuery = {
	queryKey: ["compliance-active-scans"],
	queryFn: () => complianceAPI.getActiveScans().then((res) => res.data),
	staleTime: 30 * 1000,
	refetchInterval: (query) =>
		query.state?.data?.activeScans?.length > 0 ? 30000 : 120000,
};

export const complianceDashboardQuery = {
	queryKey: ["compliance-dashboard"],
	queryFn: () => complianceAPI.getDashboard().then((res) => res.data),
	staleTime: 60 * 1000,
};

export const alertsOverviewQuery = {
	queryKey: ["alerts", "overview"],
	queryFn: async () => {
		const response = await alertsAPI.getAlertOverview();
		return response.data.data || {};
	},
	refetchInterval: 30000,
	refetchOnWindowFocus: true,
	refetchOnMount: true,
	staleTime: 0,
};

export const alertsPageQuery = (params) => ({
	queryKey: ["alerts", "page", params],
	queryFn: async () => {
		const response = await alertsAPI.getAlerts(params);
		return response.data;
	},
});

export const alertStatsQuery = {
	queryKey: ["alert-stats"],
	queryFn: async () => {
		const response = await alertsAPI.getAlertStats();
		return response.data.data || {};
	},
	refetchInterval: 30000,
	refetchOnWindowFocus: true,
	refetchOnMount: true,
	staleTime: 0,
};

export const alertStatsQueryFor = (hostId) =>
	hostId
		? {
				...alertStatsQuery,
				queryKey: [...alertStatsQuery.queryKey, "host", hostId],
				queryFn: async () => {
					const response = await alertsAPI.getAlertStats({ host_id: hostId });
					return response.data.data || {};
				},
			}
		: alertStatsQuery;

export const alertAssigneesQuery = {
	queryKey: ["users", "for-assignment"],
	queryFn: async () => {
		try {
			const response = await adminUsersAPI.listForAssignment();
			return response.data.data || [];
		} catch (error) {
			if (error.response?.status === 403 || error.response?.status === 401) {
				try {
					const response = await adminUsersAPI.list();
					return response.data.data || [];
				} catch (e) {
					if ([401, 403].includes(e.response?.status)) return [];
					throw e;
				}
			}
			throw error;
		}
	},
	staleTime: 5 * 60 * 1000,
};

export const userPreferencesQuery = {
	queryKey: ["userPreferences"],
	queryFn: () => userPreferencesAPI.get().then((res) => res.data),
	staleTime: 2 * 60 * 1000,
};

export const calendarEventsQuery = (params) => ({
	queryKey: calendarKeys.events(params),
	queryFn: ({ signal }) => calendarAPI.events(params, { signal }),
	staleTime: 30 * 1000,
});

export const calendarFeedsQuery = {
	queryKey: calendarKeys.feeds,
	queryFn: calendarAPI.feeds,
	retry: false,
};

export const calendarAllFeedsQuery = {
	queryKey: calendarKeys.allFeeds,
	queryFn: calendarAPI.allFeeds,
	retry: false,
};

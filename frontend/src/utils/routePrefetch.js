import {
	eventQueryParams,
	filtersFromSaved,
	viewRange,
} from "../components/calendar/calendarModel";
import { clientPrefetchQueries } from "../ee/msp/client/clientPrefetch";
import { clientsPageOpens } from "../ee/msp/clientsModule";
import { fleetClientsQuery } from "../ee/msp/fleet/fleetApi";
import { mspClientsQuery } from "../ee/msp/mspApi";
import { workspacesQuery } from "../ee/msp/workspaces/workspacesApi";
import {
	accountLinkStatusQuery,
	alertStatsQuery,
	alertStatsQueryFor,
	alertsOverviewQuery,
	alertsPageQuery,
	calendarEventsQuery,
	complianceActiveScansQuery,
	complianceDashboardQuery,
	coordinationRulesQuery,
	dashboardAttentionQuery,
	dashboardStatsQuery,
	hostCountsQuery,
	hostFilterOptionsQuery,
	licenseEntitlementsQuery,
	licenseStatusQuery,
	licenseSupportQuery,
	mcpSettingsQuery,
	mcpStatusQuery,
	patchingDashboardQuery,
	policiesListQuery,
	policyUpgradeNotesQuery,
	userPreferencesQuery,
	vulnActionsQuery,
	vulnSummaryQuery,
} from "../queries/pageQueries";
import { landingAlertListParams } from "./alertHandling";
import { moduleStatePresent } from "./license";

export const pageLoaders = {
	HostDetail: () => import("../pages/HostDetail"),
	PackageDetail: () => import("../pages/PackageDetail"),
	PatchingRunDetail: () => import("../pages/patching/RunDetail"),
	Licences: () => import("../pages/Licences"),
	Profile: () => import("../pages/Profile"),
	RepositoryDetail: () => import("../pages/RepositoryDetail"),
	ComplianceHostDetail: () => import("../pages/compliance/HostDetail"),
	ComplianceRuleDetail: () => import("../pages/compliance/RuleDetail"),
	DockerContainerDetail: () => import("../pages/docker/ContainerDetail"),
	DockerImageDetail: () => import("../pages/docker/ImageDetail"),
	DockerHostDetail: () => import("../pages/docker/HostDetail"),
	DockerVolumeDetail: () => import("../pages/docker/VolumeDetail"),
	DockerNetworkDetail: () => import("../pages/docker/NetworkDetail"),
	SettingsHomeRedirect: () => import("../pages/settings/SettingsHomeRedirect"),
	Integrations: () => import("../pages/settings/Integrations"),
	SettingsAgentConfig: () => import("../pages/settings/SettingsAgentConfig"),
	SettingsHostGroups: () => import("../ee/msp/manage/HostGroups"),
	SettingsServerConfig: () => import("../pages/settings/SettingsServerConfig"),
	SettingsMetrics: () => import("../pages/settings/SettingsMetrics"),
	EnvironmentSettings: () => import("../pages/settings/EnvironmentSettings"),
	AiSettings: () => import("../pages/settings/AiSettings"),
	McpSettings: () => import("../pages/settings/McpSettings"),
	DiscordSettings: () => import("../pages/settings/DiscordSettings"),
	OidcSettings: () => import("../pages/settings/OidcSettings"),
	SettingsLicence: () => import("../pages/settings/SettingsLicence"),
	SettingsBilling: () => import("../pages/settings/SettingsBilling"),
	SettingsSupport: () => import("../pages/settings/SettingsSupport"),
	Vulnerabilities: () => import("../ee/vulnerabilities/Vulnerabilities"),
	VulnerabilitiesOverview: () =>
		import("../ee/vulnerabilities/VulnerabilitiesOverview"),
	Policies: () => import("../pages/Policies"),
	PolicyEditor: () => import("../pages/policies/PolicyEditor"),
	Calendar: () => import("../pages/Calendar"),
	SettingsCalendar: () => import("../pages/settings/SettingsCalendar"),
	Fleet: () => import("../ee/msp/fleet/Fleet"),
	MspWorkspaces: () => import("../ee/msp/workspaces/Workspaces"),
	MspClientRoutes: () => import("../ee/msp/client/ClientRoutes"),
};

const savedCalendarFilters = (qc) =>
	filtersFromSaved(
		qc.getQueryData(userPreferencesQuery.queryKey)?.ui_preferences
			?.calendar_filters,
	);

export const defaultCalendarEventsQuery = (qc, now = new Date()) =>
	calendarEventsQuery(
		eventQueryParams(viewRange("month", now), savedCalendarFilters(qc)),
	);

const hasCachedModule = (qc, key) =>
	moduleStatePresent(
		qc.getQueryData(licenseEntitlementsQuery.queryKey)?.modules?.[key],
	);

const vulnPrefetch = (qc) =>
	hasCachedModule(qc, "pmvas")
		? [qc.prefetchQuery(vulnSummaryQuery), qc.prefetchQuery(vulnActionsQuery)]
		: [];

const dashboardTabPrefetchers = {
	overview: (qc) => [
		qc.prefetchQuery(dashboardStatsQuery),
		qc.prefetchQuery(dashboardAttentionQuery),
	],
	patching: (qc) => [qc.prefetchQuery(patchingDashboardQuery)],
	compliance: (qc) => [
		qc.prefetchQuery(complianceDashboardQuery),
		qc.prefetchQuery(complianceActiveScansQuery),
	],
	vulnerabilities: vulnPrefetch,
	alerts: (qc) => [
		qc.prefetchQuery({ ...alertsOverviewQuery, staleTime: 30 * 1000 }),
		qc.prefetchQuery({ ...alertStatsQuery, staleTime: 30 * 1000 }),
	],
};

const licencePrefetch = (qc) => [
	qc.prefetchQuery(licenseEntitlementsQuery),
	...(permissions?.can_manage_license === true
		? [qc.prefetchQuery(licenseStatusQuery)]
		: []),
];

const accountLinkPrefetch = (qc) =>
	userId && qc.getQueryData(licenseEntitlementsQuery.queryKey)?.cloud === true
		? [qc.prefetchQuery(accountLinkStatusQuery(userId))]
		: [];

const billingPrefetch = (qc) => [
	...licencePrefetch(qc),
	...(permissions?.can_manage_billing === true ? accountLinkPrefetch(qc) : []),
];

const pagePrefetchers = {
	"/hosts": (qc) => [
		qc.prefetchQuery(hostCountsQuery),
		qc.prefetchQuery(hostFilterOptionsQuery),
	],
	"/vulnerabilities": vulnPrefetch,
	"/fleet": (qc) => [
		...(hasCachedModule(qc, "msp") &&
		(permissions?.can_view_fleet === true ||
			permissions?.can_manage_fleet === true)
			? [qc.prefetchQuery(fleetClientsQuery)]
			: []),
		...(clientsPageOpens(qc.getQueryData(licenseEntitlementsQuery.queryKey)) &&
		permissions?.can_view_users === true &&
		permissions?.can_view_hosts === true
			? [
					qc.prefetchQuery(mspClientsQuery),
					...(qc.getQueryData(licenseEntitlementsQuery.queryKey)
						?.own_workspaces === true
						? [qc.prefetchQuery(workspacesQuery), pageLoaders.MspWorkspaces()]
						: []),
				]
			: []),
	],
	"/policies": (qc) => [
		qc.prefetchQuery(policiesListQuery),
		qc.prefetchQuery(policyUpgradeNotesQuery),
		qc.prefetchQuery(coordinationRulesQuery),
	],
	"/settings/mcp": (qc) => [
		qc.prefetchQuery(mcpStatusQuery),
		qc.prefetchQuery(mcpSettingsQuery),
	],
	"/calendar": (qc) =>
		savedCalendarFilters(qc).kinds?.length === 0
			? []
			: [qc.prefetchQuery(defaultCalendarEventsQuery(qc))],
	"/reporting": (qc, search) => {
		const url = new URLSearchParams(search);
		const tab = url.get("tab");
		if (tab && tab !== "alerts") return [];
		return [
			qc.prefetchQuery({
				...alertsPageQuery(landingAlertListParams(search)),
				staleTime: 30 * 1000,
			}),
			qc.prefetchQuery({
				...alertStatsQueryFor(url.get("host")),
				staleTime: 30 * 1000,
			}),
		];
	},
	"/settings/licence": licencePrefetch,
	"/settings/billing": billingPrefetch,
	"/settings/support": (qc) => [
		...licencePrefetch(qc),
		qc.prefetchQuery(licenseSupportQuery),
		...(permissions?.can_use_support === true ? accountLinkPrefetch(qc) : []),
	],
};

const DASHBOARD_TAB_PERMISSIONS = [
	["overview", "can_view_dashboard"],
	["patching", "can_view_hosts"],
	["compliance", "can_view_reports"],
	["vulnerabilities", "can_view_hosts"],
	["alerts", "can_view_reports"],
];

let queryClient = null;
let permissions = null;
let userId = null;
let clientMode = false;

export const registerPrefetchClient = (client) => {
	queryClient = client;
};

export const registerPrefetchPermissions = (next) => {
	permissions = next ?? null;
};

export const registerPrefetchUser = (id) => {
	userId = id ?? null;
};

export const registerPrefetchClientMode = (next) => {
	clientMode = next;
};

const canOpenTab = (id) =>
	DASHBOARD_TAB_PERMISSIONS.some(
		([tab, permission]) => tab === id && permissions?.[permission] === true,
	);

const dashboardTabFor = (requested) =>
	canOpenTab(requested)
		? requested
		: DASHBOARD_TAB_PERMISSIONS.find(([tab]) => canOpenTab(tab))?.[0];

const resolvePrefetcher = (path) => {
	const [pathname, search = ""] = String(path).split("?");
	if (clientMode) {
		const queries = clientPrefetchQueries(pathname, permissions);
		return (qc) => queries.map((query) => qc.prefetchQuery(query));
	}
	if (pathname === "/") {
		const tab = dashboardTabFor(new URLSearchParams(search).get("tab"));
		return tab ? dashboardTabPrefetchers[tab] : undefined;
	}
	const page = pagePrefetchers[pathname];
	return page && ((qc) => page(qc, search));
};

export const prefetchRoute = (path) => {
	const prefetcher = resolvePrefetcher(path);
	if (!prefetcher || !queryClient) return;
	Promise.all(prefetcher(queryClient)).catch(() => {});
};

let warmed = false;

export const warmPages = () => {
	if (warmed) return;
	warmed = true;
	const run = () => {
		for (const [name, load] of Object.entries(pageLoaders)) {
			if (name !== "MspWorkspaces") load().catch(() => {});
		}
	};
	if (typeof window.requestIdleCallback === "function") {
		window.requestIdleCallback(run);
	} else {
		setTimeout(run, 1200);
	}
};

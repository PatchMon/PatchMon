import {
	coordinationRulesQuery,
	dashboardStatsQuery,
	hostCountsQuery,
	hostFilterOptionsQuery,
	licenseEntitlementsQuery,
	licenseStatusQuery,
	mcpSettingsQuery,
	mcpStatusQuery,
	policiesListQuery,
	policyUpgradeNotesQuery,
	vulnActionsQuery,
	vulnSummaryQuery,
} from "../queries/pageQueries";
import { moduleStatePresent } from "./license";

export const pageLoaders = {
	HostDetail: () => import("../pages/HostDetail"),
	PackageDetail: () => import("../pages/PackageDetail"),
	PatchingRunDetail: () => import("../pages/patching/RunDetail"),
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
	SettingsHostGroups: () => import("../pages/settings/SettingsHostGroups"),
	SettingsServerConfig: () => import("../pages/settings/SettingsServerConfig"),
	SettingsMetrics: () => import("../pages/settings/SettingsMetrics"),
	EnvironmentSettings: () => import("../pages/settings/EnvironmentSettings"),
	AiSettings: () => import("../pages/settings/AiSettings"),
	McpSettings: () => import("../pages/settings/McpSettings"),
	DiscordSettings: () => import("../pages/settings/DiscordSettings"),
	OidcSettings: () => import("../pages/settings/OidcSettings"),
	Billing: () => import("../pages/Billing"),
	SettingsLicence: () => import("../pages/settings/SettingsLicence"),
	Vulnerabilities: () => import("../pages/Vulnerabilities"),
	Policies: () => import("../pages/Policies"),
	PolicyEditor: () => import("../pages/policies/PolicyEditor"),
};

const hasCachedModule = (qc, key) =>
	moduleStatePresent(
		qc.getQueryData(licenseEntitlementsQuery.queryKey)?.modules?.[key],
	);

const pagePrefetchers = {
	"/": (qc) => [qc.prefetchQuery(dashboardStatsQuery)],
	"/hosts": (qc) => [
		qc.prefetchQuery(hostCountsQuery),
		qc.prefetchQuery(hostFilterOptionsQuery),
	],
	"/vulnerabilities": (qc) =>
		hasCachedModule(qc, "pmvas")
			? [qc.prefetchQuery(vulnSummaryQuery), qc.prefetchQuery(vulnActionsQuery)]
			: [],
	"/policies": (qc) => [
		qc.prefetchQuery(policiesListQuery),
		qc.prefetchQuery(policyUpgradeNotesQuery),
		qc.prefetchQuery(coordinationRulesQuery),
	],
	"/settings/mcp": (qc) => [
		qc.prefetchQuery(mcpStatusQuery),
		qc.prefetchQuery(mcpSettingsQuery),
	],
	"/settings/licence": (qc) => [
		qc.prefetchQuery(licenseStatusQuery),
		qc.prefetchQuery(licenseEntitlementsQuery),
	],
};

let queryClient = null;

export const registerPrefetchClient = (client) => {
	queryClient = client;
};

export const prefetchRoute = (path) => {
	const prefetcher = pagePrefetchers[String(path).split("?")[0]];
	if (!prefetcher || !queryClient) return;
	Promise.all(prefetcher(queryClient)).catch(() => {});
};

let warmed = false;

export const warmPages = () => {
	if (warmed) return;
	warmed = true;
	const run = () => {
		for (const load of Object.values(pageLoaders)) load().catch(() => {});
	};
	if (typeof window.requestIdleCallback === "function") {
		window.requestIdleCallback(run);
	} else {
		setTimeout(run, 1200);
	}
};

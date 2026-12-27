import { QueryClient } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
	alertAssigneesQuery,
	alertStatsQuery,
	alertsOverviewQuery,
	complianceActiveScansQuery,
	complianceDashboardQuery,
	dashboardAttentionQuery,
	dashboardStatsQuery,
	patchingDashboardQuery,
	userPreferencesQuery,
} from "../../queries/pageQueries";
import {
	prefetchRoute,
	registerPrefetchClient,
	registerPrefetchPermissions,
} from "../../utils/routePrefetch";

const ALL_DASHBOARD = {
	can_view_dashboard: true,
	can_view_hosts: true,
	can_view_reports: true,
};

const prefetchedKeys = (spy) =>
	spy.mock.calls.map(([options]) => JSON.stringify(options.queryKey));

describe("dashboard tab prefetch", () => {
	let spy;

	beforeEach(() => {
		const client = new QueryClient();
		spy = vi.spyOn(client, "prefetchQuery").mockResolvedValue(undefined);
		registerPrefetchClient(client);
		registerPrefetchPermissions(ALL_DASHBOARD);
	});

	it("prefetches the Patching tab with the page's query object", () => {
		prefetchRoute("/?tab=patching");
		expect(spy).toHaveBeenCalledWith(patchingDashboardQuery);
		expect(spy).toHaveBeenCalledTimes(1);
	});

	it("prefetches both Compliance queries", () => {
		prefetchRoute("/?tab=compliance");
		expect(prefetchedKeys(spy)).toEqual([
			JSON.stringify(complianceDashboardQuery.queryKey),
			JSON.stringify(complianceActiveScansQuery.queryKey),
		]);
	});

	it("prefetches alerts without the assignee list", () => {
		prefetchRoute("/?tab=alerts");
		const keys = prefetchedKeys(spy);
		expect(keys).toEqual([
			JSON.stringify(alertsOverviewQuery.queryKey),
			JSON.stringify(alertStatsQuery.queryKey),
		]);
		expect(keys).not.toContain(JSON.stringify(alertAssigneesQuery.queryKey));
	});

	it("falls back to the Overview stats and attention list for no tab or an unknown tab", () => {
		prefetchRoute("/");
		prefetchRoute("/?tab=bogus");
		expect(spy).toHaveBeenNthCalledWith(1, dashboardStatsQuery);
		expect(spy).toHaveBeenNthCalledWith(2, dashboardAttentionQuery);
		expect(spy).toHaveBeenNthCalledWith(3, dashboardStatsQuery);
		expect(spy).toHaveBeenNthCalledWith(4, dashboardAttentionQuery);
	});

	it("skips Vulnerabilities without a cached pmvas entitlement", () => {
		prefetchRoute("/?tab=vulnerabilities");
		expect(spy).not.toHaveBeenCalled();
	});

	it("prefetches the tab a role without the dashboard permission lands on", () => {
		registerPrefetchPermissions({ can_view_reports: true });
		prefetchRoute("/");
		expect(prefetchedKeys(spy)).toEqual([
			JSON.stringify(complianceDashboardQuery.queryKey),
			JSON.stringify(complianceActiveScansQuery.queryKey),
		]);
	});

	it("falls back to the default tab when the requested one is not allowed", () => {
		registerPrefetchPermissions({ can_view_hosts: true });
		prefetchRoute("/?tab=alerts");
		expect(spy).toHaveBeenCalledWith(patchingDashboardQuery);
		expect(spy).toHaveBeenCalledTimes(1);
	});

	it("prefetches nothing for the dashboard without any dashboard permission", () => {
		registerPrefetchPermissions({ can_manage_settings: true });
		prefetchRoute("/");
		registerPrefetchPermissions(null);
		prefetchRoute("/");
		expect(spy).not.toHaveBeenCalled();
	});
});

describe("calendar prefetch", () => {
	let client;
	let spy;

	beforeEach(() => {
		client = new QueryClient();
		spy = vi.spyOn(client, "prefetchQuery").mockResolvedValue(undefined);
		registerPrefetchClient(client);
	});

	it("prefetches the default month when nothing is saved", () => {
		prefetchRoute("/calendar");
		expect(spy).toHaveBeenCalledTimes(1);
	});

	it("skips the request when every kind is switched off", () => {
		client.setQueryData(userPreferencesQuery.queryKey, {
			ui_preferences: { calendar_filters: { kinds: [] } },
		});
		prefetchRoute("/calendar");
		expect(spy).not.toHaveBeenCalled();
	});
});

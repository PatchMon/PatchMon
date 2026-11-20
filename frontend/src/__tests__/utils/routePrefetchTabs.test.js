import { QueryClient } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
	alertAssigneesQuery,
	alertStatsQuery,
	alertsAllQuery,
	complianceActiveScansQuery,
	complianceDashboardQuery,
	dashboardStatsQuery,
	patchingDashboardQuery,
	userPreferencesQuery,
} from "../../queries/pageQueries";
import {
	prefetchRoute,
	registerPrefetchClient,
} from "../../utils/routePrefetch";

const prefetchedKeys = (spy) =>
	spy.mock.calls.map(([options]) => JSON.stringify(options.queryKey));

describe("dashboard tab prefetch", () => {
	let spy;

	beforeEach(() => {
		const client = new QueryClient();
		spy = vi.spyOn(client, "prefetchQuery").mockResolvedValue(undefined);
		registerPrefetchClient(client);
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
			JSON.stringify(alertsAllQuery.queryKey),
			JSON.stringify(alertStatsQuery.queryKey),
		]);
		expect(keys).not.toContain(JSON.stringify(alertAssigneesQuery.queryKey));
	});

	it("falls back to the Overview stats for no tab or an unknown tab", () => {
		prefetchRoute("/");
		prefetchRoute("/?tab=bogus");
		expect(spy).toHaveBeenNthCalledWith(1, dashboardStatsQuery);
		expect(spy).toHaveBeenNthCalledWith(2, dashboardStatsQuery);
	});

	it("skips Vulnerabilities without a cached pmvas entitlement", () => {
		prefetchRoute("/?tab=vulnerabilities");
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

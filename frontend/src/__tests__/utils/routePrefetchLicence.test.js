import { beforeEach, describe, expect, it, vi } from "vitest";
import {
	prefetchRoute,
	registerPrefetchClient,
	registerPrefetchPermissions,
	registerPrefetchUser,
} from "../../utils/routePrefetch";

const prefetchQuery = vi.fn(() => Promise.resolve());
const getQueryData = vi.fn();

const prefetched = (path, permissions) => {
	registerPrefetchPermissions(permissions);
	prefetchRoute(path);
	return prefetchQuery.mock.calls.map(([q]) => q.queryKey.join("/")).sort();
};

describe("licence, billing and support prefetch", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		getQueryData.mockReturnValue({ cloud: false });
		registerPrefetchClient({ prefetchQuery, getQueryData });
		registerPrefetchUser("u1");
	});

	it.each(["/settings/licence", "/settings/billing"])(
		"%s asks for the licence status only with can_manage_license",
		(path) => {
			expect(prefetched(path, { can_manage_billing: true })).toEqual([
				"license/entitlements",
			]);
			prefetchQuery.mockClear();
			expect(prefetched(path, { can_manage_license: true })).toEqual([
				"license/entitlements",
				"license/status",
			]);
		},
	);

	it("asks for the account link on Billing only on Cloud, and never for the figures", () => {
		getQueryData.mockReturnValue({ cloud: true });
		expect(
			prefetched("/settings/billing", { can_manage_billing: true }),
		).toEqual(["license/account-link/u1/status", "license/entitlements"]);
		prefetchQuery.mockClear();
		expect(
			prefetched("/settings/licence", { can_manage_billing: true }),
		).toEqual(["license/entitlements"]);
		prefetchQuery.mockClear();
		expect(prefetched("/settings/billing", {})).toEqual([
			"license/entitlements",
		]);
		prefetchQuery.mockClear();
		registerPrefetchUser(null);
		expect(
			prefetched("/settings/billing", { can_manage_billing: true }),
		).toEqual(["license/entitlements"]);
	});

	it("asks for the account link on Support only on Cloud", () => {
		getQueryData.mockReturnValue({ cloud: true });
		expect(prefetched("/settings/support", { can_use_support: true })).toEqual([
			"license/account-link/u1/status",
			"license/entitlements",
			"license/support",
		]);
	});

	it("loads the support tier for Support", () => {
		expect(prefetched("/settings/support", { can_use_support: true })).toEqual([
			"license/entitlements",
			"license/support",
		]);
	});
});

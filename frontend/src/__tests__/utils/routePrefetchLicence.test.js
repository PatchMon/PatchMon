import { beforeEach, describe, expect, it, vi } from "vitest";
import {
	prefetchRoute,
	registerPrefetchClient,
	registerPrefetchPermissions,
} from "../../utils/routePrefetch";

const prefetchQuery = vi.fn(() => Promise.resolve());

const prefetched = (path, permissions) => {
	registerPrefetchPermissions(permissions);
	prefetchRoute(path);
	return prefetchQuery.mock.calls.map(([q]) => q.queryKey.join("/")).sort();
};

describe("licence, billing and support prefetch", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		registerPrefetchClient({ prefetchQuery });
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

	it("loads the support tier for Support", () => {
		expect(prefetched("/settings/support", { can_use_support: true })).toEqual([
			"license/entitlements",
			"license/support",
		]);
	});
});

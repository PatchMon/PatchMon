import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
	pageLoaders,
	prefetchRoute,
	registerPrefetchClient,
	registerPrefetchPermissions,
	warmPages,
} from "../../utils/routePrefetch";

const real = { ...pageLoaders };

const openFleet = (entitlements) => {
	registerPrefetchClient({
		prefetchQuery: () => Promise.resolve(),
		getQueryData: () => entitlements,
	});
	registerPrefetchPermissions({ can_view_users: true, can_view_hosts: true });
	prefetchRoute("/fleet");
};

describe("the code of the workspace pages", () => {
	beforeEach(() => {
		vi.useFakeTimers();
		for (const name of Object.keys(pageLoaders)) {
			pageLoaders[name] = vi.fn(() => Promise.resolve());
		}
	});
	afterEach(() => {
		vi.useRealTimers();
		Object.assign(pageLoaders, real);
		registerPrefetchClient(null);
		registerPrefetchPermissions(null);
	});

	it("is the only one not loaded ahead of time", () => {
		warmPages();
		vi.runAllTimers();
		const left = Object.keys(pageLoaders).filter(
			(name) => pageLoaders[name].mock.calls.length === 0,
		);
		expect(left).toEqual(["MspWorkspaces"]);
	});

	it.each([
		["with", { own_workspaces: true }, 1],
		["without", {}, 0],
	])("on the way to Fleet %s own workspaces", (_, over, times) => {
		openFleet({ modules: { msp: "active" }, ...over });
		expect(pageLoaders.MspWorkspaces).toHaveBeenCalledTimes(times);
	});
});

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import {
	LIVE_FILTER_ALL_REFETCH_MS,
	LIVE_FILTER_REFETCH_MS,
	liveFilterRefetchInterval,
	useLiveFilterRefresh,
} from "../../hooks/useLiveFilterRefresh";

const LIST_KEY = ["hosts", { connection: "connected", limit: 50, offset: 0 }];

const setup = (initialProps) => {
	const client = new QueryClient();
	const invalidate = vi
		.spyOn(client, "invalidateQueries")
		.mockResolvedValue(undefined);
	const wrapper = ({ children }) => (
		<QueryClientProvider client={client}>{children}</QueryClientProvider>
	);
	const view = renderHook((props) => useLiveFilterRefresh(props), {
		initialProps,
		wrapper,
	});
	return { invalidate, ...view };
};

const invalidatedKeys = (spy) => spy.mock.calls.map(([arg]) => arg.queryKey);

describe("useLiveFilterRefresh", () => {
	it("refetches the list and live facets when the connected count changes under a live filter", () => {
		const { invalidate, rerender } = setup({
			active: true,
			connectedCount: 3,
			listQueryKey: LIST_KEY,
		});
		expect(invalidate).not.toHaveBeenCalled();

		rerender({ active: true, connectedCount: 2, listQueryKey: LIST_KEY });

		expect(invalidate).toHaveBeenCalledWith({
			queryKey: LIST_KEY,
			exact: true,
		});
		expect(invalidatedKeys(invalidate)).toEqual([
			LIST_KEY,
			["hosts", "facets", "reporting"],
			["hosts", "facets", "connection"],
		]);
	});

	it("does nothing when no live filter is active", () => {
		const { invalidate, rerender } = setup({
			active: false,
			connectedCount: 3,
			listQueryKey: ["hosts", { limit: 50, offset: 0 }],
		});
		rerender({
			active: false,
			connectedCount: 2,
			listQueryKey: ["hosts", { limit: 50, offset: 0 }],
		});
		expect(invalidate).not.toHaveBeenCalled();
	});

	it("does nothing when the count is unchanged or first arrives", () => {
		const { invalidate, rerender } = setup({
			active: true,
			connectedCount: undefined,
			listQueryKey: LIST_KEY,
		});
		rerender({ active: true, connectedCount: 3, listQueryKey: LIST_KEY });
		rerender({ active: true, connectedCount: 3, listQueryKey: LIST_KEY });
		expect(invalidate).not.toHaveBeenCalled();
	});

	it("ignores a count change that happened before the filter was applied", () => {
		const { invalidate, rerender } = setup({
			active: false,
			connectedCount: 3,
			listQueryKey: LIST_KEY,
		});
		rerender({ active: false, connectedCount: 2, listQueryKey: LIST_KEY });
		rerender({ active: true, connectedCount: 2, listQueryKey: LIST_KEY });
		expect(invalidate).not.toHaveBeenCalled();
	});

	it("only refreshes facets in All mode, leaving the chunked list to its backstop", () => {
		const { invalidate, rerender } = setup({
			active: true,
			connectedCount: 3,
			listQueryKey: null,
		});
		rerender({ active: true, connectedCount: 4, listQueryKey: null });
		expect(invalidatedKeys(invalidate)).toEqual([
			["hosts", "facets", "reporting"],
			["hosts", "facets", "connection"],
		]);
	});
});

describe("liveFilterRefetchInterval", () => {
	it("is off without a live filter", () => {
		expect(liveFilterRefetchInterval(false, false)).toBe(false);
		expect(liveFilterRefetchInterval(false, true)).toBe(false);
	});

	it("sets a backstop only with a live filter, slower in All mode", () => {
		expect(liveFilterRefetchInterval(true, false)).toBe(LIVE_FILTER_REFETCH_MS);
		expect(liveFilterRefetchInterval(true, true)).toBe(
			LIVE_FILTER_ALL_REFETCH_MS,
		);
	});
});

import {
	focusManager,
	onlineManager,
	QueryClient,
	QueryClientProvider,
} from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useAllHosts } from "../../hooks/useAllHosts";
import {
	flattenHostChunks,
	HOSTS_CHUNK_SIZE,
	nextHostChunkOffset,
} from "../../queries/pageQueries";
import { dashboardAPI } from "../../utils/api";

vi.mock("../../utils/api", () => ({
	dashboardAPI: { getHosts: vi.fn() },
}));

const makeItems = (offset, size, total, tag = "h") =>
	Array.from({ length: Math.min(size, total - offset) }, (_, i) => ({
		id: `${tag}-${offset + i}`,
	}));

const serve = (total, tag = "h") =>
	vi.fn((params, config) =>
		Promise.resolve({
			data: {
				items: makeItems(
					Number(params.offset),
					Number(params.limit),
					total,
					tag,
				),
				total,
				limit: Number(params.limit),
				offset: Number(params.offset),
			},
			config,
		}),
	);

let activeClient;

const wrapper = () => {
	const client = new QueryClient({
		defaultOptions: {
			queries: { retry: false, gcTime: Number.POSITIVE_INFINITY },
		},
	});
	activeClient = client;
	return ({ children }) => (
		<QueryClientProvider client={client}>{children}</QueryClientProvider>
	);
};

beforeEach(() => {
	dashboardAPI.getHosts.mockReset();
});

describe("host chunk helpers", () => {
	it("flattens pages in order and tolerates empty input", () => {
		expect(flattenHostChunks(undefined)).toEqual([]);
		expect(
			flattenHostChunks([{ items: [{ id: 1 }] }, { items: [{ id: 2 }] }]),
		).toEqual([{ id: 1 }, { id: 2 }]);
	});

	it("drops a host that repeats across chunks and pages by raw count", () => {
		const pages = [
			{ items: [{ id: "a" }, { id: "b" }], total: 4 },
			{ items: [{ id: "b" }, { id: "c" }], total: 4 },
		];
		expect(flattenHostChunks(pages).map((h) => h.id)).toEqual(["a", "b", "c"]);
		expect(nextHostChunkOffset(pages[1], pages)).toBeUndefined();
		expect(nextHostChunkOffset(pages[0], [pages[0]])).toBe(2);
	});

	it("asks for the next offset until everything has arrived", () => {
		const page = (n, total) => ({ items: new Array(n).fill({}), total });
		expect(nextHostChunkOffset(page(500, 1200), [page(500, 1200)])).toBe(500);
		expect(
			nextHostChunkOffset(page(200, 1200), [
				page(500, 1200),
				page(500, 1200),
				page(200, 1200),
			]),
		).toBeUndefined();
		expect(
			nextHostChunkOffset(page(0, 1200), [page(500, 1200), page(0, 1200)]),
		).toBeUndefined();
	});
});

describe("useAllHosts", () => {
	it("loads chunks of 500 sequentially and reports progress", async () => {
		const seenLoaded = [];
		let inFlight = 0;
		let maxInFlight = 0;
		dashboardAPI.getHosts.mockImplementation(async (params, config) => {
			inFlight += 1;
			maxInFlight = Math.max(maxInFlight, inFlight);
			await new Promise((r) => setTimeout(r, 5));
			inFlight -= 1;
			return serve(1200)(params, config);
		});
		const { result } = renderHook(
			() => {
				const value = useAllHosts({ sort: "hostname" }, true);
				seenLoaded.push(value.loaded);
				return value;
			},
			{ wrapper: wrapper() },
		);
		await waitFor(() => expect(result.current.complete).toBe(true));
		expect(result.current.loaded).toBe(1200);
		expect(result.current.total).toBe(1200);
		expect(result.current.items).toHaveLength(1200);
		expect(maxInFlight).toBe(1);
		expect(dashboardAPI.getHosts.mock.calls.map(([p]) => p.offset)).toEqual([
			0, 500, 1000,
		]);
		expect(
			dashboardAPI.getHosts.mock.calls.every(
				([p]) => p.limit === HOSTS_CHUNK_SIZE,
			),
		).toBe(true);
		expect(seenLoaded).toContain(500);
		expect(seenLoaded).toContain(1000);
		expect(seenLoaded.at(-1)).toBe(1200);
		expect(result.current.isLoadingMore).toBe(false);
	});

	it("sends the filters, search and sort on every chunk", async () => {
		dashboardAPI.getHosts.mockImplementation(serve(1100));
		const params = {
			search: "web",
			group: "g1",
			os: "ubuntu",
			hideStale: "true",
			sort: "hostname",
			order: "desc",
		};
		const { result } = renderHook(() => useAllHosts(params, true), {
			wrapper: wrapper(),
		});
		await waitFor(() => expect(result.current.complete).toBe(true));
		expect(dashboardAPI.getHosts).toHaveBeenCalledTimes(3);
		for (const [sent] of dashboardAPI.getHosts.mock.calls) {
			expect(sent).toMatchObject(params);
		}
		expect(result.current.total).toBe(1100);
	});

	it("does nothing while disabled", async () => {
		dashboardAPI.getHosts.mockImplementation(serve(1100));
		const { result } = renderHook(() => useAllHosts({ sort: "a" }, false), {
			wrapper: wrapper(),
		});
		await new Promise((r) => setTimeout(r, 20));
		expect(dashboardAPI.getHosts).not.toHaveBeenCalled();
		expect(result.current.response).toBeUndefined();
	});

	it("drops stale chunks and aborts the request when the filters change", async () => {
		const aborted = [];
		const gates = [];
		dashboardAPI.getHosts.mockImplementation((params, config) => {
			const tag = params.search || "none";
			const total = tag === "none" ? 1500 : 700;
			const respond = () => serve(total, tag)(params, config);
			if (tag === "none" && Number(params.offset) > 0) {
				return new Promise((resolve, reject) => {
					config.signal.addEventListener("abort", () => {
						aborted.push(params.offset);
						reject(new DOMException("aborted", "AbortError"));
					});
					gates.push(() => resolve(respond()));
				});
			}
			return respond();
		});

		const { result, rerender } = renderHook(
			({ params }) => useAllHosts(params, true),
			{ wrapper: wrapper(), initialProps: { params: { sort: "a" } } },
		);
		await waitFor(() => expect(result.current.loaded).toBe(500));
		await waitFor(() => expect(gates.length).toBe(1));

		rerender({ params: { sort: "a", search: "db" } });
		await waitFor(() => expect(result.current.complete).toBe(true));

		expect(aborted).toEqual([500]);
		expect(result.current.total).toBe(700);
		expect(result.current.items).toHaveLength(700);
		expect(
			result.current.items.every((item) => item.id.startsWith("db-")),
		).toBe(true);
		const staleCalls = dashboardAPI.getHosts.mock.calls.filter(
			([p]) => !p.search && Number(p.offset) >= 1000,
		);
		expect(staleCalls).toHaveLength(0);
	});

	it("stops advancing after a failed chunk and resumes on retry", async () => {
		let fail = true;
		dashboardAPI.getHosts.mockImplementation((params, config) => {
			if (Number(params.offset) === 500 && fail) {
				return Promise.reject(new Error("boom"));
			}
			return serve(900)(params, config);
		});
		const { result } = renderHook(() => useAllHosts({ sort: "a" }, true), {
			wrapper: wrapper(),
		});
		await waitFor(() => expect(result.current.isFetchNextPageError).toBe(true));
		const callsAtFailure = dashboardAPI.getHosts.mock.calls.length;
		await new Promise((r) => setTimeout(r, 30));
		expect(dashboardAPI.getHosts.mock.calls.length).toBe(callsAtFailure);
		expect(result.current.loaded).toBe(500);
		expect(result.current.complete).toBe(false);

		fail = false;
		await result.current.retry();
		await waitFor(() => expect(result.current.complete).toBe(true));
		expect(result.current.loaded).toBe(900);
	});
});

describe("useAllHosts refresh behaviour", () => {
	it("does not refetch on window focus or reconnect, but does on explicit invalidation", async () => {
		dashboardAPI.getHosts.mockImplementation(serve(1100));
		const { result } = renderHook(() => useAllHosts({ sort: "a" }, true), {
			wrapper: wrapper(),
		});
		await waitFor(() => expect(result.current.complete).toBe(true));
		const calls = dashboardAPI.getHosts.mock.calls.length;
		expect(calls).toBe(3);

		focusManager.setFocused(false);
		focusManager.setFocused(true);
		onlineManager.setOnline(false);
		onlineManager.setOnline(true);
		await new Promise((r) => setTimeout(r, 50));
		expect(dashboardAPI.getHosts.mock.calls.length).toBe(calls);

		const options = activeClient.getQueryCache().getAll()[0]
			.observers[0].options;
		expect(options.staleTime).toBeGreaterThanOrEqual(2 * 60 * 1000);
		expect(options.refetchOnWindowFocus).toBe(false);
		expect(options.refetchOnReconnect).toBe(false);

		await activeClient.invalidateQueries({ queryKey: ["hosts"] });
		await waitFor(() =>
			expect(dashboardAPI.getHosts.mock.calls.length).toBeGreaterThan(calls),
		);
	});

	it("shows each host once when a chunk repeats one", async () => {
		dashboardAPI.getHosts.mockImplementation((params) => {
			const offset = Number(params.offset);
			const items =
				offset === 0
					? makeItems(0, 500, 600)
					: [{ id: "h-499" }, ...makeItems(500, 100, 600)];
			return Promise.resolve({
				data: { items, total: 600, limit: 500, offset },
			});
		});
		const { result } = renderHook(() => useAllHosts({ sort: "a" }, true), {
			wrapper: wrapper(),
		});
		await waitFor(() => expect(result.current.complete).toBe(true));
		const ids = result.current.items.map((h) => h.id);
		expect(new Set(ids).size).toBe(ids.length);
		expect(ids).toHaveLength(600);
	});
});

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.hoisted(() => ({
	get: vi.fn(),
	update: vi.fn(),
	getHosts: vi.fn(),
}));
const toast = vi.hoisted(() => ({ error: vi.fn(), info: vi.fn() }));

vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	userPreferencesAPI: { get: api.get, update: api.update },
	dashboardAPI: { getHosts: api.getHosts },
}));
const auth = vi.hoisted(() => ({ user: { id: "u1" } }));
vi.mock("../../contexts/AuthContext", () => ({ useAuth: () => auth }));
vi.mock("../../contexts/ToastContext", () => ({ useToast: () => toast }));

import {
	favouriteHostsQuery,
	useFavouriteHosts,
} from "../../components/hosts/useFavouriteHosts";

let saved;

const setup = (prepare) => {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	prepare?.(client);
	const view = renderHook(() => useFavouriteHosts(), {
		wrapper: ({ children }) => (
			<QueryClientProvider client={client}>{children}</QueryClientProvider>
		),
	});
	return { client, ...view };
};

const ready = async (view) =>
	waitFor(() => expect(view.result.current.loaded).toBe(true));

beforeEach(() => {
	vi.clearAllMocks();
	saved = { theme: "dark", favourite_hosts: ["a", "b", "c"] };
	api.get.mockImplementation(async () => ({ data: { ui_preferences: saved } }));
	api.getHosts.mockRejectedValue(new Error("not asked for in this test"));
	api.update.mockImplementation(async (patch) => {
		saved = { ...saved, ...patch };
		return { data: {} };
	});
});

describe("useFavouriteHosts", () => {
	it("adds and removes a host at once and saves the whole list", async () => {
		const view = setup();
		await ready(view);
		act(() => view.result.current.toggle("d"));
		await waitFor(() =>
			expect(view.result.current.isFavourite("d")).toBe(true),
		);
		await waitFor(() =>
			expect(api.update).toHaveBeenCalledWith({
				for_user: "u1",
				favourite_hosts: ["a", "b", "c", "d"],
			}),
		);
		act(() => view.result.current.toggle("a"));
		await waitFor(() =>
			expect(api.update).toHaveBeenLastCalledWith({
				for_user: "u1",
				favourite_hosts: ["b", "c", "d"],
			}),
		);
		expect(
			view.client.getQueryData(["userPreferences"]).ui_preferences.theme,
		).toBe("dark");
	});

	it("keeps both changes when two toggles follow each other", async () => {
		const view = setup();
		await ready(view);
		act(() => {
			view.result.current.toggle("d");
			view.result.current.toggle("e");
		});
		await waitFor(() => expect(api.update).toHaveBeenCalledTimes(2));
		expect(saved.favourite_hosts).toEqual(["a", "b", "c", "d", "e"]);
		await waitFor(() =>
			expect(view.result.current.favourites).toEqual(["a", "b", "c", "d", "e"]),
		);
	});

	it("puts the host back in its place when saving fails", async () => {
		let refuse;
		api.update.mockReturnValue(
			new Promise((_resolve, reject) => {
				refuse = reject;
			}),
		);
		const view = setup();
		await ready(view);
		act(() => view.result.current.toggle("b"));
		await waitFor(() =>
			expect(view.result.current.favourites).toEqual(["a", "c"]),
		);
		await waitFor(() => expect(api.update).toHaveBeenCalled());
		api.get.mockReturnValue(new Promise(() => {}));
		refuse(new Error("no"));
		await waitFor(() => expect(toast.error).toHaveBeenCalledTimes(1));
		await waitFor(() =>
			expect(view.result.current.favourites).toEqual(["a", "b", "c"]),
		);
	});

	it("undoes only the change that failed", async () => {
		api.update.mockRejectedValueOnce(new Error("no"));
		const view = setup();
		await ready(view);
		act(() => {
			view.result.current.toggle("d");
			view.result.current.toggle("e");
		});
		await waitFor(() => expect(api.update).toHaveBeenCalledTimes(2));
		expect(api.update).toHaveBeenLastCalledWith({
			for_user: "u1",
			favourite_hosts: ["a", "b", "c", "e"],
		});
	});

	it("keeps a favourite that another tab saved in the meantime", async () => {
		const view = setup();
		await ready(view);
		saved = { ...saved, favourite_hosts: ["a", "b", "c", "other-tab"] };
		act(() => view.result.current.toggle("d"));
		await waitFor(() =>
			expect(api.update).toHaveBeenCalledWith({
				for_user: "u1",
				favourite_hosts: ["a", "b", "c", "other-tab", "d"],
			}),
		);
	});

	it("names the user who clicked, and leaves the next user's data alone when refused", async () => {
		let refuse;
		api.update.mockReturnValue(
			new Promise((_resolve, reject) => {
				refuse = reject;
			}),
		);
		const view = setup();
		await ready(view);
		act(() => view.result.current.toggle("b"));
		await waitFor(() =>
			expect(api.update).toHaveBeenCalledWith({
				for_user: "u1",
				favourite_hosts: ["a", "c"],
			}),
		);
		view.client.clear();
		view.client.setQueryData(["userPreferences"], {
			ui_preferences: { favourite_hosts: ["theirs"] },
		});
		await act(async () => refuse(new Error("409")));
		expect(toast.error).not.toHaveBeenCalled();
		expect(
			view.client.getQueryData(["userPreferences"]).ui_preferences
				.favourite_hosts,
		).toEqual(["theirs"]);
	});

	it("is not full when some of the 50 hosts are gone", async () => {
		const ids = Array.from({ length: 50 }, (_, i) => `h${i}`);
		saved = { favourite_hosts: ids };
		api.getHosts.mockResolvedValue({
			data: { items: ids.slice(1).map((id) => ({ id })) },
		});
		const view = setup();
		await waitFor(() => expect(api.getHosts).toHaveBeenCalledTimes(1));
		await waitFor(() => expect(view.result.current.full).toBe(false));
	});

	it("never writes when the preferences are not loaded", async () => {
		api.get.mockRejectedValue(new Error("down"));
		const view = setup();
		await waitFor(() => expect(api.get).toHaveBeenCalled());
		act(() => view.result.current.toggle("a"));
		expect(view.result.current.loaded).toBe(false);
		expect(toast.error).toHaveBeenCalled();
		expect(api.update).not.toHaveBeenCalled();
	});

	it("stops at 50, explains why, and still lets a favourite be removed", async () => {
		const ids = Array.from({ length: 50 }, (_, i) => `h${i}`);
		saved = { favourite_hosts: ids };
		const view = setup();
		await ready(view);
		expect(view.result.current.full).toBe(true);
		act(() => view.result.current.toggle("extra"));
		expect(toast.info).toHaveBeenCalledWith(expect.stringContaining("50"));
		expect(api.update).not.toHaveBeenCalled();
		act(() => view.result.current.toggle("h0"));
		await waitFor(() =>
			expect(api.update).toHaveBeenCalledWith({
				for_user: "u1",
				favourite_hosts: ids.slice(1),
			}),
		);
	});

	it("drops hosts that no longer exist with the next change, not before", async () => {
		const view = setup((client) =>
			client.setQueryData(["hosts", "favourites", ["a", "b", "c"]], {
				items: [{ id: "a" }, { id: "c" }],
			}),
		);
		await ready(view);
		expect(api.update).not.toHaveBeenCalled();
		act(() => view.result.current.toggle("d"));
		await waitFor(() =>
			expect(api.update).toHaveBeenCalledWith({
				for_user: "u1",
				favourite_hosts: ["a", "c", "d"],
			}),
		);
	});

	it("reads hosts by ID with a limit, every 60 seconds, never in a hidden tab", async () => {
		api.getHosts.mockResolvedValue({ data: { items: [] } });
		const query = favouriteHostsQuery(["a", "b"]);
		await query.queryFn();
		expect(api.getHosts).toHaveBeenCalledWith({
			filter: "selected",
			selected: "a,b",
			limit: 50,
		});
		expect(query.queryKey).toEqual(["hosts", "favourites", ["a", "b"]]);
		expect(query.refetchInterval).toBe(60000);
		expect(query.refetchIntervalInBackground).toBe(false);
		expect(favouriteHostsQuery([]).enabled).toBe(false);
	});
});

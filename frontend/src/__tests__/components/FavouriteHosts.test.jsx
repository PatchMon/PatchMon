import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.hoisted(() => ({
	get: vi.fn(),
	update: vi.fn(),
	getHosts: vi.fn(),
}));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: { id: "u1" },
		canViewHosts: () => true,
		canViewPackages: () => true,
	}),
}));
vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	userPreferencesAPI: { get: api.get, update: api.update },
	dashboardAPI: { getHosts: api.getHosts },
	settingsAPI: { getPublic: async () => ({ data: { update_interval: 60 } }) },
	alertsAPI: { getAlertConfigByType: async () => ({ data: { data: {} } }) },
}));

import FavouriteHosts from "../../components/dashboard/FavouriteHosts";
import { ToastProvider } from "../../contexts/ToastContext";
import { DESKTOP_WIDTH, setViewport } from "../viewport";

const host = (id, extra = {}) => ({
	id,
	api_id: `api-${id}`,
	friendly_name: `host-${id}`,
	status: "active",
	last_update: new Date().toISOString(),
	updatesCount: 0,
	securityUpdatesCount: 0,
	totalPackagesCount: 400,
	...extra,
});

let saved;
let fleet;

const show = () =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<ToastProvider>
				<MemoryRouter>
					<FavouriteHosts />
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);

const HINT = "Star the hosts you want to keep an eye on.";
const tile = async (name) =>
	(await screen.findByRole("link", { name })).closest("li");

beforeEach(() => {
	vi.clearAllMocks();
	setViewport(DESKTOP_WIDTH);
	saved = [];
	fleet = [host("a"), host("b")];
	api.get.mockImplementation(async () => ({
		data: { ui_preferences: { favourite_hosts: saved } },
	}));
	api.update.mockImplementation(async (patch) => {
		saved = patch.favourite_hosts;
		return { data: {} };
	});
	api.getHosts.mockImplementation(async (params) => {
		const items =
			params.filter === "selected"
				? fleet.filter((h) => params.selected.split(",").includes(h.id))
				: fleet;
		return { data: { items, total: items.length } };
	});
	vi.stubGlobal(
		"fetch",
		vi.fn(async () => ({
			ok: true,
			json: async () => ({
				data: { "api-a": { connected: true, secure: true } },
			}),
		})),
	);
});

afterEach(() => {
	vi.useRealTimers();
	vi.unstubAllGlobals();
});

describe("FavouriteHosts", () => {
	it("shows the hint without asking for hosts, then one small page on opening", async () => {
		show();
		expect(await screen.findByText(HINT)).toBeInTheDocument();
		expect(
			screen.getByRole("link", { name: "Go to the host list" }),
		).toHaveAttribute("href", "/hosts");
		expect(api.getHosts).not.toHaveBeenCalled();

		const box = screen.getByRole("searchbox");
		fireEvent.focus(box);
		await screen.findByRole("button", { name: "Favourite host-a" });
		expect(api.getHosts).toHaveBeenCalledTimes(1);
		expect(api.getHosts.mock.calls[0][0]).toMatchObject({ limit: 10 });

		fireEvent.change(box, { target: { value: "h" } });
		expect(
			await screen.findByText("Type at least 2 characters"),
		).toBeInTheDocument();
		expect(api.getHosts).toHaveBeenCalledTimes(1);

		fireEvent.change(box, { target: { value: "ho" } });
		await waitFor(() => expect(api.getHosts).toHaveBeenCalledTimes(2));
		expect(api.getHosts.mock.calls[1][0]).toMatchObject({
			search: "ho",
			limit: 10,
		});
	});

	it("adds a host from the picker and shows its tile", async () => {
		show();
		fireEvent.focus(await screen.findByRole("searchbox"));
		fireEvent.click(
			await screen.findByRole("button", { name: "Favourite host-a" }),
		);
		expect(await tile("host-a")).toBeInTheDocument();
		expect(api.update).toHaveBeenCalledWith({
			for_user: "u1",
			favourite_hosts: ["a"],
		});
		expect(screen.queryByText(HINT)).toBeNull();
		fireEvent.click(screen.getByRole("button", { name: "Done" }));
		expect(screen.queryByRole("searchbox")).toBeNull();
	});

	it("puts hosts that need attention first and keeps the rest in the user's order", async () => {
		saved = ["b", "a", "c"];
		fleet = [
			host("a"),
			host("b"),
			host("c", { updatesCount: 3, securityUpdatesCount: 2 }),
		];
		global.fetch.mockResolvedValue({
			ok: true,
			json: async () => ({ data: {} }),
		});
		show();
		const urgent = await tile("host-c");
		expect(
			screen.getAllByRole("link", { name: /^host-/ }).map((l) => l.textContent),
		).toEqual(["host-c", "host-b", "host-a"]);
		expect(
			within(urgent).getByRole("link", { name: "3 updates" }),
		).toHaveAttribute("href", "/packages?host=c&filter=outdated");
		expect(
			within(urgent).getByRole("link", { name: "2 security" }),
		).toBeInTheDocument();
	});

	it.each([
		["pending", { status: "pending", totalPackagesCount: 0 }],
		[
			"without package data",
			{ totalPackagesCount: 0, updateState: "up_to_date" },
		],
	])("never calls a host that is %s up to date", async (_label, extra) => {
		saved = ["a"];
		fleet = [host("a", extra)];
		show();
		const row = await tile("host-a");
		expect(within(row).getByText("No package data")).toBeInTheDocument();
		expect(within(row).getByText("Updates not known yet")).toBeInTheDocument();
		expect(within(row).queryByText("Up to date")).toBeNull();
	});

	it("judges a disconnected host by the threshold of its own policy", async () => {
		saved = ["a", "b"];
		fleet = [host("a", { host_down_threshold_seconds: 300 }), host("b")];
		const dropped = {
			connected: false,
			secure: true,
			disconnected_seconds_ago: 60,
		};
		fetch.mockResolvedValue({
			ok: true,
			json: async () => ({ data: { "api-a": dropped, "api-b": dropped } }),
		});
		show();
		await waitFor(() =>
			expect(
				screen
					.getAllByRole("link", { name: /^host-/ })
					.map((link) => link.textContent),
			).toEqual(["host-b", "host-a"]),
		);
	});

	it("offers to add more hosts next to the ones already chosen", async () => {
		saved = ["a"];
		show();
		await tile("host-a");
		expect(screen.queryByRole("searchbox")).toBeNull();
		fireEvent.click(screen.getByRole("button", { name: "Add hosts" }));
		fireEvent.focus(screen.getByRole("searchbox"));
		fireEvent.click(
			await screen.findByRole("button", { name: "Favourite host-b" }),
		);
		await waitFor(() => expect(saved).toEqual(["a", "b"]));
	});

	it("leaves out a deleted host and writes nothing", async () => {
		saved = ["a", "gone"];
		show();
		await tile("host-a");
		expect(screen.getAllByRole("link", { name: /^host-/ })).toHaveLength(1);
		expect(api.update).not.toHaveBeenCalled();
	});

	it("shows the hint when every favourite is gone", async () => {
		saved = ["gone"];
		show();
		expect(await screen.findByText(HINT)).toBeInTheDocument();
		expect(screen.queryByRole("alert")).toBeNull();
		expect(api.update).not.toHaveBeenCalled();
	});

	it.each([
		["hosts", () => api.getHosts.mockRejectedValue(new Error("down"))],
		["preferences", () => api.get.mockRejectedValue(new Error("down"))],
	])("shows an error when the %s fail to load", async (_label, fail) => {
		saved = ["a"];
		fail();
		show();
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"Could not load your favourite hosts",
		);
		expect(screen.queryByText(HINT)).toBeNull();
	});

	it("shows eight hosts until asked for all", async () => {
		saved = Array.from({ length: 10 }, (_, i) => `n${i}`);
		fleet = saved.map((id) => host(id));
		show();
		await tile("host-n0");
		expect(screen.getAllByRole("link", { name: /^host-/ })).toHaveLength(8);
		fireEvent.click(screen.getByRole("button", { name: "Show all 10" }));
		expect(screen.getAllByRole("link", { name: /^host-/ })).toHaveLength(10);
	});

	it("reads only by ID with a limit, and not again before 60 seconds", async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		saved = ["a", "b"];
		show();
		await tile("host-a");
		await waitFor(() => expect(global.fetch).toHaveBeenCalledTimes(1));
		await act(() => vi.advanceTimersByTimeAsync(55000));
		expect(api.getHosts).toHaveBeenCalledTimes(1);
		expect(global.fetch).toHaveBeenCalledTimes(1);
		await act(() => vi.advanceTimersByTimeAsync(6000));
		expect(api.getHosts).toHaveBeenCalledTimes(2);
		expect(global.fetch).toHaveBeenCalledTimes(2);
		for (const [params] of api.getHosts.mock.calls)
			expect(params).toEqual({
				filter: "selected",
				selected: "a,b",
				limit: 50,
			});
	});

	it("does not poll while the tab is hidden", async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		saved = ["a"];
		show();
		await tile("host-a");
		await waitFor(() => expect(global.fetch).toHaveBeenCalledTimes(1));
		const hidden = vi
			.spyOn(document, "visibilityState", "get")
			.mockReturnValue("hidden");
		await act(() => vi.advanceTimersByTimeAsync(200000));
		expect(api.getHosts).toHaveBeenCalledTimes(1);
		expect(global.fetch).toHaveBeenCalledTimes(1);
		hidden.mockRestore();
	});
});

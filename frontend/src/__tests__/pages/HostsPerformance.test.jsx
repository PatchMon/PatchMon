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
import { ToastProvider } from "../../contexts/ToastContext";
import Hosts from "../../pages/Hosts";
import { dashboardAPI } from "../../utils/api";
import { DESKTOP_WIDTH, MOBILE_WIDTH, setViewport } from "../viewport";

vi.setConfig({ testTimeout: 15000 });

const { counters, fleet } = vi.hoisted(() => ({
	counters: { inlineEdit: 0 },
	fleet: { total: 2 },
}));

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));

vi.mock("../../ee/macos/useMacLicenceGate", () => ({
	useMacLicenceGate: () => ({
		locked: false,
		destination: null,
		redirect: vi.fn(),
	}),
}));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		canViewHosts: () => true,
		canViewPackages: () => true,
		canManagePatching: () => true,
		canRebootHosts: () => true,
		canManageHosts: () => true,
	}),
}));

vi.mock("../../components/InlineEdit", () => ({
	default: ({ value }) => {
		counters.inlineEdit += 1;
		return <span>{value}</span>;
	},
}));

vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	const ok = (data) => vi.fn(() => Promise.resolve({ data }));
	return {
		...actual,
		dashboardAPI: {
			getHosts: vi.fn(),
			getHostFilterOptions: ok({ osDistribution: [] }),
			getHostCounts: ok({ total: 2 }),
			getWsStatusSummary: ok({}),
		},
		hostGroupsAPI: { list: ok([]) },
		settingsAPI: { getPublic: ok({}), get: ok({}), update: ok({}) },
		userPreferencesAPI: {
			get: ok({
				hosts_column_config: [{ id: "hostname", visible: true, order: 2 }],
			}),
			update: ok({}),
		},
		alertsAPI: { getAlertConfigByType: ok({ data: {} }) },
		adminHostsAPI: {},
	};
});

const makeHost = (i) => ({
	id: `h${i}`,
	api_id: `api-${i}`,
	hostname: `host-${i}.example.com`,
	friendly_name: `host-${i}`,
	os_type: "Ubuntu",
	os_version: "22.04",
	status: "active",
	auto_update: false,
	agent_version: "2.1.4",
	host_group_memberships: [],
	updatesCount: 1,
	securityUpdatesCount: 0,
	last_update: new Date().toISOString(),
});

const serveFleet = (total) => {
	fleet.total = total;
	dashboardAPI.getHosts.mockImplementation((params) => {
		const offset = Number(params.offset || 0);
		const limit = Number(params.limit || 50);
		const count = Math.max(0, Math.min(limit, total - offset));
		return Promise.resolve({
			data: {
				items: Array.from({ length: count }, (_, i) => makeHost(offset + i)),
				total,
				limit,
				offset,
			},
		});
	});
};

const renderHosts = (entry = "/hosts") => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	const view = render(
		<QueryClientProvider client={queryClient}>
			<ToastProvider>
				<MemoryRouter initialEntries={[entry]}>
					<Hosts />
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);
	return { ...view, queryClient };
};

const tableRows = (c) => c.querySelectorAll("tr[data-host-row]");
const cards = (c) => c.querySelectorAll("div[data-host-row]");

// Saved columns load apart from the hosts, so rows can show under the default columns first.
const savedColumns = (c) =>
	waitFor(() =>
		expect(c.querySelector('th[title="System hostname"]')).not.toBeNull(),
	);

const memoryStorage = () => {
	const data = new Map();
	return {
		getItem: (key) => (data.has(key) ? data.get(key) : null),
		setItem: (key, value) => data.set(key, String(value)),
		removeItem: (key) => data.delete(key),
		clear: () => data.clear(),
	};
};

beforeEach(() => {
	vi.stubGlobal("localStorage", memoryStorage());
	counters.inlineEdit = 0;
	dashboardAPI.getHosts.mockReset();
	vi.stubGlobal(
		"fetch",
		vi.fn(() =>
			Promise.resolve({ ok: true, json: () => Promise.resolve({ data: {} }) }),
		),
	);
	setViewport(DESKTOP_WIDTH);
});

afterEach(() => {
	vi.unstubAllGlobals();
});

describe("Hosts renders one view per viewport", () => {
	it("renders only table rows on desktop", async () => {
		serveFleet(2);
		const { container } = renderHosts();
		await screen.findAllByText("host-0");
		expect(tableRows(container)).toHaveLength(2);
		expect(cards(container)).toHaveLength(0);
	});

	it("renders only cards on mobile", async () => {
		setViewport(MOBILE_WIDTH);
		serveFleet(2);
		const { container } = renderHosts();
		await screen.findAllByText("host-0");
		expect(cards(container)).toHaveLength(2);
		expect(tableRows(container)).toHaveLength(0);
		expect(container.querySelector("table")).toBeNull();
	});

	it("selects from a mobile card and toggles by tapping once selecting", async () => {
		setViewport(MOBILE_WIDTH);
		serveFleet(2);
		const { container } = renderHosts();
		await screen.findAllByText("host-0");
		const [first, second] = cards(container);
		fireEvent.click(
			within(first).getByRole("button", { name: "Select host-0" }),
		);
		expect(first.className).toContain("ring-primary-500");
		fireEvent.click(within(second).getByText("host-1"));
		expect(second.className).not.toContain("ring-primary-500");
		fireEvent.click(second);
		expect(second.className).toContain("ring-primary-500");
	});

	it("switches views when the viewport crosses the breakpoint", async () => {
		const viewport = setViewport(DESKTOP_WIDTH);
		serveFleet(2);
		const { container } = renderHosts();
		await screen.findAllByText("host-0");
		expect(tableRows(container)).toHaveLength(2);
		act(() => viewport.resize(MOBILE_WIDTH));
		expect(cards(container)).toHaveLength(2);
		expect(tableRows(container)).toHaveLength(0);
		act(() => viewport.resize(DESKTOP_WIDTH));
		expect(tableRows(container)).toHaveLength(2);
		expect(cards(container)).toHaveLength(0);
	});

	it("keeps the empty state on both viewports", async () => {
		setViewport(MOBILE_WIDTH);
		serveFleet(0);
		renderHosts("/hosts?search=nothing");
		expect(
			await screen.findByText("No hosts match your current filters"),
		).toBeInTheDocument();
	});
});

describe("Hosts row memoisation", () => {
	const clickSelect = (container, index) =>
		fireEvent.click(
			within(tableRows(container)[index]).getByRole("button", {
				name: `Select host-${index}`,
			}),
		);

	const rendersOfClick = (container, index) => {
		counters.inlineEdit = 0;
		clickSelect(container, index);
		return counters.inlineEdit;
	};

	const showFleetAt = async (time) => {
		vi.useFakeTimers({ toFake: ["Date"] });
		vi.setSystemTime(new Date(time));
		localStorage.setItem("hosts-page-size", "200");
		serveFleet(200);
		const { container, queryClient } = renderHosts();
		await waitFor(() => expect(tableRows(container)).toHaveLength(200), {
			timeout: 8000,
		});
		await savedColumns(container);
		await waitFor(() => expect(queryClient.isFetching()).toBe(0));
		expect(tableRows(container)).toHaveLength(200);
		return container;
	};

	afterEach(() => vi.useRealTimers());

	it("re-renders only the toggled row, not the whole page of 200", async () => {
		const container = await showFleetAt("2026-12-27T08:19:30Z");
		vi.setSystemTime(new Date("2026-12-27T08:19:35Z"));
		expect(rendersOfClick(container, 5)).toBe(1);
		expect(rendersOfClick(container, 6)).toBe(1);
		expect(rendersOfClick(container, 5)).toBe(1);
		expect(tableRows(container)[6]).toHaveClass("row-selected");
	});

	it("re-renders every row once when a new minute has begun", async () => {
		const container = await showFleetAt("2026-12-27T08:19:59Z");
		vi.setSystemTime(new Date("2026-12-27T08:20:01Z"));
		expect(rendersOfClick(container, 5)).toBe(200);
		expect(rendersOfClick(container, 6)).toBe(1);
	});
});

describe("Hosts minute tick", () => {
	it("refreshes relative times in memoised rows without any other state change", async () => {
		vi.useFakeTimers({ toFake: ["Date"] });
		const spy = vi.spyOn(globalThis, "setInterval");
		try {
			serveFleet(1);
			const { container } = renderHosts();
			await waitFor(() => expect(tableRows(container)).toHaveLength(1));
			const cell = () => tableRows(container)[0];
			expect(cell()).toHaveTextContent("just now");

			const tickCallbacks = spy.mock.calls
				.filter(([, delay]) => delay === 60000)
				.map(([cb]) => cb);
			expect(tickCallbacks.length).toBeGreaterThan(0);
			vi.setSystemTime(Date.now() + 61000);
			act(() => {
				for (const cb of tickCallbacks) cb();
			});
			expect(cell()).toHaveTextContent("1 min ago");
		} finally {
			spy.mockRestore();
			vi.useRealTimers();
		}
	});

	it("refreshes the mobile card age too", async () => {
		vi.useFakeTimers({ toFake: ["Date"] });
		const spy = vi.spyOn(globalThis, "setInterval");
		try {
			setViewport(MOBILE_WIDTH);
			serveFleet(1);
			const { container } = renderHosts();
			await waitFor(() => expect(cards(container)).toHaveLength(1));
			expect(cards(container)[0]).toHaveTextContent("Updated just now");
			const tickCallbacks = spy.mock.calls
				.filter(([, delay]) => delay === 60000)
				.map(([cb]) => cb);
			vi.setSystemTime(Date.now() + 61000);
			act(() => {
				for (const cb of tickCallbacks) cb();
			});
			expect(cards(container)[0]).toHaveTextContent("Updated 1 min ago");
		} finally {
			spy.mockRestore();
			vi.useRealTimers();
		}
	});
});

describe("Hosts scroll position and table semantics", () => {
	it("returns the list to the top when the sort changes", async () => {
		serveFleet(5);
		const { container } = renderHosts();
		await waitFor(() => expect(tableRows(container)).toHaveLength(5));
		await savedColumns(container);
		const scroller = container.querySelector(".overflow-auto");
		scroller.scrollTop = 400;
		fireEvent.click(
			screen.getAllByRole("button", { name: /^hostname\s*,/i })[0],
		);
		await waitFor(() => expect(scroller.scrollTop).toBe(0));
	});

	it("labels the windowed table with row count and row indexes", async () => {
		serveFleet(1200);
		const { container } = renderHosts("/hosts?pageSize=all");
		await waitFor(() =>
			expect(screen.getByText("1,200 hosts")).toBeInTheDocument(),
		);
		const table = container.querySelector("table");
		expect(table).toHaveAttribute("aria-rowcount", "1201");
		expect(table.querySelector("thead tr")).toHaveAttribute(
			"aria-rowindex",
			"1",
		);
		expect(tableRows(container)[0]).toHaveAttribute("aria-rowindex", "2");
		expect(tableRows(container)[3]).toHaveAttribute("aria-rowindex", "5");
	});

	it("leaves row semantics alone for normal pages", async () => {
		serveFleet(3);
		const { container } = renderHosts();
		await waitFor(() => expect(tableRows(container)).toHaveLength(3));
		expect(container.querySelector("table")).not.toHaveAttribute(
			"aria-rowcount",
		);
		expect(tableRows(container)[0]).not.toHaveAttribute("aria-rowindex");
	});
});

describe("Hosts rows per page", () => {
	const sizeSelect = () =>
		screen.getByDisplayValue(/^(25|50|100|200|500|All)$/);

	it("offers All last and never defaults to it", async () => {
		serveFleet(2);
		renderHosts();
		await screen.findAllByText("host-0");
		const options = Array.from(sizeSelect().options).map((o) => o.textContent);
		expect(options).toEqual(["25", "50", "100", "200", "500", "All"]);
		expect(sizeSelect()).toHaveValue("50");
		expect(
			dashboardAPI.getHosts.mock.calls.every(([p]) => p.limit === 50),
		).toBe(true);
	});

	it("keeps honouring older stored values and ignores junk", async () => {
		localStorage.setItem("hosts-page-size", "100");
		serveFleet(2);
		const first = renderHosts();
		await screen.findAllByText("host-0");
		expect(sizeSelect()).toHaveValue("100");
		first.unmount();

		localStorage.setItem("hosts-page-size", "everything");
		renderHosts();
		await screen.findAllByText("host-0");
		expect(sizeSelect()).toHaveValue("50");
	});

	it("persists All and loads every matching host in 500 chunks", async () => {
		serveFleet(1200);
		const { container } = renderHosts();
		await screen.findAllByText("host-0");
		fireEvent.change(sizeSelect(), { target: { value: "all" } });
		expect(localStorage.getItem("hosts-page-size")).toBe("all");
		await waitFor(
			() => expect(screen.getByText("1,200 hosts")).toBeInTheDocument(),
			{ timeout: 5000 },
		);
		const allCalls = dashboardAPI.getHosts.mock.calls
			.map(([p]) => p)
			.filter((p) => p.limit === 500);
		expect(allCalls.map((p) => p.offset)).toEqual([0, 500, 1000]);
		expect(screen.queryByLabelText("Next hosts page")).toBeNull();
		expect(screen.queryByLabelText("Previous hosts page")).toBeNull();
		expect(screen.queryByText(/Page \d+ of/)).toBeNull();
		expect(tableRows(container).length).toBeGreaterThan(0);
		expect(tableRows(container).length).toBeLessThan(100);
	});

	it("restores paging when switching back from All", async () => {
		localStorage.setItem("hosts-page-size", "all");
		serveFleet(120);
		renderHosts();
		await screen.findAllByText("host-0");
		fireEvent.change(sizeSelect(), { target: { value: "25" } });
		await waitFor(() =>
			expect(screen.getByLabelText("Next hosts page")).toBeInTheDocument(),
		);
		expect(localStorage.getItem("hosts-page-size")).toBe("25");
	});

	it("combines All with search and filters", async () => {
		serveFleet(1100);
		renderHosts(
			"/hosts?pageSize=all&search=web&group=g1&osFilter=ubuntu&hideStale=true&sort=hostname&order=desc",
		);
		await waitFor(() =>
			expect(screen.getByText("1,100 hosts")).toBeInTheDocument(),
		);
		const calls = dashboardAPI.getHosts.mock.calls
			.map(([p]) => p)
			.filter((p) => p.limit === 500);
		expect(calls).toHaveLength(3);
		for (const params of calls) {
			expect(params).toMatchObject({
				search: "web",
				group: "g1",
				os: "ubuntu",
				hideStale: "true",
				order: "desc",
			});
		}
	});

	it("shows progress while chunks are still arriving", async () => {
		let release;
		const gate = new Promise((r) => {
			release = r;
		});
		serveFleet(1200);
		const base = dashboardAPI.getHosts.getMockImplementation();
		dashboardAPI.getHosts.mockImplementation(async (params, config) => {
			if (Number(params.offset) === 500) await gate;
			return base(params, config);
		});
		renderHosts("/hosts?pageSize=all");
		expect(
			await screen.findByText("Loaded 500 of 1,200", {}, { timeout: 5000 }),
		).toBeInTheDocument();
		release();
		await waitFor(
			() => expect(screen.getByText("1,200 hosts")).toBeInTheDocument(),
			{ timeout: 5000 },
		);
	});

	it("labels select all honestly while loading and once complete", async () => {
		let release;
		const gate = new Promise((r) => {
			release = r;
		});
		serveFleet(1200);
		const base = dashboardAPI.getHosts.getMockImplementation();
		dashboardAPI.getHosts.mockImplementation(async (params, config) => {
			if (Number(params.offset) === 1000) await gate;
			return base(params, config);
		});
		renderHosts("/hosts?pageSize=all");
		await screen.findByText("Loaded 1,000 of 1,200", {}, { timeout: 5000 });
		expect(
			screen.getByRole("button", {
				name: "Select all 1,000 loaded hosts (200 still loading)",
			}),
		).toBeInTheDocument();
		release();
		const button = await screen.findByRole(
			"button",
			{ name: "Select all 1,200 matching hosts" },
			{ timeout: 5000 },
		);
		fireEvent.click(button);
		expect(
			(await screen.findAllByText("1200 hosts selected", {}, { timeout: 5000 }))
				.length,
		).toBeGreaterThan(0);
	});

	it("windows the mobile card list in All mode", async () => {
		setViewport(MOBILE_WIDTH);
		serveFleet(900);
		const { container } = renderHosts("/hosts?pageSize=all");
		await waitFor(() =>
			expect(screen.getByText("900 hosts")).toBeInTheDocument(),
		);
		expect(cards(container).length).toBeGreaterThan(0);
		expect(cards(container).length).toBeLessThan(100);
		expect(container.querySelector("[data-window-spacer]")).not.toBeNull();
	});

	it("falls back to the 500 host slab the server allows for Reporting and Connection filters", async () => {
		serveFleet(300);
		renderHosts("/hosts?pageSize=all&status=reporting");
		await waitFor(() => expect(dashboardAPI.getHosts).toHaveBeenCalled());
		const limits = dashboardAPI.getHosts.mock.calls.map(([p]) => p.limit);
		expect(new Set(limits)).toEqual(new Set([500]));
	});
});

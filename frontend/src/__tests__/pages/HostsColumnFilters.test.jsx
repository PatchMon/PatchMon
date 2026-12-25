import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ToastProvider } from "../../contexts/ToastContext";
import Hosts from "../../pages/Hosts";
import { dashboardAPI } from "../../utils/api";
import { DESKTOP_WIDTH, setViewport } from "../viewport";

vi.setConfig({ testTimeout: 15000 });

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

vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	const ok = (data) => vi.fn(() => Promise.resolve({ data }));
	return {
		...actual,
		dashboardAPI: {
			getHosts: ok({
				items: [
					{
						id: "h1",
						api_id: "a1",
						hostname: "web-01",
						friendly_name: "web-01",
						os_type: "Ubuntu",
						os_version: "22.04",
						status: "active",
						agent_version: "2.1.0",
						host_group_memberships: [],
						updatesCount: 0,
						securityUpdatesCount: 0,
						last_update: new Date().toISOString(),
					},
				],
				total: 1,
				limit: 50,
				offset: 0,
			}),
			getHostFacets: vi.fn(({ column }) =>
				Promise.resolve({
					data:
						column === "reporting"
							? {
									column,
									values: [
										{ value: "stale", count: 12 },
										{ value: "reporting", count: 5 },
									],
									distinct: 2,
									truncated: false,
								}
							: column === "group"
								? {
										column,
										values: [
											{ value: "g1", count: 4 },
											{ value: "~none", count: 2 },
										],
										distinct: 2,
										truncated: false,
									}
								: {
										column,
										values: [
											{ value: "ubuntu", count: 7 },
											{ value: "debian", count: 3 },
											{ value: "", count: 1 },
										],
										distinct: 3,
										truncated: false,
									},
				}),
			),
			getHostFilterOptions: ok({ osDistribution: [] }),
			getHostCounts: ok({ total: 1 }),
			getWsStatusSummary: ok({}),
		},
		hostGroupsAPI: { list: ok([{ id: "g1", name: "Web" }]) },
		settingsAPI: { getPublic: ok({}), get: ok({}), update: ok({}) },
		userPreferencesAPI: {
			get: ok({
				hosts_column_config: [
					{ id: "hostname", visible: true, order: 2 },
					{ id: "auto_update", visible: true, order: 9 },
				],
			}),
			update: ok({}),
		},
		alertsAPI: { getAlertConfigByType: ok({ data: {} }) },
		adminHostsAPI: {},
	};
});

let location;
const Probe = () => {
	location = useLocation();
	return null;
};

const renderAt = (entry) => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={queryClient}>
			<ToastProvider>
				<MemoryRouter initialEntries={[entry]}>
					<Hosts />
					<Probe />
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);
};

const params = () => new URLSearchParams(location.search);
const lastHostsQuery = () => dashboardAPI.getHosts.mock.calls.at(-1)[0];

beforeEach(() => {
	setViewport(DESKTOP_WIDTH);
	dashboardAPI.getHosts.mockClear();
	dashboardAPI.getHostFacets.mockClear();
	localStorage.clear();
	vi.stubGlobal(
		"fetch",
		vi.fn(() =>
			Promise.resolve({ ok: true, json: () => Promise.resolve({ data: {} }) }),
		),
	);
});

afterEach(() => {
	vi.unstubAllGlobals();
});

describe("Hosts column header filters", () => {
	it("offers a filter on every filterable column and none on the rest", async () => {
		renderAt("/hosts");
		await screen.findAllByText("web-01");
		await screen.findByRole("button", { name: "Filter Hostname" });
		for (const label of [
			"Name",
			"Hostname",
			"Group",
			"OS",
			"Agent",
			"Auto-update",
			"WebSocket",
			"Integrations",
			"Reporting",
			"Reboot",
		]) {
			expect(
				screen.getByRole("button", { name: `Filter ${label}` }),
			).toBeInTheDocument();
		}
		for (const label of ["Uptime", "Updates", "Security", "Last update"]) {
			expect(
				screen.queryByRole("button", { name: `Filter ${label}` }),
			).toBeNull();
		}
	});

	it("loads the value list from the server with the other filters applied", async () => {
		renderAt("/hosts?fAgentVersion=2.1.0&fOs=debian&search=web");
		await screen.findAllByText("web-01");
		fireEvent.click(screen.getByRole("button", { name: "Filter OS (active)" }));
		const dialog = await screen.findByRole("dialog", { name: "Filter OS" });
		await within(dialog).findByText("Ubuntu");
		const call = dashboardAPI.getHostFacets.mock.calls.at(-1)[0];
		expect(call.column).toBe("os");
		expect(call.fAgentVersion).toEqual(["2.1.0"]);
		expect(call.search).toBe("web");
		expect(call.sort).toBeUndefined();
		expect(within(dialog).getByText("(Blanks)")).toBeInTheDocument();
		expect(
			within(dialog).getByRole("button", { name: /Debian/ }),
		).toHaveAttribute("aria-pressed", "true");
	});

	it("writes selected values to the URL and sends them to the list API", async () => {
		renderAt("/hosts");
		await screen.findAllByText("web-01");
		fireEvent.click(screen.getByRole("button", { name: "Filter OS" }));
		const dialog = await screen.findByRole("dialog", { name: "Filter OS" });
		fireEvent.click(
			await within(dialog).findByRole("button", { name: /Ubuntu/ }),
		);
		fireEvent.click(within(dialog).getByRole("button", { name: /Blanks/ }));
		await waitFor(() =>
			expect(params().getAll("fOs")).toEqual(["ubuntu", "~blank"]),
		);
		await waitFor(() =>
			expect(lastHostsQuery().fOs).toEqual(["ubuntu", "~blank"]),
		);
		expect(params().get("page")).toBeNull();
		expect(
			screen.getByRole("button", {
				name: /Remove filter OS: Ubuntu, \(Blanks\)/,
			}),
		).toBeInTheDocument();
	});

	it("labels groups by name and searches them on the server", async () => {
		renderAt("/hosts");
		await screen.findAllByText("web-01");
		fireEvent.click(screen.getByRole("button", { name: "Filter Group" }));
		const dialog = await screen.findByRole("dialog", { name: "Filter Group" });
		await within(dialog).findByText("Web");
		expect(within(dialog).getByText("No group")).toBeInTheDocument();
		fireEvent.change(within(dialog).getByRole("searchbox"), {
			target: { value: "no" },
		});
		await waitFor(
			() =>
				expect(dashboardAPI.getHostFacets.mock.calls.at(-1)[0].q).toBe("no"),
			{ timeout: 2000 },
		);
		expect(dashboardAPI.getHostFacets.mock.calls.at(-1)[0].column).toBe(
			"group",
		);
	});

	it("applies text typed just before Done or Enter", async () => {
		renderAt("/hosts");
		await screen.findAllByText("web-01");
		fireEvent.click(screen.getByRole("button", { name: "Filter Name" }));
		let dialog = await screen.findByRole("dialog", { name: "Filter Name" });
		fireEvent.change(within(dialog).getByRole("searchbox"), {
			target: { value: "alpha" },
		});
		fireEvent.click(within(dialog).getByRole("button", { name: "Done" }));
		await waitFor(() => expect(params().get("fName")).toBe("alpha"));

		fireEvent.click(
			screen.getByRole("button", { name: "Filter Name (active)" }),
		);
		dialog = await screen.findByRole("dialog", { name: "Filter Name" });
		const box = within(dialog).getByRole("searchbox");
		fireEvent.change(box, { target: { value: "beta" } });
		fireEvent.keyDown(box, { key: "Enter" });
		await waitFor(() => expect(params().get("fName")).toBe("beta"));
		expect(screen.queryByRole("dialog", { name: "Filter Name" })).toBeNull();
	});

	it("does not reapply pending text after Clear", async () => {
		renderAt("/hosts?fName=alpha");
		await screen.findAllByText("web-01");
		fireEvent.click(
			screen.getByRole("button", { name: "Filter Name (active)" }),
		);
		const dialog = await screen.findByRole("dialog", { name: "Filter Name" });
		fireEvent.change(within(dialog).getByRole("searchbox"), {
			target: { value: "gamma" },
		});
		fireEvent.click(within(dialog).getByRole("button", { name: "Clear" }));
		await waitFor(() => expect(params().get("fName")).toBeNull());
		await new Promise((r) => setTimeout(r, 500));
		expect(params().get("fName")).toBeNull();
	});

	it("keeps focus where the user put it when the page scrolls", async () => {
		renderAt("/hosts");
		await screen.findAllByText("web-01");
		fireEvent.click(screen.getByRole("button", { name: "Filter OS" }));
		const dialog = await screen.findByRole("dialog", { name: "Filter OS" });
		const option = await within(dialog).findByRole("button", {
			name: /Debian/,
		});
		option.focus();
		fireEvent.scroll(window);
		await new Promise((r) => setTimeout(r, 50));
		expect(document.activeElement).toBe(option);
	});

	it("debounces a text filter and supports blanks only", async () => {
		renderAt("/hosts");
		await screen.findAllByText("web-01");
		fireEvent.click(
			await screen.findByRole("button", { name: "Filter Hostname" }),
		);
		const dialog = await screen.findByRole("dialog", {
			name: "Filter Hostname",
		});
		fireEvent.change(within(dialog).getByRole("searchbox"), {
			target: { value: "web" },
		});
		expect(params().get("fHostname")).toBeNull();
		await waitFor(() => expect(params().get("fHostname")).toBe("web"), {
			timeout: 2000,
		});
		fireEvent.click(within(dialog).getByRole("button", { name: /blanks/i }));
		await waitFor(() => expect(params().get("fHostname")).toBe("~blank"));
	});

	it("closes on Escape and returns focus to the funnel", async () => {
		renderAt("/hosts");
		await screen.findAllByText("web-01");
		const trigger = screen.getByRole("button", { name: "Filter Agent" });
		fireEvent.click(trigger);
		await screen.findByRole("dialog", { name: "Filter Agent" });
		fireEvent.keyDown(document.activeElement, { key: "Escape" });
		await waitFor(() =>
			expect(screen.queryByRole("dialog", { name: "Filter Agent" })).toBeNull(),
		);
		expect(document.activeElement).toBe(trigger);
	});

	it("closes on a click outside", async () => {
		renderAt("/hosts");
		await screen.findAllByText("web-01");
		fireEvent.click(screen.getByRole("button", { name: "Filter Agent" }));
		await screen.findByRole("dialog", { name: "Filter Agent" });
		fireEvent.mouseDown(document.body);
		await waitFor(() =>
			expect(screen.queryByRole("dialog", { name: "Filter Agent" })).toBeNull(),
		);
	});

	it("filters Reporting and Connection on the server with counts", async () => {
		renderAt("/hosts?connection=offline");
		await screen.findAllByText("web-01");
		expect(lastHostsQuery().connection).toBe("offline");
		fireEvent.click(screen.getByRole("button", { name: "Filter Reporting" }));
		const dialog = await screen.findByRole("dialog", {
			name: "Filter Reporting",
		});
		const stale = await within(dialog).findByRole("button", {
			name: /Stale\s*12/,
		});
		expect(
			within(dialog).getByRole("button", { name: /Overdue\s*0/ }),
		).toBeTruthy();
		const facetCall = dashboardAPI.getHostFacets.mock.calls.at(-1)[0];
		expect(facetCall.column).toBe("reporting");
		expect(facetCall.connection).toBe("offline");
		fireEvent.click(stale);
		await waitFor(() => expect(params().get("status")).toBe("stale"));
		await waitFor(() => expect(lastHostsQuery().reporting).toBe("stale"));
		expect(lastHostsQuery()).toMatchObject({ limit: 50, offset: 0 });
		expect(lastHostsQuery().status).toBeUndefined();
	});

	it("clears a column filter from its chip and from Clear all", async () => {
		renderAt("/hosts?fOs=ubuntu&fNotes=prod");
		await screen.findAllByText("web-01");
		fireEvent.click(
			screen.getByRole("button", { name: /Remove filter OS: Ubuntu/ }),
		);
		await waitFor(() => expect(params().getAll("fOs")).toEqual([]));
		expect(params().get("fNotes")).toBe("prod");
		fireEvent.click(screen.getByRole("button", { name: "Clear all" }));
		await waitFor(() => expect(params().get("fNotes")).toBeNull());
	});
});

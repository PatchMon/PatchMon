import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";
import Calendar from "../../pages/Calendar";
import { shouldRetryQuery } from "../../utils/license";
import {
	prefetchRoute,
	registerPrefetchClient,
} from "../../utils/routePrefetch";

const state = vi.hoisted(() => ({
	perms: {
		dashboard: true,
		hosts: true,
		reports: true,
		users: false,
		subscribe: true,
	},
	prefs: { ui_preferences: {} },
	response: { events: [], kinds_available: [], truncated: false },
}));

const api = vi.hoisted(() => ({
	events: vi.fn(),
	updatePrefs: vi.fn(),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		canViewDashboard: () => state.perms.dashboard,
		canViewHosts: () => state.perms.hosts,
		canViewReports: () => state.perms.reports,
		canViewCalendar: () => true,
		canSubscribeCalendar: () => state.perms.subscribe,
		canManageUsers: () => state.perms.users,
		hasModule: () => true,
	}),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: { alerts_enabled: true } }),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isDark: false, isGlass: false }),
	useThemeOptional: () => null,
}));
vi.mock("../../utils/calendarApi", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		calendarAPI: {
			...actual.calendarAPI,
			events: (...args) => api.events(...args),
			feeds: () => Promise.resolve([]),
		},
	};
});
vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		userPreferencesAPI: {
			get: () =>
				state.prefs
					? Promise.resolve({ data: state.prefs })
					: Promise.reject(new Error("down")),
			update: (patch) => api.updatePrefs(patch),
		},
		hostGroupsAPI: {
			...actual.hostGroupsAPI,
			list: () => Promise.resolve({ data: [{ id: "g1", name: "Production" }] }),
		},
	};
});
vi.mock("../../utils/policiesApi", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		policiesAPI: {
			...actual.policiesAPI,
			list: () => Promise.resolve([{ id: "p1", name: "Weekly" }]),
		},
	};
});
vi.mock("../../components/calendar/CalendarView", async () => {
	const { forwardRef, useEffect } = await import("react");
	return {
		default: forwardRef(
			({ events, onDatesSet, onEventClick, fcView }, _ref) => {
				useEffect(() => {
					onDatesSet({
						start: new Date(2026, 9, 26),
						end: new Date(2026, 11, 7),
						title: "November 2026",
						currentStart: new Date(2026, 10, 1),
					});
				}, [onDatesSet]);
				return (
					<div data-testid="calendar-view" data-view={fcView}>
						{events.map((e) => (
							<button
								key={e.id}
								type="button"
								className={e.className}
								onClick={(ev) =>
									onEventClick(e.extendedProps.source, ev.currentTarget)
								}
							>
								{e.title}
							</button>
						))}
					</div>
				);
			},
		),
	};
});

const EVENT = {
	uid: "patch_run-1@test",
	kind: "patch_run",
	title: "Patch run on web",
	start: "2026-11-20T10:00:00Z",
	end: "2026-11-20T11:00:00Z",
	all_day: false,
	status: "failed",
	link: "/patching/runs/1",
	refs: {
		policy_id: "p1",
		policy_name: "Weekly",
		host_count: 2,
		host_names: ["web-1", "web-2"],
	},
};

const LocationProbe = () => {
	const location = useLocation();
	return (
		<output data-testid="location">
			{location.pathname}
			{location.search}
		</output>
	);
};

const newClient = () =>
	new QueryClient({ defaultOptions: { queries: { retry: false } } });

const renderAt = (url = "/calendar", client = newClient()) =>
	render(
		<QueryClientProvider client={client}>
			<MemoryRouter initialEntries={[url]}>
				<ToastProvider>
					<ConfirmProvider>
						<Routes>
							<Route path="/calendar" element={<Calendar />} />
							<Route path="/" element={<p>Dashboard</p>} />
						</Routes>
						<LocationProbe />
					</ConfirmProvider>
				</ToastProvider>
			</MemoryRouter>
		</QueryClientProvider>,
	);

const lastParams = () => api.events.mock.calls.at(-1)[0];

describe("Calendar page", () => {
	beforeEach(() => {
		state.perms = {
			dashboard: true,
			hosts: true,
			reports: true,
			users: false,
			subscribe: true,
		};
		state.prefs = { ui_preferences: {} };
		state.response = {
			events: [EVENT],
			kinds_available: ["patch_run", "reboot", "server_job", "alert"],
			truncated: false,
		};
		api.events.mockReset();
		api.events.mockImplementation(() => Promise.resolve(state.response));
		api.updatePrefs.mockReset();
		api.updatePrefs.mockImplementation((patch) => {
			state.prefs = {
				ui_preferences: { ...state.prefs.ui_preferences, ...patch },
			};
			return Promise.resolve({ data: {} });
		});
	});

	it("requests the visible range with alerts left out by default", async () => {
		renderAt();
		expect(await screen.findByText("Patch run on web")).toBeInTheDocument();
		const params = lastParams();
		expect(params.from).toBe(new Date(2026, 9, 26).toISOString());
		expect(params.to).toBe(new Date(2026, 11, 7).toISOString());
		expect(params.kinds.split(",")).not.toContain("alert");
		expect(params.kinds.split(",")).not.toContain("server_job");
		expect(params.kinds.split(",")).toContain("patch_run");
	});

	it("shows only the kinds the server offers, server jobs and alerts off", async () => {
		renderAt();
		const group = await screen.findByRole("group", { name: "Event types" });
		const chips = within(group).getAllByRole("button");
		expect(chips.map((c) => c.textContent)).toEqual([
			"Patch runs",
			"Reboots",
			"Server jobs",
			"Alerts",
		]);
		expect(chips.map((c) => c.getAttribute("aria-pressed"))).toEqual([
			"true",
			"true",
			"false",
			"false",
		]);
	});

	it("maps filter changes to query params and the URL", async () => {
		renderAt();
		await screen.findByText("Patch run on web");
		fireEvent.click(
			within(screen.getByRole("group", { name: "Event types" })).getByRole(
				"button",
				{ name: "Alerts" },
			),
		);
		fireEvent.change(screen.getByLabelText("Status"), {
			target: { value: "failed" },
		});
		await waitFor(() => expect(lastParams().status).toBe("failed"));
		expect(lastParams().kinds.split(",")).toContain("alert");
		const loc = screen.getByTestId("location").textContent;
		expect(loc).toContain("status=failed");
		expect(loc).toContain("alert");
	});

	it("reads filters from the URL before the saved choice", async () => {
		state.prefs = {
			ui_preferences: { calendar_filters: { status: "done" } },
		};
		renderAt("/calendar?group=g1");
		await screen.findByText("Patch run on web");
		expect(lastParams().host_group_id).toBe("g1");
		expect(lastParams().status).toBeUndefined();
	});

	it("applies the saved filter choice when the URL has none", async () => {
		state.prefs = {
			ui_preferences: {
				calendar_filters: {
					kinds: null,
					host_group_id: null,
					policy_id: null,
					status: "done",
				},
			},
		};
		renderAt();
		await screen.findByText("Patch run on web");
		expect(lastParams().status).toBe("done");
	});

	it("takes the saved filters over once they load, and saves nothing before", async () => {
		state.prefs = null;
		const client = newClient();
		renderAt("/calendar", client);
		await screen.findByText("Patch run on web");
		expect(lastParams().status).toBeUndefined();
		state.prefs = {
			ui_preferences: { calendar_filters: { status: "done" } },
		};
		await act(() => client.refetchQueries({ queryKey: ["userPreferences"] }));
		await waitFor(() => expect(lastParams().status).toBe("done"));
		await act(() => new Promise((done) => setTimeout(done, 1000)));
		expect(api.updatePrefs).not.toHaveBeenCalled();
	});

	it("keeps a filter chosen while the saved ones were unknown on screen only", async () => {
		state.prefs = null;
		const client = newClient();
		renderAt("/calendar", client);
		await screen.findByText("Patch run on web");
		fireEvent.change(screen.getByLabelText("Status"), {
			target: { value: "failed" },
		});
		await waitFor(() => expect(lastParams().status).toBe("failed"));
		state.prefs = {
			ui_preferences: { calendar_filters: { status: "done" } },
		};
		await act(() => client.refetchQueries({ queryKey: ["userPreferences"] }));
		await act(() => new Promise((done) => setTimeout(done, 1000)));
		expect(lastParams().status).toBe("failed");
		expect(api.updatePrefs).not.toHaveBeenCalled();
	});

	it("keeps every kind switched off when that was the saved choice", async () => {
		state.prefs = {
			ui_preferences: {
				calendar_filters: {
					kinds: [],
					host_group_id: null,
					policy_id: null,
					status: null,
				},
			},
		};
		renderAt();
		const chip = await screen.findByRole("button", { name: /Patch runs/ });
		expect(chip).toHaveAttribute("aria-pressed", "false");
		expect(api.events).not.toHaveBeenCalled();
		await waitFor(() =>
			expect(screen.getByTestId("location").textContent).toContain("kinds="),
		);
	});

	it("opens event details and closes them on Escape and click-away", async () => {
		renderAt();
		fireEvent.click(await screen.findByText("Patch run on web"));
		const dialog = await screen.findByRole("dialog", {
			name: "Patch run on web",
		});
		expect(within(dialog).getByText("Failed")).toBeInTheDocument();
		expect(within(dialog).getByText("Weekly")).toBeInTheDocument();
		expect(within(dialog).getByText("web-2")).toBeInTheDocument();
		expect(
			within(dialog).getByRole("link", { name: "Open in PatchMon" }),
		).toHaveAttribute("href", "/patching/runs/1");
		fireEvent.keyDown(document, { key: "Escape" });
		await waitFor(() =>
			expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
		);

		fireEvent.click(screen.getByText("Patch run on web"));
		await screen.findByRole("dialog");
		fireEvent.mouseDown(document.body);
		await waitFor(() =>
			expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
		);
	});

	it("hides a kind, shows it as a chip and brings it back", async () => {
		renderAt();
		fireEvent.click(await screen.findByText("Patch run on web"));
		fireEvent.click(
			await screen.findByRole("button", { name: "Hide this kind" }),
		);
		await waitFor(() =>
			expect(screen.queryByText("Patch run on web")).not.toBeInTheDocument(),
		);
		expect(api.updatePrefs).toHaveBeenCalledWith({
			calendar_hidden: [
				{ type: "kind", value: "patch_run", label: "Patch runs" },
			],
		});
		const hidden = screen.getByRole("list", { name: "Hidden items" });
		expect(within(hidden).getByText("Patch runs")).toBeInTheDocument();

		fireEvent.click(screen.getByRole("switch", { name: "Show hidden" }));
		expect(await screen.findByText("Patch run on web")).toHaveClass(
			"pm-cal-hidden",
		);
		fireEvent.click(screen.getByRole("switch", { name: "Show hidden" }));

		fireEvent.click(
			screen.getByRole("button", { name: "Show Patch runs again" }),
		);
		expect(await screen.findByText("Patch run on web")).toBeInTheDocument();
		await waitFor(() =>
			expect(api.updatePrefs).toHaveBeenLastCalledWith({ calendar_hidden: [] }),
		);
	});

	it("refuses to hide more once the limit is reached", async () => {
		state.prefs = {
			ui_preferences: {
				calendar_hidden: Array.from({ length: 200 }, (_, i) => ({
					type: "uid",
					value: `other-${i}`,
					label: "",
				})),
			},
		};
		renderAt();
		fireEvent.click(await screen.findByText("Patch run on web"));
		fireEvent.click(
			await screen.findByRole("button", { name: "Hide this kind" }),
		);
		expect(
			await screen.findByText(/You can hide up to 200 items/),
		).toBeInTheDocument();
		expect(api.updatePrefs).not.toHaveBeenCalled();
	});

	it("filters out items already hidden in preferences", async () => {
		state.prefs = {
			ui_preferences: {
				calendar_hidden: [{ type: "policy", value: "p1", label: "Weekly" }],
			},
		};
		renderAt();
		const hidden = await screen.findByRole("list", { name: "Hidden items" });
		expect(within(hidden).getByText("Weekly")).toBeInTheDocument();
		expect(screen.queryByText("Patch run on web")).not.toBeInTheDocument();
	});

	it("says when the server truncated the list", async () => {
		state.response = { ...state.response, truncated: true };
		renderAt();
		expect(
			await screen.findByText(/Not every event in this period is shown/),
		).toBeInTheDocument();
	});

	it("opens on the events the tab hover prefetched", async () => {
		vi.useFakeTimers({ toFake: ["Date"] });
		vi.setSystemTime(new Date(2026, 10, 20, 9, 0));
		try {
			const client = newClient();
			client.setQueryData(["userPreferences"], state.prefs);
			registerPrefetchClient(client);
			prefetchRoute("/calendar");
			await waitFor(() => expect(api.events).toHaveBeenCalledTimes(1));
			renderAt("/calendar", client);
			expect(await screen.findByText("Patch run on web")).toBeInTheDocument();
			expect(api.events).toHaveBeenCalledTimes(1);
		} finally {
			registerPrefetchClient(null);
			vi.useRealTimers();
		}
	});

	it("switches view through the URL", async () => {
		renderAt();
		await screen.findByText("Patch run on web");
		fireEvent.click(screen.getByRole("button", { name: "Week" }));
		await waitFor(() =>
			expect(screen.getByTestId("calendar-view")).toHaveAttribute(
				"data-view",
				"timeGridWeek",
			),
		);
		expect(screen.getByTestId("location")).toHaveTextContent("view=week");
	});

	it("keeps a fixed calendar height below md instead of a zero flex basis", async () => {
		renderAt();
		await screen.findByText("Patch run on web");
		const classes = screen
			.getByTestId("calendar-view")
			.parentElement.className.split(/\s+/);
		expect(classes).toEqual(
			expect.arrayContaining(["flex-none", "h-[70vh]", "md:flex-1"]),
		);
		expect(classes).not.toContain("flex-1");
	});
	it("shows a busy calendar as retrying, then offers to try again", async () => {
		const busy = Object.assign(new Error("busy"), {
			response: {
				status: 429,
				data: { code: "calendar_busy" },
				headers: { "retry-after": "5" },
			},
		});
		api.events.mockImplementation(() => Promise.reject(busy));
		const client = new QueryClient({
			defaultOptions: {
				queries: { retry: shouldRetryQuery, retryDelay: () => 30 },
			},
		});
		renderAt("/calendar?date=2026-11-20", client);
		expect(
			await screen.findByText("Calendar is busy, retrying"),
		).toBeInTheDocument();
		expect(
			await screen.findByText(
				"The calendar is busy. Try again in a few seconds.",
			),
		).toBeInTheDocument();
		expect(
			screen.queryByText("Could not load calendar events"),
		).not.toBeInTheDocument();
		expect(api.events).toHaveBeenCalledTimes(4);
		api.events.mockImplementation(() => new Promise(() => {}));
		fireEvent.click(screen.getByRole("button", { name: "Try again" }));
		expect(
			await screen.findByText("Calendar is busy, retrying"),
		).toBeInTheDocument();
		expect(
			screen.queryByText("The calendar is busy. Try again in a few seconds."),
		).not.toBeInTheDocument();
	});
	it("shows the retrying state on Try again when older events are on screen", async () => {
		const busy = Object.assign(new Error("busy"), {
			response: {
				status: 429,
				data: { code: "calendar_busy" },
				headers: { "retry-after": "5" },
			},
		});
		const client = new QueryClient({
			defaultOptions: {
				queries: { retry: shouldRetryQuery, retryDelay: () => 30 },
			},
		});
		renderAt("/calendar", client);
		expect(await screen.findByText("Patch run on web")).toBeInTheDocument();
		api.events.mockImplementation(() => Promise.reject(busy));
		await act(() => client.invalidateQueries());
		expect(
			await screen.findByText(
				"The calendar is busy. Try again in a few seconds.",
			),
		).toBeInTheDocument();
		api.events.mockImplementation(() => new Promise(() => {}));
		fireEvent.click(screen.getByRole("button", { name: "Try again" }));
		expect(
			await screen.findByText("Calendar is busy, retrying"),
		).toBeInTheDocument();
	});
});

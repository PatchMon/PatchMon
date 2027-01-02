import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const auth = vi.hoisted(() => ({
	user: { id: "me", username: "me" },
	hasPermission: () => true,
}));
const toast = vi.hoisted(() => ({
	success: vi.fn(),
	error: vi.fn(),
	info: vi.fn(),
}));
const api = vi.hoisted(() => ({}));

vi.mock("../../contexts/AuthContext", () => ({ useAuth: () => auth }));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false, isDark: false }),
	useThemeOptional: () => null,
}));
vi.mock("../../contexts/ToastContext", () => ({ useToast: () => toast }));
vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));

const { ago, ALERTS } = vi.hoisted(() => {
	const ago = (ms) => new Date(Date.now() - ms).toISOString();
	const ALERTS = [
		{
			id: "a1",
			severity: "critical",
			type: "host_down",
			title: "Host web-01 is down",
			message: "The agent has not reported",
			metadata: { host_id: "h1", host_name: "web-01", notified: true },
			created_at: ago(3 * 3600_000),
			is_active: true,
			handling_state: "urgent",
			current_state: { action: "created", user: null },
		},
		{
			id: "a2",
			severity: "warning",
			type: "host_down",
			title: "Host db-01 is down",
			message: "",
			created_at: ago(40 * 60_000),
			is_active: true,
			handling_state: "in_hand",
			current_state: { action: "acknowledged", user: { id: "sam" } },
		},
	];
	return { ago, ALERTS };
});

vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	const ok = (data) => vi.fn(() => Promise.resolve({ data }));
	Object.assign(api, {
		getAlerts: vi.fn(() =>
			Promise.resolve({
				data: {
					data: ALERTS,
					pagination: { total: 2, pages: 1, page: 1, limit: 50 },
				},
			}),
		),
		getAlert: vi.fn((id) =>
			Promise.resolve({ data: { data: ALERTS.find((a) => a.id === id) } }),
		),
		getAlertTypes: ok({ data: ["host_down"] }),
		getAlertStats: ok({ data: {} }),
		getAlertConfigByType: ok({ data: { metadata: { threshold: 30 } } }),
		getAvailableActions: ok({
			data: [
				{ name: "acknowledged", display_name: "Acknowledge" },
				{ name: "done", display_name: "Done", is_state_action: true },
			],
		}),
		getAlertHistory: ok({
			data: [
				{
					id: "h2",
					action: "assigned",
					user_id: null,
					user: {},
					metadata: { assigned_to: "sam", system_action: true },
					created_at: ago(3 * 3600_000),
				},
			],
			total: 950,
		}),
		performAlertAction: vi.fn(),
		assignAlert: vi.fn(),
		unassignAlert: vi.fn(),
	});
	return {
		...actual,
		alertsAPI: api,
		dashboardAPI: {
			...actual.dashboardAPI,
			getHostDetail: ok({
				id: "h1",
				friendly_name: "web-01",
				api_id: "api-1",
				last_update: ago(60_000),
				stats: {},
			}),
			getWsStatusByApiId: ok({ data: { connected: true } }),
		},
		settingsAPI: { ...actual.settingsAPI, getPublic: ok({}) },
		adminUsersAPI: {
			listForAssignment: ok({
				data: [
					{ id: "me", username: "me" },
					{ id: "sam", username: "Sam" },
				],
			}),
			list: ok({ data: [] }),
		},
	};
});

import Reporting from "../../pages/Reporting";

const renderPage = (path = "/reporting?tab=alerts") =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter initialEntries={[path]}>
				<Reporting />
			</MemoryRouter>
		</QueryClientProvider>,
	);

beforeEach(() => {
	auth.hasPermission = () => true;
	toast.error.mockClear();
	api.performAlertAction.mockReset();
	api.assignAlert.mockReset();
});

describe("Alerts grouped by handling", () => {
	it("asks the server for handling order and shows a heading per group", async () => {
		renderPage();
		const table = await screen.findByRole("table");
		expect(api.getAlerts).toHaveBeenCalledWith(
			expect.objectContaining({ sortBy: "handling", sortOrder: "asc" }),
		);
		const headings = within(table)
			.getAllByRole("rowheader")
			.map((h) => h.textContent);
		expect(headings).toEqual([
			"Urgent: critical or error, not acknowledged",
			"In hand",
		]);
		expect(within(table).getByText("Open for 3 h")).toBeInTheDocument();
	});

	it("filters to urgent alerts from the Urgent view and keeps it in the URL", async () => {
		const user = userEvent.setup();
		renderPage();
		await screen.findByRole("table");
		await user.click(screen.getByRole("button", { name: "Urgent" }));
		await waitFor(() =>
			expect(api.getAlerts).toHaveBeenLastCalledWith(
				expect.objectContaining({ handling: "urgent" }),
			),
		);
	});
});

describe("Alert drawer", () => {
	it("opens from a deep link with history as sentences and metadata as rows", async () => {
		renderPage("/reporting?tab=alerts&alert=a1");
		const dialog = await screen.findByRole("dialog");
		expect(
			await within(dialog).findByRole("heading", {
				name: "Host web-01 is down",
			}),
		).toBeInTheDocument();
		expect(
			await within(dialog).findByText("Assigned to Sam by the system"),
		).toBeInTheDocument();
		expect(
			within(dialog).getByText("Showing the newest 1 of 950 entries."),
		).toBeInTheDocument();
		expect(
			within(dialog).getByText("Nobody has acknowledged it yet."),
		).toBeInTheDocument();
		expect(within(dialog).getByText("Notified")).toBeInTheDocument();
		expect(within(dialog).getByText("Yes")).toBeInTheDocument();
		expect(within(dialog).queryByText(/"notified"/)).toBeNull();
		expect(
			await within(dialog).findByText(/The agent is connected now\./),
		).toBeInTheDocument();
		expect(
			within(dialog).getByRole("link", { name: /View host/ }),
		).toHaveAttribute("href", "/hosts/h1");
	});
});

describe("Alert drawer history", () => {
	it("opens from a row and closes back to the list", async () => {
		const user = userEvent.setup();
		renderPage();
		const table = await screen.findByRole("table");
		await user.click(within(table).getByText("Host db-01 is down"));
		const dialog = await screen.findByRole("dialog");
		await user.click(within(dialog).getByRole("button", { name: "Close" }));
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
		expect(screen.getByRole("table")).toBeInTheDocument();
	});
});

describe("Optimistic alert actions", () => {
	it("acknowledges at once and rolls back with a sentence when the server refuses", async () => {
		let reject;
		api.performAlertAction.mockImplementation(
			() =>
				new Promise((_res, rej) => {
					reject = rej;
				}),
		);
		const user = userEvent.setup();
		renderPage("/reporting?tab=alerts&alert=a1");
		const dialog = await screen.findByRole("dialog");
		await user.click(
			await within(dialog).findByRole("button", { name: "Acknowledge" }),
		);
		expect(await within(dialog).findByText("Acknowledged")).toBeInTheDocument();
		expect(
			within(dialog).queryByText("Nobody has acknowledged it yet."),
		).toBeNull();

		reject({ response: { status: 403, data: { error: "Forbidden" } } });
		await waitFor(() =>
			expect(toast.error).toHaveBeenCalledWith(
				"Could not acknowledge the alert. Your role does not allow this.",
			),
		);
		expect(
			await within(dialog).findByText("Nobody has acknowledged it yet."),
		).toBeInTheDocument();
	});
});

describe("Assigning without permission to list users", () => {
	it("offers Assign to me instead of an empty select", async () => {
		auth.hasPermission = (p) => p !== "can_view_users";
		api.assignAlert.mockImplementation(() => new Promise(() => {}));
		const user = userEvent.setup();
		renderPage();
		const table = await screen.findByRole("table");
		expect(
			within(table).queryByRole("combobox", {
				name: "Assign alert Host web-01 is down",
			}),
		).toBeNull();
		await user.click(
			within(table).getByRole("button", {
				name: "Assign alert Host web-01 is down to me",
			}),
		);
		expect(api.assignAlert).toHaveBeenCalledWith("a1", "me");
		const row = within(table).getByText("Host web-01 is down").closest("tr");
		expect(within(row).getByText("You")).toBeInTheDocument();
	});
});

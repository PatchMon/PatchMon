import {
	hashKey,
	QueryClient,
	QueryClientProvider,
} from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ user: { id: "u1" } }),
}));

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false, isDark: false }),
	useThemeOptional: () => null,
}));

vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn(), info: vi.fn() }),
}));

vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => vi.fn(),
}));

vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	const ok = (data) => vi.fn(() => Promise.resolve({ data }));
	return {
		...actual,
		alertsAPI: {
			getAlerts: ok({
				data: [
					{
						id: "a1",
						severity: "warning",
						type: "host_down",
						title: "Host web-01 is down",
						message: "The agent has not reported for 10 minutes",
						created_at: new Date().toISOString(),
					},
				],
				pagination: { total: 1, pages: 1, page: 1, limit: 50 },
			}),
			getAlertTypes: ok({ data: ["host_down"] }),
			getAlertStats: vi.fn((params) =>
				Promise.resolve({
					data: { data: { warning: params?.host_id === "h1" ? 2 : 40 } },
				}),
			),
			getAvailableActions: ok({
				data: [
					{ name: "acknowledged", display_name: "Acknowledge" },
					{ name: "assigned", display_name: "Assigned" },
					{ name: "unassigned", display_name: "Unassigned" },
					{ name: "done", display_name: "Done", is_state_action: true },
				],
			}),
			getAlertHistory: ok({ data: [] }),
		},
		dashboardAPI: {
			...actual.dashboardAPI,
			getHostOptions: ok([{ id: "h1", friendly_name: "web-01" }]),
		},
		adminUsersAPI: {
			listForAssignment: ok({ data: [{ id: "u1", username: "admin" }] }),
		},
	};
});

import {
	SeverityBadge,
	TypeBadge,
} from "../../components/alerting/alertBadges";
import Reporting from "../../pages/Reporting";
import { alertsAPI } from "../../utils/api";
import {
	prefetchRoute,
	registerPrefetchClient,
} from "../../utils/routePrefetch";

const Address = () => <span data-testid="address">{useLocation().search}</span>;

const renderPage = (entry = "/reporting?tab=alerts") =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter initialEntries={[entry]}>
				<Reporting />
				<Address />
			</MemoryRouter>
		</QueryClientProvider>,
	);

describe("Alerts table layout", () => {
	it("renders a mobile card list beside a desktop-only table", async () => {
		renderPage();
		const card = await screen.findByTestId("alert-card");
		expect(card.closest(".md\\:hidden")).not.toBeNull();
		expect(within(card).getByText("Host web-01 is down")).toBeInTheDocument();
		expect(
			within(card).getByRole("combobox", {
				name: "Assign alert Host web-01 is down",
			}),
		).toBeInTheDocument();
		const selectAll = screen.getAllByRole("button", {
			name: "Select all alerts",
		});
		expect(selectAll.some((b) => b.className.includes("md:hidden"))).toBe(true);
		const table = screen.getByRole("table");
		expect(table.closest(".hidden.md\\:block")).not.toBeNull();
	});

	it("folds the message under the title instead of a separate column", async () => {
		renderPage();
		const table = await screen.findByRole("table");
		const headers = within(table)
			.getAllByRole("columnheader")
			.map((th) => th.textContent.trim());
		expect(headers).toContain("Alert");
		expect(headers).not.toContain("Message");
		expect(headers).not.toContain("Title");
		for (const th of within(table).getAllByRole("columnheader")) {
			expect(th.className).toContain("whitespace-nowrap");
		}
	});

	it("opens the action menu from a card and closes it on Escape", async () => {
		const user = userEvent.setup();
		renderPage();
		const card = await screen.findByTestId("alert-card");
		const trigger = within(card).getByRole("button", {
			name: "Actions for alert Host web-01 is down",
		});
		await user.click(trigger);
		expect(await screen.findByText("Acknowledge")).toBeInTheDocument();
		const menu = document.querySelector('[data-menu-id="a1"]');
		expect(
			within(menu)
				.getAllByRole("button")
				.map((b) => b.textContent.trim()),
		).toEqual(["Assign to me", "Acknowledge", "Done"]);
		for (const label of ["Workflow", "Resolve"]) {
			expect(screen.getByText(label).className).not.toMatch(
				/uppercase|tracking-wider/,
			);
		}
		await user.keyboard("{Escape}");
		await waitFor(() => expect(screen.queryByText("Acknowledge")).toBeNull());
		expect(trigger).toHaveFocus();
	});
});

describe("Alerts page prefetch", () => {
	it.each([
		"/reporting",
		"/reporting?tab=alerts",
		"/reporting?tab=alerts&view=urgent&severity=critical&assignment=unassigned",
		"/reporting?tab=alerts&host=h1",
	])("warms the query the page then reads for %s", async (url) => {
		const client = new QueryClient({
			defaultOptions: { queries: { retry: false } },
		});
		const spy = vi.spyOn(client, "prefetchQuery");
		registerPrefetchClient(client);
		prefetchRoute(url);
		const warmed = spy.mock.calls
			.map(([options]) => options.queryKey)
			.filter((key) => key[0] === "alerts" || key[0] === "alert-stats");
		expect(warmed).toHaveLength(2);

		render(
			<QueryClientProvider client={client}>
				<MemoryRouter initialEntries={[url]}>
					<Reporting />
				</MemoryRouter>
			</QueryClientProvider>,
		);
		await screen.findByRole("table");
		const used = client
			.getQueryCache()
			.findAll({
				predicate: (q) =>
					(q.queryKey[0] === "alerts" && q.queryKey[1] === "page") ||
					q.queryKey[0] === "alert-stats",
			})
			.map((q) => q.queryHash);
		expect(used.sort()).toEqual(warmed.map(hashKey).sort());
	});

	it("leaves the other Reporting tabs alone", () => {
		const client = new QueryClient();
		const spy = vi.spyOn(client, "prefetchQuery");
		registerPrefetchClient(client);
		prefetchRoute("/reporting?tab=log");
		expect(spy).not.toHaveBeenCalled();
	});
});

describe("Host filter from the address", () => {
	const lastRequest = () => alertsAPI.getAlerts.mock.calls.at(-1)[0];

	it("shows the alerts of that host until the filter is removed, and keeps the other filters", async () => {
		const user = userEvent.setup();
		renderPage("/reporting?tab=alerts&host=h1");
		const chip = await screen.findByRole("button", {
			name: "Remove the host filter: web-01",
		});
		expect(lastRequest()).toMatchObject({ host_id: "h1" });
		const total = screen.getByRole("button", { name: /Total Active/ });
		await waitFor(() => expect(total).toHaveTextContent("2"));
		await user.selectOptions(
			screen.getByDisplayValue("All Severities"),
			"warning",
		);
		await waitFor(() =>
			expect(lastRequest()).toMatchObject({
				host_id: "h1",
				severity: "warning",
			}),
		);
		await user.click(chip);
		await waitFor(() => expect(lastRequest()).not.toHaveProperty("host_id"));
		expect(lastRequest()).toMatchObject({ severity: "warning" });
		await waitFor(() =>
			expect(
				screen.getByRole("button", { name: /Total Active/ }),
			).toHaveTextContent("40"),
		);
		expect(screen.getByTestId("address")).toHaveTextContent(/^\?tab=alerts$/);
		expect(screen.getByPlaceholderText("Search alerts...")).toHaveFocus();
		expect(screen.queryByText(/^Host:/)).toBeNull();
	});

	it("counts all hosts on the other tabs, where the filter is not shown", async () => {
		const user = userEvent.setup();
		renderPage("/reporting?tab=alerts&host=h1");
		const total = await screen.findByRole("button", { name: /Total Active/ });
		await waitFor(() => expect(total).toHaveTextContent("2"));
		await user.click(screen.getByRole("button", { name: "Alert Lifecycle" }));
		await waitFor(() => expect(total).toHaveTextContent("40"));
		await user.click(total);
		await waitFor(() =>
			expect(screen.getByTestId("address")).toHaveTextContent(/^\?tab=alerts$/),
		);
		await waitFor(() => expect(lastRequest()).not.toHaveProperty("host_id"));
		expect(lastRequest()).toMatchObject({ status: "open" });
		expect(total).toHaveTextContent("40");
	});

	it("has no host filter without a host in the address", async () => {
		renderPage();
		await screen.findByRole("table");
		expect(lastRequest()).not.toHaveProperty("host_id");
		expect(screen.queryByText(/^Host:/)).toBeNull();
	});
});

describe("Alert rows from the keyboard", () => {
	it.each([
		["Enter", "{Enter}"],
		["Space", " "],
	])("open the alert with %s on its title", async (_name, key) => {
		const user = userEvent.setup();
		renderPage();
		const table = await screen.findByRole("table");
		const title = within(table).getByRole("button", {
			name: "Host web-01 is down",
		});
		expect(title.className).toContain("focus-visible:ring-2");
		title.focus();
		await user.keyboard(key);
		const dialog = await screen.findByRole("dialog");
		await user.click(within(dialog).getByRole("button", { name: "Close" }));
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
		expect(title).toHaveFocus();
	});

	it("keeps the row checkbox and menu from opening the alert", async () => {
		const user = userEvent.setup();
		renderPage();
		const table = await screen.findByRole("table");
		await user.click(
			within(table).getByRole("button", {
				name: "Select alert Host web-01 is down",
			}),
		);
		await user.click(
			within(table).getByRole("button", {
				name: "Actions for alert Host web-01 is down",
			}),
		);
		expect(screen.queryByRole("dialog")).toBeNull();
	});
});

describe("Alert bulk bar", () => {
	it("offers only actions that change the alert", async () => {
		const user = userEvent.setup();
		renderPage();
		const table = await screen.findByRole("table");
		await user.click(
			within(table).getByRole("button", {
				name: "Select alert Host web-01 is down",
			}),
		);
		expect(
			await screen.findByRole("button", { name: "Acknowledge" }),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Assigned" })).toBeNull();
		expect(screen.queryByRole("button", { name: "Unassigned" })).toBeNull();
	});
});

describe("Alert badges", () => {
	it("colours critical severity from the danger tokens, in sentence case", () => {
		render(<SeverityBadge severity="critical" />);
		const badge = screen.getByText("Critical");
		expect(badge.className).toContain("bg-danger-100");
		expect(badge.className).not.toMatch(/\bred-/);
	});

	it("writes every severity in sentence case", () => {
		render(
			<>
				<SeverityBadge severity="warning" />
				<SeverityBadge severity="informational" />
			</>,
		);
		expect(screen.getByText("Warning")).toBeInTheDocument();
		expect(screen.getByText("Informational")).toBeInTheDocument();
	});

	it.each(["host_down", "server_update", "agent_update", "host_reenrolled"])(
		"leaves the %s type badge neutral so severity carries the colour",
		(type) => {
			const { container } = render(<TypeBadge type={type} />);
			const badge = container.firstChild;
			expect(badge).toHaveClass("badge-secondary");
			expect(badge.className).not.toMatch(/danger|purple|indigo|amber|red-/);
		},
	);
});

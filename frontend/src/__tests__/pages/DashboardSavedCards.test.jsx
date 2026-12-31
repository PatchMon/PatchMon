import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { beforeEach, expect, it, vi } from "vitest";
import Dashboard from "../../pages/Dashboard";
import { dashboardAPI, dashboardPreferencesAPI } from "../../utils/api";

vi.mock("canvas-confetti", () => ({ default: vi.fn() }));
vi.mock("react-chartjs-2", () => ({
	Bar: () => null,
	Doughnut: () => null,
	Line: () => null,
	Pie: () => null,
}));
vi.mock("../../components/AddHostWizard", () => ({ default: () => null }));
vi.mock("../../components/dashboard/NeedsAttention", () => ({
	default: () => null,
}));
vi.mock("../../components/dashboard/FavouriteHosts", () => ({
	default: () => <p>Favourite hosts card</p>,
}));
vi.mock("../../components/dashboard/InventoryCard", () => ({
	default: () => <p>Inventory card</p>,
}));
vi.mock("../../components/dashboard/ServerStatusCard", () => ({
	default: () => <p>Server status card</p>,
}));
const favourites = vi.hoisted(() => ({ ids: [] }));
vi.mock("../../components/hosts/useFavouriteHosts", () => ({
	FAVOURITE_HOSTS_KEY: ["hosts", "favourites"],
	useFavouriteHosts: () => ({ favourites: favourites.ids, loaded: true }),
}));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		permissions: { can_view_hosts: true, can_view_reports: true },
		canManageHosts: () => false,
		canManagePolicies: () => false,
	}),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isDark: false, isGlass: false }),
	useThemeOptional: () => null,
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));

const response = (data) => Promise.resolve({ data });

beforeEach(() => {
	favourites.ids = [];
	vi.spyOn(dashboardAPI, "getHostCounts")
		.mockImplementation(() =>
			response({ total: 7, up: 4, stale: 2, down: 1, inactive: 0 }),
		)
		.mockClear();
});

it("ignores a saved Compliance Trend card and drops it on the next save", async () => {
	vi.spyOn(dashboardAPI, "getStats").mockImplementation(() =>
		response({
			cards: { totalHosts: 7, totalRepos: 3 },
			charts: { updateStatusDistribution: [], packageUpdateDistribution: [] },
		}),
	);
	vi.spyOn(dashboardAPI, "getRecentCollection").mockImplementation(() =>
		response([]),
	);
	vi.spyOn(dashboardPreferencesAPI, "getDefaults").mockImplementation(() =>
		response([
			{ cardId: "totalHosts", enabled: true, order: 0, col_span: 1 },
			{ cardId: "totalRepos", enabled: false, order: 1, col_span: 1 },
		]),
	);
	vi.spyOn(dashboardPreferencesAPI, "getLayout").mockImplementation(() =>
		response({ stats_columns: 6, charts_columns: 4 }),
	);
	vi.spyOn(dashboardPreferencesAPI, "get").mockImplementation(() =>
		response([
			{ card_id: "complianceTrendLine", enabled: true, order: 0, col_span: 3 },
			{ card_id: "totalHosts", enabled: true, order: 1, col_span: 1 },
			{ card_id: "totalRepos", enabled: true, order: 2, col_span: 1 },
		]),
	);
	const update = vi
		.spyOn(dashboardPreferencesAPI, "update")
		.mockImplementation((preferences) =>
			response({
				preferences: preferences.map(({ cardId, ...rest }) => ({
					card_id: cardId,
					...rest,
				})),
			}),
		);

	const { container } = render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<Dashboard />
			</MemoryRouter>
		</QueryClientProvider>,
	);

	await screen.findByText("Repositories");
	expect(screen.getByText("Total Hosts")).toBeInTheDocument();
	expect(screen.queryByText("Compliance Trend")).toBeNull();
	const grids = container.querySelectorAll(".motion-stagger");
	expect(grids).toHaveLength(1);
	expect(grids[0].children).toHaveLength(2);
	for (const cell of grids[0].children) {
		expect(cell).not.toBeEmptyDOMElement();
	}

	fireEvent.click(screen.getByRole("button", { name: "Edit dashboard" }));
	expect(screen.getAllByRole("button", { name: "Hide card" })).toHaveLength(2);
	expect(screen.queryByRole("button", { name: "Show card" })).toBeNull();
	fireEvent.click(screen.getByRole("button", { name: "Save order" }));
	await waitFor(() => expect(update).toHaveBeenCalledTimes(1));
	expect(update.mock.calls[0][0].map((c) => c.cardId)).toEqual([
		"totalHosts",
		"totalRepos",
	]);
	await waitFor(() =>
		expect(screen.queryByRole("button", { name: "Save order" })).toBeNull(),
	);
	expect(screen.getByText("Total Hosts")).toBeInTheDocument();
});

it("keeps groups of one card type apart when other cards stand between them", async () => {
	vi.spyOn(dashboardAPI, "getStats").mockImplementation(() =>
		response({
			cards: { totalHosts: 7, totalRepos: 3 },
			charts: { updateStatusDistribution: [], packageUpdateDistribution: [] },
		}),
	);
	vi.spyOn(dashboardAPI, "getRecentCollection").mockImplementation(() =>
		response([]),
	);
	const cards = ["totalHosts", "recentCollection", "totalRepos"];
	vi.spyOn(dashboardPreferencesAPI, "getDefaults").mockImplementation(() =>
		response(
			cards.map((cardId, order) => ({
				cardId,
				enabled: true,
				order,
				col_span: 1,
			})),
		),
	);
	vi.spyOn(dashboardPreferencesAPI, "getLayout").mockImplementation(() =>
		response({ stats_columns: 6, charts_columns: 4 }),
	);
	vi.spyOn(dashboardPreferencesAPI, "get").mockImplementation(() =>
		response(
			cards.map((card_id, order) => ({
				card_id,
				enabled: true,
				order,
				col_span: 1,
			})),
		),
	);
	const error = vi.spyOn(console, "error").mockImplementation(() => {});
	const { container } = render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<Dashboard />
			</MemoryRouter>
		</QueryClientProvider>,
	);
	await screen.findByText("Repositories");
	expect(container.querySelectorAll(".motion-stagger")).toHaveLength(3);
	fireEvent.click(screen.getByRole("button", { name: "Edit dashboard" }));
	expect(screen.getAllByRole("button", { name: "Hide card" })).toHaveLength(3);
	expect(
		error.mock.calls.filter(([text]) => String(text).includes("same key")),
	).toEqual([]);
	error.mockRestore();
});

it.each([
	["saved cards", "get"],
	["default cards", "getDefaults"],
	["layout", "getLayout"],
])(
	"does not edit while the %s are not there, asked for or failed",
	async (_, call) => {
		vi.spyOn(dashboardAPI, "getStats").mockImplementation(() =>
			response({
				cards: { totalHosts: 7, totalRepos: 3 },
				charts: { updateStatusDistribution: [], packageUpdateDistribution: [] },
			}),
		);
		vi.spyOn(dashboardAPI, "getRecentCollection").mockImplementation(() =>
			response([]),
		);
		const card = { enabled: true, order: 0, col_span: 1 };
		vi.spyOn(dashboardPreferencesAPI, "getDefaults").mockImplementation(() =>
			response([{ cardId: "totalHosts", ...card }]),
		);
		vi.spyOn(dashboardPreferencesAPI, "getLayout").mockImplementation(() =>
			response({ stats_columns: 3, charts_columns: 2 }),
		);
		vi.spyOn(dashboardPreferencesAPI, "get").mockImplementation(() =>
			response([{ card_id: "totalHosts", ...card }]),
		);
		let fail;
		dashboardPreferencesAPI[call].mockImplementationOnce(
			() =>
				new Promise((_resolve, reject) => {
					fail = reject;
				}),
		);
		render(
			<QueryClientProvider
				client={
					new QueryClient({ defaultOptions: { queries: { retry: false } } })
				}
			>
				<MemoryRouter>
					<Dashboard />
				</MemoryRouter>
			</QueryClientProvider>,
		);
		const edit = await screen.findByRole("button", { name: "Edit dashboard" });
		const stays = () => {
			expect(edit).toBeDisabled();
			fireEvent(window, new Event("openDashboardSettings"));
			expect(screen.queryByRole("button", { name: "Save order" })).toBeNull();
		};
		stays();
		fail(new Error("down"));
		const again = await screen.findByRole("button", { name: "Try again" });
		stays();
		fireEvent.click(again);
		await waitFor(() => expect(edit).toBeEnabled());
		fireEvent.click(edit);
		expect(screen.getByRole("button", { name: "Save order" })).toBeEnabled();
	},
);

const NEW_DEFAULTS = [
	["favouriteHosts", true],
	["totalHosts", true],
	["hostsNotReporting", true],
	["hostsNeedingUpdates", true],
	["securityUpdates", true],
	["hostsNeedingReboot", true],
	["complianceStats", false],
	["inventory", true],
	["serverStatus", true],
	["totalRepos", false],
].map(([cardId, enabled], order) => ({ cardId, enabled, order, col_span: 1 }));

const row = (card_id, order, enabled = true) => ({
	card_id,
	enabled,
	order,
	col_span: 1,
});

const Where = () => {
	const { pathname, search } = useLocation();
	return <output>{pathname + search}</output>;
};

const openDashboard = (saved) => {
	vi.spyOn(dashboardAPI, "getStats").mockImplementation(() =>
		response({
			cards: {
				totalHosts: 7,
				totalRepos: 3,
				hostsNeedingUpdates: 2,
				securityUpdates: 1,
				hostsNeedingReboot: 0,
			},
			charts: { updateStatusDistribution: [], packageUpdateDistribution: [] },
		}),
	);
	vi.spyOn(dashboardAPI, "getRecentCollection").mockImplementation(() =>
		response([]),
	);
	vi.spyOn(dashboardPreferencesAPI, "getDefaults").mockImplementation(() =>
		response(NEW_DEFAULTS),
	);
	vi.spyOn(dashboardPreferencesAPI, "getLayout").mockImplementation(() =>
		response({ stats_columns: 6, charts_columns: 4 }),
	);
	vi.spyOn(dashboardPreferencesAPI, "get").mockImplementation(() =>
		response(saved),
	);
	const update = vi
		.spyOn(dashboardPreferencesAPI, "update")
		.mockImplementation((preferences) => response({ preferences }));
	update.mockClear();
	const view = render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<Dashboard />
				<Where />
			</MemoryRouter>
		</QueryClientProvider>,
	);
	return { ...view, update };
};

const SAVED = [row("totalRepos", 0), row("totalHosts", 1)];

it("shows the new default to a user whose saved list is empty", async () => {
	const { container } = openDashboard([]);
	await screen.findByText("Favourite hosts card");
	const groups = [...container.querySelectorAll(".motion-stagger")];
	expect(groups).toHaveLength(3);
	expect(groups[0]).toHaveTextContent("Favourite hosts card");
	expect(groups[1].children).toHaveLength(5);
	expect(groups[2]).toHaveTextContent("Inventory cardServer status card");
	const pill = screen.getByRole("button", { name: /Not Reporting/ });
	await waitFor(() => expect(pill).toHaveTextContent("3"));
	expect(pill.innerHTML).toContain("text-danger-600");
	fireEvent.click(pill);
	expect(screen.getByRole("status")).toHaveTextContent(
		"/hosts?filter=inactive",
	);
});

it("leaves a saved layout alone and does not ask for the host counts", async () => {
	const { container } = openDashboard(SAVED);
	await screen.findByText("Repositories");
	const pills = [...container.querySelectorAll(".motion-stagger > div")];
	expect(pills.map((p) => p.textContent).slice(0, 2)).toEqual([
		expect.stringContaining("Repositories"),
		expect.stringContaining("Total Hosts"),
	]);
	expect(screen.queryByText("Favourite hosts card")).toBeNull();
	expect(screen.queryByText("Inventory card")).toBeNull();
	expect(screen.queryByText("Server status card")).toBeNull();
	expect(screen.queryByText("Not Reporting")).toBeNull();
	expect(screen.queryByText("Needs Updating")).toBeNull();
	expect(screen.queryByText("Security Updates")).toBeNull();
	expect(dashboardAPI.getHostCounts).not.toHaveBeenCalled();
});

it("puts the favourites card first in a saved layout once there is a favourite", async () => {
	favourites.ids = ["h1"];
	const { container } = openDashboard(SAVED);
	await screen.findByText("Favourite hosts card");
	expect(container.querySelector(".motion-stagger")).toHaveTextContent(
		"Favourite hosts card",
	);
});

it("offers the new cards in edit mode and saves them, without fixing unset favourites off", async () => {
	const { update } = openDashboard(SAVED);
	await screen.findByText("Repositories");
	fireEvent.click(screen.getByRole("button", { name: "Edit dashboard" }));
	const inventory = screen.getByText("Inventory card").closest(".min-h-0");
	fireEvent.click(within(inventory).getByRole("button", { name: "Show card" }));
	fireEvent.click(screen.getByRole("button", { name: "Save order" }));
	await waitFor(() => expect(update).toHaveBeenCalledTimes(1));
	const saved = update.mock.calls[0][0];
	expect(saved.find((c) => c.cardId === "inventory").enabled).toBe(true);
	expect(saved.find((c) => c.cardId === "serverStatus").enabled).toBe(false);
	expect(saved.some((c) => c.cardId === "favouriteHosts")).toBe(false);
	expect(await screen.findByText("Inventory card")).toBeInTheDocument();
});

it("resets a saved layout to the new default", async () => {
	const { update } = openDashboard(SAVED);
	await screen.findByText("Repositories");
	fireEvent.click(screen.getByRole("button", { name: "Edit dashboard" }));
	fireEvent.click(screen.getByRole("button", { name: "Reset to Defaults" }));
	fireEvent.click(screen.getByRole("button", { name: "Save order" }));
	await waitFor(() => expect(update).toHaveBeenCalledTimes(1));
	expect(update.mock.calls[0][0]).toEqual(NEW_DEFAULTS);
});

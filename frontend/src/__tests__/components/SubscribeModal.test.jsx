import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import SubscribeModal from "../../components/calendar/SubscribeModal";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";

const state = vi.hoisted(() => ({
	settings: {
		calendar_feeds_enabled: true,
		calendar_feed_max_detail: "minimal",
	},
	manageUsers: false,
	feeds: [],
}));

const api = vi.hoisted(() => ({
	createFeed: vi.fn(),
	regenerateFeed: vi.fn(),
	deleteFeed: vi.fn(),
	updateFeed: vi.fn(),
	feeds: vi.fn(),
	allFeeds: vi.fn(),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ canManageUsers: () => state.manageUsers }),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: state.settings }),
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
			feeds: () => api.feeds(),
			allFeeds: () => api.allFeeds(),
			createFeed: (body) => api.createFeed(body),
			updateFeed: (id, body) => api.updateFeed(id, body),
			regenerateFeed: (id) => api.regenerateFeed(id),
			deleteFeed: (id) => api.deleteFeed(id),
		},
	};
});

const FEED = {
	id: "f1",
	name: "Production windows",
	filter: { kinds: ["policy_window"] },
	detail_level: "minimal",
	created_at: "2026-11-01T10:00:00Z",
	last_fetched_at: null,
	fetch_count: 0,
	last_user_agent: "",
};

const defaults = {
	kinds: ["patch_run"],
	hostGroupIds: ["g1"],
	policyIds: [],
	hidden: [{ type: "kind", value: "reboot", label: "Reboots" }],
};

const renderModal = () =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<ToastProvider>
					<ConfirmProvider>
						<SubscribeModal
							open
							onClose={() => {}}
							formDefaults={defaults}
							kindsAvailable={["patch_run", "reboot", "policy_window"]}
							hostGroups={[{ value: "g1", label: "Production" }]}
							policies={[]}
						/>
					</ConfirmProvider>
				</ToastProvider>
			</MemoryRouter>
		</QueryClientProvider>,
	);

describe("Subscribe modal", () => {
	beforeEach(() => {
		state.settings = {
			calendar_feeds_enabled: true,
			calendar_feed_max_detail: "minimal",
		};
		state.manageUsers = false;
		state.feeds = [FEED];
		for (const fn of Object.values(api)) fn.mockReset();
		api.feeds.mockImplementation(() => Promise.resolve(state.feeds));
		api.allFeeds.mockResolvedValue([
			{ ...FEED, id: "f9", name: "Someone else's", username: "alice" },
		]);
		api.deleteFeed.mockResolvedValue({});
	});

	it("lists my feeds", async () => {
		renderModal();
		const list = await screen.findByRole("list", { name: "My feeds" });
		expect(within(list).getByText("Production windows")).toBeInTheDocument();
		expect(within(list).getByText("Never")).toBeInTheDocument();
	});

	it("creates a feed from the page filters and shows its URL once", async () => {
		api.createFeed.mockImplementation((body) => {
			state.feeds = [FEED, { ...FEED, id: "f2", name: body.name }];
			return Promise.resolve({
				feed: { id: "f2", name: body.name },
				path: "/api/v1/calendar/feeds/f2/secret.ics",
			});
		});
		renderModal();
		fireEvent.click(await screen.findByRole("button", { name: /New feed/ }));
		fireEvent.change(screen.getByLabelText(/Name/), {
			target: { value: "My approvals" },
		});
		expect(screen.getByRole("button", { name: /Patch runs/ })).toHaveAttribute(
			"aria-pressed",
			"true",
		);
		expect(screen.getByRole("button", { name: /Production/ })).toHaveAttribute(
			"aria-pressed",
			"true",
		);
		const leftOut = screen.getByRole("list", { name: "Left out of this feed" });
		expect(within(leftOut).getByText("Reboots")).toBeInTheDocument();
		fireEvent.click(screen.getByRole("button", { name: "Create feed" }));

		const url = await screen.findByLabelText("Feed URL");
		expect(url).toHaveValue(
			`${window.location.origin}/api/v1/calendar/feeds/f2/secret.ics`,
		);
		expect(api.createFeed).toHaveBeenCalledWith({
			name: "My approvals",
			detail_level: "minimal",
			filter: {
				kinds: ["patch_run"],
				host_group_ids: ["g1"],
				policy_ids: [],
				hidden: [{ type: "kind", value: "reboot" }],
			},
		});
		expect(screen.getByText(/Google Calendar/)).toBeInTheDocument();
		expect(screen.getByText(/Subscribe from web/)).toBeInTheDocument();
		expect(screen.getByText(/Apple Calendar/)).toBeInTheDocument();

		fireEvent.click(screen.getByRole("button", { name: "Done" }));
		expect(await screen.findByText("My approvals")).toBeInTheDocument();
		expect(screen.queryByLabelText("Feed URL")).not.toBeInTheDocument();
		expect(document.body.textContent).not.toContain("secret.ics");
	});

	it("disables Full when the administrator allows Minimal only", async () => {
		renderModal();
		fireEvent.click(await screen.findByRole("button", { name: /New feed/ }));
		expect(screen.getByRole("button", { name: /^Full/ })).toBeDisabled();
		expect(
			screen.getByText(/Your administrator allows Minimal feeds only/),
		).toBeInTheDocument();
	});

	it("offers Full when the administrator allows it", async () => {
		state.settings = { ...state.settings, calendar_feed_max_detail: "full" };
		renderModal();
		fireEvent.click(await screen.findByRole("button", { name: /New feed/ }));
		const full = screen.getByRole("button", { name: /^Full/ });
		expect(full).toBeEnabled();
		fireEvent.click(full);
		expect(full).toHaveAttribute("aria-pressed", "true");
	});

	it("shows the admin notice instead of the create form when feeds are off", async () => {
		state.settings = { ...state.settings, calendar_feeds_enabled: false };
		renderModal();
		expect(
			await screen.findByText(/turned off by your administrator/),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: /New feed/ }),
		).not.toBeInTheDocument();
	});

	it("confirms in-app before regenerating, then shows the new URL", async () => {
		api.regenerateFeed.mockResolvedValue({
			path: "/api/v1/calendar/feeds/f1/new.ics",
		});
		renderModal();
		fireEvent.click(
			await screen.findByRole("button", {
				name: "Regenerate URL for Production windows",
			}),
		);
		const dialog = await screen.findByRole("dialog", {
			name: "Regenerate feed URL",
		});
		expect(
			within(dialog).getByText(/old URL stops working/),
		).toBeInTheDocument();
		expect(api.regenerateFeed).not.toHaveBeenCalled();
		fireEvent.click(
			within(dialog).getByRole("button", { name: "Regenerate URL" }),
		);
		expect(await screen.findByLabelText("Feed URL")).toHaveValue(
			`${window.location.origin}/api/v1/calendar/feeds/f1/new.ics`,
		);
		expect(api.regenerateFeed).toHaveBeenCalledWith("f1");
	});

	it("removes a deleted feed straight away", async () => {
		api.deleteFeed.mockImplementation(() => new Promise(() => {}));
		renderModal();
		fireEvent.click(
			await screen.findByRole("button", { name: "Delete Production windows" }),
		);
		const dialog = await screen.findByRole("dialog", { name: "Delete feed" });
		fireEvent.click(
			within(dialog).getByRole("button", { name: "Delete feed" }),
		);
		await waitFor(() =>
			expect(screen.queryByText("Production windows")).not.toBeInTheDocument(),
		);
		expect(api.deleteFeed).toHaveBeenCalledWith("f1");
	});

	it("gives user managers an All feeds view with owners", async () => {
		state.manageUsers = true;
		renderModal();
		fireEvent.click(await screen.findByRole("button", { name: "All feeds" }));
		const list = await screen.findByRole("list", { name: "All feeds" });
		expect(within(list).getByText("alice")).toBeInTheDocument();
		expect(
			within(list).getByRole("button", { name: "Delete Someone else's" }),
		).toBeInTheDocument();
	});
});

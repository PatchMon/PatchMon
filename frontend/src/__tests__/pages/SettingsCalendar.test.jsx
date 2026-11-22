import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";
import SettingsCalendar, {
	calendarSettingsFrom,
} from "../../pages/settings/SettingsCalendar";

const state = vi.hoisted(() => ({
	settings: {},
	perms: { settings: true, users: false },
	feeds: [],
}));
const api = vi.hoisted(() => ({ update: vi.fn() }));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		canManageSettings: () => state.perms.settings,
		canManageUsers: () => state.perms.users,
	}),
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
			allFeeds: () => Promise.resolve(state.feeds),
		},
	};
});

vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		settingsAPI: {
			...actual.settingsAPI,
			get: () => Promise.resolve({ data: state.settings }),
			update: (patch) => api.update(patch),
		},
	};
});

const renderPage = () =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<ToastProvider>
					<ConfirmProvider>
						<SettingsCalendar />
					</ConfirmProvider>
				</ToastProvider>
			</MemoryRouter>
		</QueryClientProvider>,
	);

describe("Calendar feed settings", () => {
	beforeEach(() => {
		state.perms = { settings: true, users: false };
		state.feeds = [];
		state.settings = {
			calendar_feeds_enabled: true,
			calendar_feed_max_detail: "minimal",
		};
		api.update.mockReset();
		api.update.mockImplementation((patch) => {
			state.settings = { ...state.settings, ...patch };
			return Promise.resolve({ data: state.settings });
		});
	});

	it("defaults to on and Minimal when the server sends nothing", () => {
		expect(calendarSettingsFrom({})).toEqual({
			enabled: true,
			maxDetail: "minimal",
		});
		expect(calendarSettingsFrom(undefined)).toEqual({
			enabled: true,
			maxDetail: "minimal",
		});
	});

	it("explains that a subscription copies data to the provider", async () => {
		renderPage();
		expect(
			await screen.findByText(
				/copies PatchMon data onto the calendar provider/,
			),
		).toBeInTheDocument();
	});

	it("turns subscriptions off", async () => {
		renderPage();
		const toggle = await screen.findByRole("switch", {
			name: "Allow calendar subscriptions",
		});
		expect(toggle).toHaveAttribute("aria-checked", "true");
		fireEvent.click(toggle);
		await waitFor(() =>
			expect(api.update).toHaveBeenCalledWith({
				calendar_feeds_enabled: false,
			}),
		);
		await waitFor(() =>
			expect(toggle).toHaveAttribute("aria-checked", "false"),
		);
		expect(screen.getByRole("button", { name: /^Full/ })).toBeDisabled();
	});

	it("raises the highest detail level to Full", async () => {
		renderPage();
		const full = await screen.findByRole("button", { name: /^Full/ });
		expect(screen.getByRole("button", { name: /^Minimal/ })).toHaveAttribute(
			"aria-pressed",
			"true",
		);
		fireEvent.click(full);
		await waitFor(() =>
			expect(api.update).toHaveBeenCalledWith({
				calendar_feed_max_detail: "full",
			}),
		);
		await waitFor(() => expect(full).toHaveAttribute("aria-pressed", "true"));
	});

	it("restores the previous value when saving fails", async () => {
		api.update.mockRejectedValue(new Error("nope"));
		renderPage();
		const toggle = await screen.findByRole("switch", {
			name: "Allow calendar subscriptions",
		});
		fireEvent.click(toggle);
		await waitFor(() => expect(toggle).toHaveAttribute("aria-checked", "true"));
		expect(
			await screen.findByText("Failed to save calendar settings"),
		).toBeInTheDocument();
	});

	it("shows everyone's feeds, and no settings, to can_manage_users alone", async () => {
		state.perms = { settings: false, users: true };
		state.feeds = [
			{
				id: "f1",
				name: "Ops windows",
				username: "alice",
				filter: {},
				detail_level: "minimal",
				created_at: "2026-11-01T10:00:00Z",
				fetch_count: 0,
			},
		];
		renderPage();
		expect(await screen.findByText("Ops windows")).toBeInTheDocument();
		expect(
			screen.queryByRole("switch", { name: "Allow calendar subscriptions" }),
		).not.toBeInTheDocument();
	});
});

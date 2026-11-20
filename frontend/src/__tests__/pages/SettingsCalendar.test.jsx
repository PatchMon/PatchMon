import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ToastProvider } from "../../contexts/ToastContext";
import SettingsCalendar, {
	calendarSettingsFrom,
} from "../../pages/settings/SettingsCalendar";

const state = vi.hoisted(() => ({ settings: {} }));
const api = vi.hoisted(() => ({ update: vi.fn() }));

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
			<ToastProvider>
				<SettingsCalendar />
			</ToastProvider>
		</QueryClientProvider>,
	);

describe("Calendar feed settings", () => {
	beforeEach(() => {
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
});

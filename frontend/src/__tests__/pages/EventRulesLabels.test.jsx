import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { NotificationPanel } from "../../pages/settings/AlertChannels";

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		canManageNotifications: () => true,
		canViewNotificationLogs: () => true,
		hasPermission: () => true,
	}),
}));

vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));

vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => vi.fn(),
}));

vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	const ok = (data) => vi.fn(() => Promise.resolve({ data }));
	return {
		...actual,
		notificationsAPI: {
			listDestinations: ok([
				{ id: "internal-alerts", display_name: "Internal Alerts" },
			]),
			listRoutes: ok([
				{
					id: "r1",
					destination_id: "internal-alerts",
					destination_display_name: "Internal Alerts",
					event_types: ["host_reboot_failed", "host_reenrolled", "host_down"],
					min_severity: "informational",
					enabled: true,
				},
			]),
			listDeliveryLog: ok([
				{
					id: "d1",
					status: "sent",
					event_type: "host_reboot_failed",
					destination_id: "internal-alerts",
					created_at: new Date().toISOString(),
				},
			]),
			listScheduledReports: ok([]),
		},
		hostGroupsAPI: { list: ok([]) },
		adminHostsAPI: { list: ok([]) },
	};
});

const renderPanel = (panel) =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<NotificationPanel panel={panel} />
			</MemoryRouter>
		</QueryClientProvider>,
	);

describe("event type labels", () => {
	it("shows the shared labels in the Event Rules list", async () => {
		renderPanel("routes");
		expect(
			await screen.findByText(
				"Reboot failed, Host re-enrolled, Host agent down",
			),
		).toBeInTheDocument();
		expect(screen.queryByText(/host reboot failed/)).toBeNull();
	});

	it("shows the shared label in the Delivery Log", async () => {
		renderPanel("log");
		expect(await screen.findByText("Reboot failed")).toBeInTheDocument();
		expect(screen.queryByText("host_reboot_failed")).toBeNull();
	});
});

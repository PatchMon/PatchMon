import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";

vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	alertsAPI: { getAlert: vi.fn(), getAlertHistory: vi.fn() },
}));

import AlertDrawer from "../../components/alerting/AlertDrawer";
import { alertsAPI } from "../../utils/api";

const show = async (type) => {
	alertsAPI.getAlert.mockResolvedValue({
		data: {
			data: {
				id: "a1",
				type,
				severity: "critical",
				title: "Title",
				message: "Server text",
				created_at: new Date().toISOString(),
				metadata: {},
			},
		},
	});
	alertsAPI.getAlertHistory.mockResolvedValue({ data: { data: [] } });
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<AlertDrawer
					alertId="a1"
					onClose={vi.fn()}
					me={{ id: "u1", username: "admin" }}
					mutations={{
						performAction: { mutate: vi.fn(), isPending: false },
						assign: { mutate: vi.fn(), isPending: false },
					}}
				/>
			</MemoryRouter>
		</QueryClientProvider>,
	);
	await screen.findByText("Server text");
};

describe("AlertDrawer guide", () => {
	it("leads from a stuck guest to the recovery steps", async () => {
		await show("guest_snapshot_stuck");
		expect(screen.getByText("Guest stuck after a snapshot")).toBeVisible();
		expect(
			screen.getByRole("link", { name: /How to recover the guest/ }),
		).toHaveAttribute(
			"href",
			"https://patchmon.net/docs/patchmon-admin-guide#if-a-snapshot-task-was-interrupted",
		);
	});

	it("adds no link to other alerts", async () => {
		await show("host_down");
		expect(screen.queryByRole("link")).toBeNull();
	});
});

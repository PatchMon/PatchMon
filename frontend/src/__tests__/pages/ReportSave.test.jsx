import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, expect, it, vi } from "vitest";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";
import { NotificationPanel } from "../../pages/settings/AlertChannels";
import api from "../../utils/api";

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		entitlements: {},
		canManageNotifications: () => true,
		canViewNotificationLogs: () => false,
		canViewUsers: () => false,
		canViewHosts: () => true,
		hasPermission: () => true,
	}),
	useAuthOptional: () => null,
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => null,
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: {} }),
}));

const REPORT = {
	id: "r1",
	name: "Alpha weekly",
	cron_expr: "0 8 * * *",
	enabled: true,
	destination_ids: ["d1"],
	definition: {
		client_id: "a",
		sections: ["hosts_offline"],
		host_group_ids: ["a1"],
		limits: { top_hosts: 20 },
	},
};
const ANSWERS = {
	"/notifications/destinations": [
		{ id: "d1", channel_type: "email", display_name: "Mail", enabled: true },
	],
	"/notifications/routes": [],
	"/notifications/scheduled-reports": [REPORT],
	"/host-groups": [
		{ id: "a1", name: "Alpha servers" },
		{ id: "b1", name: "Beta servers" },
	],
};

let put;
beforeEach(() => {
	vi.restoreAllMocks();
	vi.spyOn(api, "get").mockImplementation((url) =>
		Promise.resolve({ data: ANSWERS[url.split("?")[0]] ?? [] }),
	);
	put = vi.spyOn(api, "put").mockResolvedValue({ data: {} });
});

const edit = async () => {
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<ToastProvider>
					<ConfirmProvider>
						<NotificationPanel panel="reports" />
					</ConfirmProvider>
				</ToastProvider>
			</MemoryRouter>
		</QueryClientProvider>,
	);
	fireEvent.click(await screen.findByRole("button", { name: /Edit/ }));
	await screen.findByLabelText("Beta servers");
};
const saved = async () => {
	fireEvent.click(screen.getByRole("button", { name: /^(Save|Update)/ }));
	await waitFor(() => expect(put).toHaveBeenCalledTimes(1));
	return put.mock.calls[0][1];
};

it("leaves the definition out when only the name changes", async () => {
	await edit();
	fireEvent.change(screen.getByDisplayValue("Alpha weekly"), {
		target: { value: "Renamed" },
	});
	const body = await saved();
	expect(body.name).toBe("Renamed");
	expect(body).not.toHaveProperty("definition");
});

it("sends the definition when the host groups change", async () => {
	await edit();
	fireEvent.click(screen.getByLabelText("Beta servers"));
	expect((await saved()).definition.host_group_ids).toEqual(["a1", "b1"]);
});

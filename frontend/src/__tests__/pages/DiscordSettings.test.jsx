import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import DiscordSettings from "../../pages/settings/DiscordSettings";

const mocks = vi.hoisted(() => ({
	toast: { success: vi.fn(), error: vi.fn() },
	api: { getSettings: vi.fn(), updateSettings: vi.fn() },
}));

vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => mocks.toast,
}));
vi.mock("../../utils/api", () => ({ discordAPI: mocks.api }));

beforeEach(() => {
	vi.clearAllMocks();
	mocks.api.getSettings.mockResolvedValue({
		data: { discord_oauth_enabled: false, discord_client_id: "cid" },
	});
	render(
		<QueryClientProvider client={new QueryClient()}>
			<DiscordSettings />
		</QueryClientProvider>,
	);
});

it("says why a change is refused and keeps what was typed", async () => {
	const reason = "requires the Manage Superusers permission";
	mocks.api.updateSettings.mockRejectedValue({
		response: { status: 403, data: { error: reason } },
	});
	const clientId = await screen.findByLabelText("Client ID");
	fireEvent.change(clientId, { target: { value: "other" } });
	fireEvent.click(screen.getByRole("button", { name: "Apply" }));
	await waitFor(() => expect(mocks.toast.error).toHaveBeenCalledWith(reason));
	expect(clientId).toHaveValue("other");

	fireEvent.click(screen.getByRole("switch", { name: "Enable Discord OAuth" }));
	await waitFor(() => expect(mocks.toast.error).toHaveBeenCalledTimes(2));
	expect(mocks.toast.success).not.toHaveBeenCalled();
});

it("confirms a saved change", async () => {
	mocks.api.updateSettings.mockResolvedValue({ data: {} });
	fireEvent.change(await screen.findByLabelText("Button Text"), {
		target: { value: "Discord" },
	});
	fireEvent.click(screen.getByRole("button", { name: "Apply" }));
	await waitFor(() =>
		expect(mocks.toast.success).toHaveBeenCalledWith("Discord settings saved"),
	);
});

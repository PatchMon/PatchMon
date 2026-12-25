import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import DiscordSettings from "../../pages/settings/DiscordSettings";

const mocks = vi.hoisted(() => ({
	toast: { success: vi.fn(), error: vi.fn() },
	api: { getSettings: vi.fn(), updateSettings: vi.fn() },
	auth: { role: "ops", permissions: [] },
}));

vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => mocks.toast,
}));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: { role: mocks.auth.role },
		hasPermission: (p) => mocks.auth.permissions.includes(p),
	}),
}));
vi.mock("../../utils/api", () => ({ discordAPI: mocks.api }));

const NOTICE = /needs the Manage Superusers permission/;

const renderPage = (role, permissions = []) => {
	mocks.auth = { role, permissions };
	render(
		<QueryClientProvider client={new QueryClient()}>
			<DiscordSettings />
		</QueryClientProvider>,
	);
	return screen.findByLabelText("Client ID");
};
const trustControls = () => [
	screen.getByRole("switch", { name: "Enable Discord OAuth" }),
	screen.getByLabelText("Client ID"),
	screen.getByPlaceholderText("Enter new secret to replace"),
	screen.getByRole("button", { name: "Clear client secret" }),
	screen.getByLabelText("Redirect URI"),
];

beforeEach(() => {
	vi.clearAllMocks();
	mocks.api.updateSettings.mockResolvedValue({ data: {} });
	mocks.api.getSettings.mockResolvedValue({
		data: {
			discord_oauth_enabled: false,
			discord_client_id: "cid",
			discord_client_secret_set: true,
		},
	});
});

it("leaves only the button text to users without Manage Superusers", async () => {
	await renderPage("admin", ["can_manage_settings"]);
	expect(screen.getByText(NOTICE)).toBeInTheDocument();
	for (const control of trustControls()) expect(control).toBeDisabled();
	fireEvent.change(screen.getByLabelText("Button Text"), {
		target: { value: "Discord" },
	});
	fireEvent.click(screen.getByRole("button", { name: "Apply" }));
	await waitFor(() =>
		expect(mocks.api.updateSettings).toHaveBeenCalledWith({
			discord_button_text: "Discord",
		}),
	);
	await waitFor(() =>
		expect(mocks.toast.success).toHaveBeenCalledWith("Discord settings saved"),
	);
});

it.each([
	["superadmin", []],
	["ops", ["can_manage_superusers"]],
])("lets %s with %j change everything", async (role, permissions) => {
	await renderPage(role, permissions);
	expect(screen.queryByText(NOTICE)).toBeNull();
	for (const control of trustControls()) expect(control).not.toBeDisabled();
});

it("says why a change is refused and keeps what was typed", async () => {
	const reason = "requires the Manage Superusers permission";
	mocks.api.updateSettings.mockRejectedValue({
		response: { status: 403, data: { error: reason } },
	});
	const clientId = await renderPage("superadmin");
	fireEvent.change(clientId, { target: { value: "other" } });
	fireEvent.click(screen.getByRole("button", { name: "Apply" }));
	await waitFor(() => expect(mocks.toast.error).toHaveBeenCalledWith(reason));
	expect(clientId).toHaveValue("other");
	expect(mocks.toast.success).not.toHaveBeenCalled();
});

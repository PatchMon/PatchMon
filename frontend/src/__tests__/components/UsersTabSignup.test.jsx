import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import UsersTab from "../../components/settings/UsersTab";
import { settingsAPI } from "../../utils/api";

const toast = { success: vi.fn(), error: vi.fn() };
const publicSettings = { current: {} };

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ user: { id: "me", role: "superadmin" } }),
}));
vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => vi.fn(),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: publicSettings.current }),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => toast,
}));
vi.mock("../../utils/api", () => ({
	adminUsersAPI: {
		list: vi.fn(() =>
			Promise.resolve({
				data: {
					data: [
						{
							id: "me",
							username: "me",
							email: "me@x",
							role: "superadmin",
							is_active: true,
							created_at: "2026-01-01T00:00:00Z",
						},
					],
				},
			}),
		),
	},
	permissionsAPI: {
		getRoles: vi.fn(() => Promise.resolve({ data: [{ role: "user" }] })),
	},
	settingsAPI: { get: vi.fn(), update: vi.fn() },
	formatDateOnly: () => "2026-01-01",
}));

const renderTab = () => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	return render(
		<QueryClientProvider client={queryClient}>
			<MemoryRouter>
				<UsersTab />
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

describe("UsersTab self-registration switch", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		publicSettings.current = { admin_mode: false, signup_available: true };
		vi.stubGlobal(
			"fetch",
			vi.fn(() =>
				Promise.resolve({ ok: true, json: () => Promise.resolve({}) }),
			),
		);
		settingsAPI.get.mockResolvedValue({
			data: { signup_enabled: false, default_user_role: "user" },
		});
	});

	it("reverts the switch when the save is refused", async () => {
		settingsAPI.update.mockRejectedValue({
			response: { data: { error: "Refused" } },
		});
		renderTab();
		const sw = await screen.findByRole("switch", {
			name: /enable user self-registration/i,
		});
		expect(sw).toHaveAttribute("aria-checked", "false");
		fireEvent.click(sw);
		expect(sw).toHaveAttribute("aria-checked", "true");
		await waitFor(() => expect(toast.error).toHaveBeenCalledWith("Refused"));
		await waitFor(() => expect(sw).toHaveAttribute("aria-checked", "false"));
		expect(
			screen.queryByLabelText(/default role for new users/i),
		).not.toBeInTheDocument();
	});

	it.each([
		{ admin_mode: true, signup_available: false },
		{ admin_mode: false, signup_available: false },
	])(
		"hides the switch where sign-up is not available: %o",
		async (settings) => {
			publicSettings.current = settings;
			renderTab();
			await screen.findAllByText("me@x");
			expect(
				screen.queryByRole("switch", {
					name: /enable user self-registration/i,
				}),
			).not.toBeInTheDocument();
		},
	);

	it("keeps the new value and confirms when the save succeeds", async () => {
		settingsAPI.update.mockResolvedValue({ data: {} });
		renderTab();
		const sw = await screen.findByRole("switch", {
			name: /enable user self-registration/i,
		});
		fireEvent.click(sw);
		await waitFor(() =>
			expect(toast.success).toHaveBeenCalledWith("Registration settings saved"),
		);
		expect(settingsAPI.update).toHaveBeenCalledWith({
			signupEnabled: true,
			defaultUserRole: "user",
		});
	});
});

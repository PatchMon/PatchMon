import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";

vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: { id: "u1" },
		authPhase: "READY",
		isAuthenticated: () => true,
		hasPermission: (p) => p === "can_manage_billing",
		tenant: { host: "acme.cloud.example.invalid" },
	}),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));
vi.mock("../../utils/api", async (orig) => ({
	...(await orig()),
	accountLinkAPI: {
		getStatus: vi.fn(() => Promise.resolve({ data: { available: false } })),
	},
	licenseAPI: { getEntitlements: vi.fn(), getStatus: vi.fn() },
	settingsAPI: { getPublic: vi.fn(), get: vi.fn() },
}));

import { SettingsProvider } from "../../contexts/SettingsContext";
import SettingsBilling from "../../pages/settings/SettingsBilling";
import { licenseAPI, settingsAPI } from "../../utils/api";

beforeEach(() => vi.clearAllMocks());

it.each([
	["cloud_paid", true, "link", /^Open in portal/],
	["cloud_free", true, "link", /^Add packs/],
	["cloud_paid", false, "button", "Manage payment details"],
])(
	"retries failed settings for %s with billing_portal %s",
	async (plan, billing_portal, role, name) => {
		licenseAPI.getEntitlements.mockResolvedValue({
			data: { state: "active", cloud: true, plan },
		});
		settingsAPI.getPublic.mockRejectedValueOnce(new Error("500"));
		render(
			<QueryClientProvider
				client={
					new QueryClient({ defaultOptions: { queries: { retry: false } } })
				}
			>
				<SettingsProvider>
					<SettingsBilling />
				</SettingsProvider>
			</QueryClientProvider>,
		);
		expect(
			await screen.findByText("Your billing details could not be loaded."),
		).toBeInTheDocument();
		expect(screen.queryByText(/payment provider/)).toBeNull();
		expect(screen.queryByRole("link")).toBeNull();
		settingsAPI.getPublic.mockResolvedValue({
			data: { admin_mode: true, billing_portal },
		});
		fireEvent.click(screen.getByRole("button", { name: "Try again" }));
		expect(await screen.findByRole(role, { name })).toBeInTheDocument();
		expect(settingsAPI.getPublic).toHaveBeenCalledTimes(2);
	},
);

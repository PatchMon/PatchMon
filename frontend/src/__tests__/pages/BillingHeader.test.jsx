import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import Billing from "../../pages/Billing";
import { billingAPI } from "../../utils/api";

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: { role: "superadmin" },
		refetchTenantContext: vi.fn(),
	}),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: { admin_mode: true } }),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));
vi.mock("../../utils/api", () => ({
	billingAPI: { getCurrent: vi.fn(), sync: vi.fn() },
	formatRelativeTime: () => "just now",
}));

const renderPage = () => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={queryClient}>
			<MemoryRouter>
				<Billing />
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

describe("Billing page header", () => {
	beforeEach(() => vi.clearAllMocks());

	it("renders the plan without the old page title and puts Refresh in the header", async () => {
		billingAPI.getCurrent.mockResolvedValue({
			data: {
				tier: "plus",
				status: "active",
				interval: "month",
				currency: "gbp",
				quantity: 5,
				active_host_count: 5,
				unit_amount_cents: 100,
			},
		});
		renderPage();
		expect(await screen.findByText("Current plan")).toBeInTheDocument();
		expect(
			screen.queryByRole("heading", { level: 1, name: "Billing" }),
		).toBeNull();
		expect(
			screen.getByRole("button", { name: "Refresh billing data" }),
		).toBeInTheDocument();
	});

	it("shows the not-available state on a 404 without crashing", async () => {
		billingAPI.getCurrent.mockRejectedValue({ response: { status: 404 } });
		renderPage();
		expect(
			await screen.findByText("Billing is not available on this installation"),
		).toBeInTheDocument();
	});
});

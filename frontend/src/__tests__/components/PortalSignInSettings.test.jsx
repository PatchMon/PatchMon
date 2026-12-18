import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import PortalSignInSettings, {
	PORTAL_SETTINGS_KEY,
} from "../../components/settings/PortalSignInSettings";

const mocks = vi.hoisted(() => ({
	toast: { success: vi.fn(), error: vi.fn() },
	api: { getSettings: vi.fn(), updateSettings: vi.fn() },
}));

vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => mocks.toast,
}));
vi.mock("../../utils/api", () => ({ portalAPI: mocks.api }));

const LABEL = "Continue with your PatchMon account";

const renderCard = () => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	render(
		<QueryClientProvider client={queryClient}>
			<div data-testid="host">
				<PortalSignInSettings />
			</div>
		</QueryClientProvider>,
	);
	return queryClient;
};

const httpError = (status, error) =>
	Object.assign(new Error(String(status)), {
		response: { status, data: error ? { error } : {} },
	});

beforeEach(() => {
	vi.clearAllMocks();
});

describe("PortalSignInSettings", () => {
	it("renders nothing where sign-in with a PatchMon account is not available", async () => {
		mocks.api.getSettings.mockRejectedValue(httpError(404, "Not found"));
		const queryClient = renderCard();
		await waitFor(() =>
			expect(queryClient.getQueryState(PORTAL_SETTINGS_KEY)?.status).toBe(
				"success",
			),
		);
		expect(queryClient.getQueryData(PORTAL_SETTINGS_KEY)).toBeNull();
		expect(screen.getByTestId("host")).toBeEmptyDOMElement();
	});

	it("renders nothing when the settings cannot be loaded", async () => {
		mocks.api.getSettings.mockRejectedValue(httpError(500, "Boom"));
		const queryClient = renderCard();
		await waitFor(() =>
			expect(queryClient.getQueryState(PORTAL_SETTINGS_KEY)?.status).toBe(
				"error",
			),
		);
		expect(screen.getByTestId("host")).toBeEmptyDOMElement();
	});

	it("lets a superadmin turn it off", async () => {
		mocks.api.getSettings.mockResolvedValue({
			data: { portal_signin_enabled: true, can_change: true },
		});
		mocks.api.updateSettings.mockResolvedValue({
			data: { portal_signin_enabled: false, can_change: true },
		});
		renderCard();
		const toggle = await screen.findByRole("switch", { name: LABEL });
		expect(toggle).toHaveAttribute("aria-checked", "true");
		expect(toggle).not.toBeDisabled();
		expect(screen.queryByText(/Only a superadmin/)).toBeNull();
		mocks.api.getSettings.mockResolvedValue({
			data: { portal_signin_enabled: false, can_change: true },
		});
		fireEvent.click(toggle);
		await waitFor(() =>
			expect(mocks.api.updateSettings).toHaveBeenCalledWith(false),
		);
		await waitFor(() =>
			expect(screen.getByRole("switch", { name: LABEL })).toHaveAttribute(
				"aria-checked",
				"false",
			),
		);
	});

	it("shows the setting read-only to anyone who is not a superadmin", async () => {
		mocks.api.getSettings.mockResolvedValue({
			data: { portal_signin_enabled: true, can_change: false },
		});
		renderCard();
		const toggle = await screen.findByRole("switch", { name: LABEL });
		expect(toggle).toBeDisabled();
		expect(screen.getByText(/Only a superadmin can change this/)).toBeVisible();
		fireEvent.click(toggle);
		expect(mocks.api.updateSettings).not.toHaveBeenCalled();
	});

	it("puts the switch back and says why when the server refuses", async () => {
		mocks.api.getSettings.mockResolvedValue({
			data: { portal_signin_enabled: true, can_change: true },
		});
		mocks.api.updateSettings.mockRejectedValue(
			httpError(
				403,
				"Only a superadmin can turn sign-in through the client portal on or off",
			),
		);
		renderCard();
		fireEvent.click(await screen.findByRole("switch", { name: LABEL }));
		await waitFor(() =>
			expect(mocks.toast.error).toHaveBeenCalledWith(
				"Only a superadmin can turn sign-in through the client portal on or off",
			),
		);
		expect(screen.getByRole("switch", { name: LABEL })).toHaveAttribute(
			"aria-checked",
			"true",
		);
	});
});

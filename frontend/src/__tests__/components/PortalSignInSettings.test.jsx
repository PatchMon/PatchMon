import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import PortalSignInSettings, {
	PORTAL_SETTINGS_KEY,
} from "../../components/settings/PortalSignInSettings";

const mocks = vi.hoisted(() => ({
	confirm: vi.fn(),
	user: { id: "me", role: "superadmin", has_password: true },
	api: { getSettings: vi.fn(), updateSettings: vi.fn() },
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ user: mocks.user }),
}));
vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => mocks.confirm,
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
	mocks.user = { id: "me", role: "superadmin", has_password: true };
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

	it("offers no switch when the settings cannot be loaded", async () => {
		mocks.api.getSettings.mockRejectedValue(httpError(500, "Boom"));
		const queryClient = renderCard();
		await waitFor(() =>
			expect(queryClient.getQueryState(PORTAL_SETTINGS_KEY)?.status).toBe(
				"error",
			),
		);
		expect(screen.getByText("Boom")).toBeInTheDocument();
		expect(screen.queryByRole("switch")).toBeNull();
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

	it.each([
		[
			409,
			"Sign-in through the client portal cannot be turned off while no active superadmin could sign in another way. Connect a superadmin to SSO first, or set a PatchMon password for one if local authentication is not disabled.",
		],
		[
			403,
			"Only a superadmin can turn sign-in through the client portal on or off",
		],
	])(
		"puts the switch back and shows the server's %i refusal in the panel",
		async (status, message) => {
			mocks.api.getSettings.mockResolvedValue({
				data: { portal_signin_enabled: true, can_change: true },
			});
			mocks.api.updateSettings.mockRejectedValue(httpError(status, message));
			renderCard();
			fireEvent.click(await screen.findByRole("switch", { name: LABEL }));
			expect(await screen.findByRole("alert")).toHaveTextContent(message);
			expect(screen.getByRole("switch", { name: LABEL })).toHaveAttribute(
				"aria-checked",
				"true",
			);
		},
	);

	it("clears the refusal on the next attempt", async () => {
		mocks.api.getSettings.mockResolvedValue({
			data: { portal_signin_enabled: true, can_change: true },
		});
		mocks.api.updateSettings
			.mockRejectedValueOnce(httpError(409, "Refused"))
			.mockResolvedValueOnce({
				data: { portal_signin_enabled: false, can_change: true },
			});
		renderCard();
		fireEvent.click(await screen.findByRole("switch", { name: LABEL }));
		expect(await screen.findByRole("alert")).toHaveTextContent("Refused");
		fireEvent.click(screen.getByRole("switch", { name: LABEL }));
		await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
	});

	it("warns a superadmin with no password before turning it off", async () => {
		mocks.user = { id: "me", role: "superadmin", has_password: false };
		mocks.confirm.mockResolvedValue(false);
		mocks.api.getSettings.mockResolvedValue({
			data: { portal_signin_enabled: true, can_change: true },
		});
		renderCard();
		fireEvent.click(await screen.findByRole("switch", { name: LABEL }));
		await waitFor(() => expect(mocks.confirm).toHaveBeenCalledTimes(1));
		const opts = mocks.confirm.mock.calls[0][0];
		expect(opts.title).toBe("Turn off PatchMon account sign-in");
		expect(opts.message).toMatch(/no PatchMon password/);
		expect(opts.warning).toMatch(/Set a password in My Profile first/);
		expect(mocks.api.updateSettings).not.toHaveBeenCalled();
		expect(screen.getByRole("switch", { name: LABEL })).toHaveAttribute(
			"aria-checked",
			"true",
		);
	});

	it("turns it off after the warning is accepted", async () => {
		mocks.user = { id: "me", role: "superadmin", has_password: false };
		mocks.confirm.mockResolvedValue(true);
		mocks.api.getSettings.mockResolvedValue({
			data: { portal_signin_enabled: true, can_change: true },
		});
		mocks.api.updateSettings.mockResolvedValue({
			data: { portal_signin_enabled: false, can_change: true },
		});
		renderCard();
		fireEvent.click(await screen.findByRole("switch", { name: LABEL }));
		await waitFor(() =>
			expect(mocks.api.updateSettings).toHaveBeenCalledWith(false),
		);
	});

	it.each([
		["a superadmin with a password turns it off", true, true],
		["a superadmin with no password turns it on", false, false],
	])("does not warn when %s", async (_l, hasPassword, enabled) => {
		mocks.user = { id: "me", role: "superadmin", has_password: hasPassword };
		mocks.api.getSettings.mockResolvedValue({
			data: { portal_signin_enabled: enabled, can_change: true },
		});
		mocks.api.updateSettings.mockResolvedValue({
			data: { portal_signin_enabled: !enabled, can_change: true },
		});
		renderCard();
		fireEvent.click(await screen.findByRole("switch", { name: LABEL }));
		await waitFor(() =>
			expect(mocks.api.updateSettings).toHaveBeenCalledWith(!enabled),
		);
		expect(mocks.confirm).not.toHaveBeenCalled();
	});
});

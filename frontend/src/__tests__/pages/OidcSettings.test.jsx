import {
	focusManager,
	QueryClient,
	QueryClientProvider,
} from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
} from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import OidcSettings from "../../pages/settings/OidcSettings";

const mocks = vi.hoisted(() => ({
	confirm: vi.fn(),
	toast: { success: vi.fn(), error: vi.fn() },
	auth: { canLicence: false },
	roles: [],
	publicSettings: { admin_mode: true },
	api: {
		getSettings: vi.fn(),
		updateSettings: vi.fn(),
		importFromEnv: vi.fn(),
	},
	portal: { getSettings: vi.fn(), updateSettings: vi.fn() },
}));

vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => mocks.confirm,
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => mocks.toast,
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: mocks.publicSettings }),
}));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		hasPermission: (p) => p === "can_manage_license" && mocks.auth.canLicence,
	}),
}));
vi.mock("../../utils/api", () => ({
	oidcAPI: mocks.api,
	permissionsAPI: {
		getRoles: () =>
			mocks.rolesAnswer?.() ?? Promise.resolve({ data: mocks.roles }),
	},
	portalAPI: mocks.portal,
}));

const LOCK_TITLE =
	/Single sign-on with your own identity provider is not included in your plan/;

const renderPage = (settings) => {
	mocks.api.getSettings.mockResolvedValue({
		data: {
			oidc_enabled: false,
			oidc_issuer_url: "https://idp.example",
			oidc_client_id: "pm",
			oidc_client_secret_set: true,
			callback_url: "https://pm.example/api/v1/auth/oidc/callback",
			configured_via_env: false,
			...settings,
		},
	});
	if (!settings) mocks.api.getSettings.mockRejectedValue(new Error("down"));
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	render(
		<QueryClientProvider client={queryClient}>
			<MemoryRouter>
				<OidcSettings />
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

const enableToggle = () =>
	screen.findByRole("switch", { name: "Enable OIDC / SSO" });

beforeEach(() => {
	vi.clearAllMocks();
	mocks.auth.canLicence = false;
	mocks.publicSettings = { admin_mode: true };
	mocks.api.updateSettings.mockResolvedValue({ data: {} });
	mocks.portal.getSettings.mockRejectedValue(
		Object.assign(new Error("404"), { response: { status: 404 } }),
	);
});

it("clears a role mapping group and shows it empty after saving", async () => {
	const saved = { oidc_sync_roles: true, oidc_superadmin_group: "supers" };
	mocks.roles = [{ role: "superadmin" }, { role: "admin" }];
	renderPage(saved);
	fireEvent.click(await screen.findByRole("button", { name: /Role Mapping/ }));
	const group = await screen.findByDisplayValue("supers");
	mocks.api.updateSettings.mockImplementation(async (payload) => {
		mocks.api.getSettings.mockResolvedValue({
			data: { callback_url: "", ...saved, oidc_superadmin_group: null },
		});
		return { data: payload };
	});
	fireEvent.change(group, { target: { value: "" } });
	fireEvent.click(screen.getByRole("button", { name: "Apply" }));
	await waitFor(() =>
		expect(mocks.api.updateSettings).toHaveBeenCalledWith({
			oidc_superadmin_group: "",
		}),
	);
	await waitFor(() => expect(mocks.api.getSettings).toHaveBeenCalledTimes(2));
	await waitFor(() => expect(group).toHaveValue(""));
	mocks.roles = [];
});

it("sends nothing when the settings could not be loaded", async () => {
	renderPage(null);
	expect(
		await screen.findByText("Could not load the SSO settings"),
	).toBeInTheDocument();
	expect(screen.queryByRole("button", { name: "Apply" })).toBeNull();
	expect(screen.queryByRole("textbox")).toBeNull();
	expect(mocks.api.updateSettings).not.toHaveBeenCalled();
});

describe("OidcSettings plan lock", () => {
	it("shows no plan notice and leaves the form editable when not locked", async () => {
		renderPage({ custom_sso_locked: false });
		expect(await enableToggle()).not.toBeDisabled();
		expect(screen.queryByText(LOCK_TITLE)).toBeNull();
		expect(screen.queryByText(/plan/i)).toBeNull();
		expect(
			screen.getByPlaceholderText("https://your-idp.com/realms/your-realm"),
		).not.toBeDisabled();
		expect(screen.getByRole("button", { name: "Apply" })).not.toBeDisabled();
	});

	it("shows no plan notice when the server sends no lock flag", async () => {
		renderPage({});
		expect(await enableToggle()).not.toBeDisabled();
		expect(screen.queryByText(LOCK_TITLE)).toBeNull();
	});

	it("explains the lock and disables every control when locked and off", async () => {
		renderPage({
			custom_sso_locked: true,
			configured_via_env: true,
			env_preview: {},
		});
		expect(await screen.findByText(LOCK_TITLE)).toBeInTheDocument();
		expect(await enableToggle()).toBeDisabled();
		for (const control of [
			...screen.getAllByRole("switch"),
			...screen.getAllByRole("textbox"),
			screen.getByRole("button", { name: "Apply" }),
			screen.getByRole("button", { name: "Load from .env" }),
		]) {
			expect(control).toBeDisabled();
		}
		expect(
			screen.getByText(/Ask the person who manages billing/),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("link", { name: "Open Licence settings" }),
		).toBeNull();
	});

	it("links to Licence settings for a user who manages the licence", async () => {
		mocks.auth.canLicence = true;
		renderPage({ custom_sso_locked: true });
		expect(
			await screen.findByRole("link", { name: "Open Licence settings" }),
		).toHaveAttribute("href", "/settings/licence");
	});

	it("links to the upgrade page only when it is an https address", async () => {
		renderPage({
			custom_sso_locked: true,
			upgrade_url: "https://example.invalid/plans",
		});
		expect(
			await screen.findByRole("link", { name: "View plans" }),
		).toHaveAttribute("href", "https://example.invalid/plans");
	});

	it("ignores an upgrade address that is not https", async () => {
		renderPage({
			custom_sso_locked: true,
			upgrade_url: "javascript:alert(1)",
		});
		await screen.findByText(LOCK_TITLE);
		expect(screen.queryByRole("link", { name: "View plans" })).toBeNull();
	});

	it("lets a locked context switch existing SSO off after confirming", async () => {
		mocks.confirm.mockResolvedValue(true);
		renderPage({ custom_sso_locked: true, oidc_enabled: true });
		const toggle = await enableToggle();
		expect(toggle).not.toBeDisabled();
		expect(
			screen.getByText(/Sign-in through the provider already set up here/),
		).toBeInTheDocument();
		expect(
			screen.getByPlaceholderText("https://your-idp.com/realms/your-realm"),
		).toBeDisabled();
		fireEvent.click(toggle);
		await waitFor(() =>
			expect(mocks.api.updateSettings).toHaveBeenCalledWith({
				oidc_enabled: false,
			}),
		);
		expect(mocks.confirm).toHaveBeenCalledTimes(1);
	});

	it("keeps SSO on when the switch-off is not confirmed", async () => {
		mocks.confirm.mockResolvedValue(false);
		renderPage({ custom_sso_locked: true, oidc_enabled: true });
		fireEvent.click(await enableToggle());
		await waitFor(() => expect(mocks.confirm).toHaveBeenCalledTimes(1));
		expect(mocks.api.updateSettings).not.toHaveBeenCalled();
	});
});

describe("OidcSettings PatchMon account sign-in panel", () => {
	it("leaves the panel out where the server does not offer it", async () => {
		renderPage({ custom_sso_locked: false });
		expect(await enableToggle()).toBeInTheDocument();
		expect(screen.queryByText("PatchMon account sign-in")).toBeNull();
	});

	it("shows the panel above the plan notice, whatever the plan", async () => {
		mocks.portal.getSettings.mockResolvedValue({
			data: { portal_signin_enabled: true, can_change: true },
		});
		renderPage({ custom_sso_locked: true, oidc_enabled: false });
		const panelSwitch = await screen.findByRole("switch", {
			name: "Continue with your PatchMon account",
		});
		expect(panelSwitch).not.toBeDisabled();
		expect(
			panelSwitch.compareDocumentPosition(screen.getByText(LOCK_TITLE)) &
				Node.DOCUMENT_POSITION_FOLLOWING,
		).toBeTruthy();
		expect(await enableToggle()).toBeDisabled();
	});

	it("does not blank the page when the panel's settings fail and are fetched again", async () => {
		mocks.portal.getSettings.mockRejectedValue(
			Object.assign(new Error("500"), { response: { status: 500 } }),
		);
		renderPage({ custom_sso_locked: false });
		const toggle = await enableToggle();
		const calls = mocks.portal.getSettings.mock.calls.length;
		try {
			act(() => focusManager.setFocused(false));
			act(() => focusManager.setFocused(true));
			await waitFor(() =>
				expect(mocks.portal.getSettings.mock.calls.length).toBeGreaterThan(
					calls,
				),
			);
		} finally {
			act(() => focusManager.setFocused(undefined));
		}
		expect(document.querySelector(".lucide-loader-circle")).toBeNull();
		expect(screen.getByRole("switch", { name: "Enable OIDC / SSO" })).toBe(
			toggle,
		);
		expect(screen.queryByText("PatchMon account sign-in")).toBeNull();
	});
});

describe("OidcSettings refusal when no superadmin keeps a way in", () => {
	const MESSAGE =
		"This change would leave no active superadmin who can sign in with a PatchMon password, through the client portal or with SSO. Give another superadmin a way in first.";
	const conflict = () =>
		Object.assign(new Error("409"), {
			response: { status: 409, data: { error: MESSAGE } },
		});

	it("shows the refusal in the panel and turns Disable local auth back off", async () => {
		mocks.api.updateSettings.mockRejectedValue(conflict());
		renderPage({ oidc_enabled: true, oidc_disable_local_auth: false });
		const toggle = await screen.findByRole("switch", {
			name: "Disable local auth",
		});
		fireEvent.click(toggle);
		expect(toggle).toHaveAttribute("aria-checked", "true");
		fireEvent.click(screen.getByRole("button", { name: "Apply" }));
		expect(await screen.findByRole("alert")).toHaveTextContent(MESSAGE);
		expect(
			screen.getByRole("switch", { name: "Disable local auth" }),
		).toHaveAttribute("aria-checked", "false");
		expect(mocks.toast.error).not.toHaveBeenCalled();
	});

	it("shows the refusal when turning SSO on with local auth disabled", async () => {
		mocks.api.updateSettings.mockRejectedValue(conflict());
		renderPage({ oidc_enabled: false, oidc_disable_local_auth: true });
		fireEvent.click(await enableToggle());
		expect(await screen.findByRole("alert")).toHaveTextContent(MESSAGE);
		expect(
			screen.getByRole("switch", { name: "Enable OIDC / SSO" }),
		).toHaveAttribute("aria-checked", "false");
	});

	it("says when the server manages single sign-on, without an import", async () => {
		renderPage({ managed_by_server: true });
		expect(
			await screen.findByText(/^Single sign-on is managed by the server\./),
		).toBeVisible();
		expect(screen.queryByRole("button", { name: "Load from .env" })).toBeNull();
	});

	it.each([
		[true, 1],
		[false, 0],
	])(
		"explains the superadmin default role: managed server %s",
		async (managed_server, lines) => {
			renderPage({ managed_server, oidc_sync_roles: true });
			fireEvent.click(
				await screen.findByRole("button", { name: "Role Mapping" }),
			);
			await screen.findByText("Role when no IdP group matches");
			expect(
				screen.queryAllByText(
					"As the default role, superadmin counts as user.",
				),
			).toHaveLength(lines);
		},
	);

	it("shows the refusal when importing from .env", async () => {
		mocks.api.importFromEnv.mockRejectedValue(conflict());
		renderPage({ configured_via_env: true });
		fireEvent.click(
			await screen.findByRole("button", { name: "Load from .env" }),
		);
		expect(await screen.findByRole("alert")).toHaveTextContent(MESSAGE);
	});

	it("shows the refusal when turning SSO off and leaves it on", async () => {
		const keepWayIn =
			"This change would leave no active superadmin who can sign in with a PatchMon password, through the client portal or with SSO. Give another superadmin a way in first.";
		mocks.api.updateSettings.mockRejectedValue(
			Object.assign(new Error("409"), {
				response: { status: 409, data: { error: keepWayIn } },
			}),
		);
		renderPage({ oidc_enabled: true });
		fireEvent.click(await enableToggle());
		expect(await screen.findByRole("alert")).toHaveTextContent(keepWayIn);
		expect(
			screen.getByRole("switch", { name: "Enable OIDC / SSO" }),
		).toHaveAttribute("aria-checked", "true");
		expect(mocks.toast.error).not.toHaveBeenCalled();
	});

	it("keeps other failures as a toast", async () => {
		mocks.api.updateSettings.mockRejectedValue(
			Object.assign(new Error("500"), {
				response: {
					status: 500,
					data: { error: "Failed to update OIDC settings" },
				},
			}),
		);
		renderPage({ oidc_enabled: false });
		fireEvent.click(await enableToggle());
		await waitFor(() =>
			expect(mocks.toast.error).toHaveBeenCalledWith(
				"Failed to update OIDC settings",
			),
		);
		expect(screen.queryByRole("alert")).toBeNull();
	});
});

it.each([
	[403, false],
	[503, true],
])("on a %s for the roles, says so: %s", async (status, shown) => {
	const answer = vi.fn(() =>
		Promise.reject(
			Object.assign(new Error("Request failed"), {
				response: { status, data: { error: "Refused" } },
			}),
		),
	);
	mocks.rolesAnswer = answer;
	renderPage({});
	fireEvent.click(await screen.findByRole("button", { name: /Role Mapping/ }));
	expect(screen.getByText("Default (fallback)")).toBeInTheDocument();
	await waitFor(() => expect(answer).toHaveBeenCalled());
	await new Promise((done) => setTimeout(done, 50));
	expect(screen.queryAllByText(/Could not load the roles/)).toHaveLength(
		shown ? 1 : 0,
	);
	mocks.rolesAnswer = undefined;
});

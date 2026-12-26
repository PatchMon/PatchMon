import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import Profile from "../../pages/Profile";
import { takePortalReauth } from "../../utils/portalAssertion";
import { memoryStorage } from "../memoryStorage";

const mocks = vi.hoisted(() => ({
	user: {},
	tfaStatus: vi.fn(),
	changePassword: vi.fn(),
	updateProfile: vi.fn(),
	refetchUser: vi.fn(),
	logout: vi.fn(),
	discordUnlink: vi.fn(),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: mocks.user,
		updateProfile: mocks.updateProfile,
		changePassword: mocks.changePassword,
		refetchUser: mocks.refetchUser,
		logout: mocks.logout,
	}),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({
		toggleTheme: vi.fn(),
		isDark: false,
		uiStyle: "classic",
		setUiStyle: vi.fn(),
		reduceMotion: false,
		setReduceMotion: vi.fn(),
	}),
}));
vi.mock("../../contexts/ColorThemeContext", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		useColorTheme: () => ({
			colorTheme: "cyber_blue",
			setColorTheme: vi.fn(),
			themeConfig: actual.THEME_PRESETS.cyber_blue,
		}),
	};
});
vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => vi.fn(),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: { admin_mode: true } }),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));
vi.mock("../../components/layout/PageHeader", () => ({
	default: ({ tabs }) => <div>{tabs}</div>,
	HeaderTabs: ({ tabs, onChange }) => (
		<div>
			{tabs.map((t) => (
				<button key={t.id} type="button" onClick={() => onChange(t.id)}>
					{`tab:${t.label}`}
				</button>
			))}
		</div>
	),
}));
vi.mock("../../components/mcp/MyMcpConnections", () => ({
	default: () => null,
}));
vi.mock("../../queries/pageQueries", () => ({
	mcpStatusQuery: {
		queryKey: ["mcpStatus"],
		queryFn: () => Promise.resolve({ configured: false }),
	},
}));
vi.mock("../../utils/api", () => ({
	authAPI: { subscribeNewsletter: vi.fn() },
	discordAPI: { unlink: mocks.discordUnlink, link: vi.fn() },
	formatDate: () => "",
	isCorsError: () => false,
	tfaAPI: { status: mocks.tfaStatus },
	trustedDevicesAPI: {},
}));

const renderAt = (tab, hash = "") =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter initialEntries={[`/settings/profile?tab=${tab}${hash}`]}>
				<Profile />
			</MemoryRouter>
		</QueryClientProvider>,
	);

const fill = (label, value) =>
	fireEvent.change(screen.getByLabelText(label), {
		target: { value, name: screen.getByLabelText(label).name },
	});

const baseUser = {
	id: "u1",
	username: "owner",
	email: "owner@corp.test",
	role: "superadmin",
};

const originalLocation = window.location;

beforeEach(() => {
	vi.clearAllMocks();
	sessionStorage.clear();
	vi.stubGlobal("localStorage", memoryStorage());
	mocks.changePassword.mockResolvedValue({ success: true });
	mocks.tfaStatus.mockResolvedValue({ data: { enabled: false } });
});

afterEach(() => {
	vi.unstubAllGlobals();
	Object.defineProperty(window, "location", {
		configurable: true,
		value: originalLocation,
	});
});

describe("Profile password for an account without one", () => {
	it("offers to set a first password without asking for a current one", async () => {
		mocks.user = {
			...baseUser,
			has_password: false,
			can_set_first_password: true,
		};
		renderAt("password");
		expect(
			await screen.findByRole("heading", { name: "Set a Password" }),
		).toBeInTheDocument();
		expect(
			screen.getByText(
				/has no PatchMon password yet\. Set one so you can also sign in with your username and password\. Setting it signs you out on your other devices and removes your remembered devices, AI assistant connections and calendar feeds\./,
			),
		).toBeInTheDocument();
		expect(screen.queryByLabelText("Current Password")).toBeNull();
		fill("New Password", "a-strong-pass-1");
		fill("Confirm New Password", "a-strong-pass-1");
		fireEvent.click(screen.getByRole("button", { name: "Set Password" }));
		await waitFor(() =>
			expect(mocks.changePassword).toHaveBeenCalledWith(
				"",
				"a-strong-pass-1",
				undefined,
			),
		);
		await waitFor(() => expect(mocks.refetchUser).toHaveBeenCalled());
		expect(await screen.findByText(/Password set\./)).toBeInTheDocument();
	});

	it("moves focus to the section when the dashboard reminder opens it", async () => {
		mocks.user = {
			...baseUser,
			has_password: false,
			can_set_first_password: true,
		};
		renderAt("password", "#set-password");
		expect(
			await screen.findByRole("heading", { name: "Set a Password" }),
		).toHaveFocus();
	});

	it("leaves focus alone when the tab is opened any other way", async () => {
		mocks.user = {
			...baseUser,
			has_password: false,
			can_set_first_password: true,
		};
		renderAt("password");
		expect(
			await screen.findByRole("heading", { name: "Set a Password" }),
		).not.toHaveFocus();
	});

	it("keeps the usual form for an account that has a password", async () => {
		mocks.user = {
			...baseUser,
			has_password: true,
			can_set_first_password: false,
		};
		renderAt("password");
		expect(
			await screen.findByRole("heading", { name: "Change Password" }),
		).toBeInTheDocument();
		fill("Current Password", "old-pass-123");
		fill("New Password", "new-pass-123");
		fill("Confirm New Password", "new-pass-123");
		fireEvent.click(screen.getByRole("button", { name: "Change Password" }));
		await waitFor(() =>
			expect(mocks.changePassword).toHaveBeenCalledWith(
				"old-pass-123",
				"new-pass-123",
				undefined,
			),
		);
		expect(mocks.refetchUser).not.toHaveBeenCalled();
	});

	it("says what a password needs, and leaves the rules to the server", async () => {
		mocks.user = { ...baseUser, has_password: true };
		mocks.changePassword.mockResolvedValue({
			success: false,
			error: "password must be at least 8 characters",
		});
		renderAt("password");
		const box = await screen.findByLabelText("New Password");
		expect(box).toHaveAccessibleDescription(
			"At least 8 characters, with an uppercase letter, a lowercase letter, a number and a special character.",
		);
		fill("Current Password", "old-pass-123");
		fill("New Password", "short");
		fill("Confirm New Password", "short");
		expect(box).toBeValid();
		fireEvent.click(screen.getByRole("button", { name: "Change Password" }));
		expect(
			await screen.findByText("password must be at least 8 characters"),
		).toBeInTheDocument();
		expect(screen.queryByText(/6 characters/)).toBeNull();
	});

	it("names the button that shows a password", async () => {
		mocks.user = { ...baseUser, has_password: true };
		renderAt("password");
		const box = await screen.findByLabelText("New Password");
		const show = screen.getAllByRole("button", { name: "Show password" });
		expect(show).toHaveLength(3);
		expect(box).toHaveAttribute("type", "password");
		fireEvent.click(show[1]);
		expect(box).toHaveAttribute("type", "text");
		fireEvent.click(screen.getByRole("button", { name: "Hide password" }));
		expect(box).toHaveAttribute("type", "password");
	});

	it("shows the server's refusal", async () => {
		mocks.user = {
			...baseUser,
			has_password: false,
			can_set_first_password: true,
		};
		mocks.changePassword.mockResolvedValue({
			success: false,
			error:
				"This account already has a password or signs in with SSO. Reload the page.",
		});
		renderAt("password");
		await screen.findByRole("heading", { name: "Set a Password" });
		fill("New Password", "a-strong-pass-1");
		fill("Confirm New Password", "a-strong-pass-1");
		fireEvent.click(screen.getByRole("button", { name: "Set Password" }));
		expect(
			await screen.findByText(/already has a password or signs in with SSO/),
		).toBeInTheDocument();
		expect(mocks.refetchUser).not.toHaveBeenCalled();
	});
});

describe("Profile first password safeguards", () => {
	const firstPasswordUser = {
		...baseUser,
		has_password: false,
		can_set_first_password: true,
	};

	const submit = async () => {
		await screen.findByRole("heading", { name: "Set a Password" });
		fill("New Password", "a-strong-pass-1");
		fill("Confirm New Password", "a-strong-pass-1");
	};

	it("asks for a fresh sign-in through the client portal and remembers to come back", async () => {
		mocks.user = firstPasswordUser;
		mocks.changePassword.mockResolvedValue({
			success: false,
			code: "reauth_required",
			error: "Sign in again to set a password",
		});
		const location = { ...originalLocation, href: "http://localhost/" };
		Object.defineProperty(window, "location", {
			configurable: true,
			value: location,
		});
		renderAt("password");
		await submit();
		fireEvent.click(screen.getByRole("button", { name: "Set Password" }));
		const alert = await screen.findByRole("alert");
		expect(alert).toHaveTextContent(
			"For your security, sign in again before you set a password. You come back to this page afterwards.",
		);
		fireEvent.click(
			screen.getByRole("button", {
				name: "Continue with your PatchMon account",
			}),
		);
		expect(location.href).toBe("/api/v1/auth/portal/login");
		expect(takePortalReauth("u1")).toBe(true);
	});

	it.each([
		["SSO", { oidc_sub: "s1" }],
		["Discord", { discord_id: "7" }],
	])(
		"asks an administrator who uses %s to sign in again",
		async (_name, link) => {
			mocks.user = { ...firstPasswordUser, ...link };
			mocks.changePassword.mockResolvedValue({
				success: false,
				code: "reauth_required",
				error: "Sign in again to set a password",
			});
			renderAt("password");
			await submit();
			fireEvent.click(screen.getByRole("button", { name: "Set Password" }));
			fireEvent.click(
				await screen.findByRole("button", { name: "Sign in again" }),
			);
			await waitFor(() => expect(takePortalReauth("u1")).toBe(true));
			expect(mocks.logout).toHaveBeenCalledTimes(1);
			expect(
				screen.queryByRole("button", {
					name: "Continue with your PatchMon account",
				}),
			).toBeNull();
		},
	);

	it("asks for the authenticator code when 2FA is on", async () => {
		mocks.user = firstPasswordUser;
		mocks.tfaStatus.mockResolvedValue({ data: { enabled: true } });
		renderAt("password");
		await submit();
		const code = await screen.findByLabelText("Authenticator code");
		expect(code).toBeRequired();
		fireEvent.change(code, { target: { value: "123456" } });
		fireEvent.click(screen.getByRole("button", { name: "Set Password" }));
		await waitFor(() =>
			expect(mocks.changePassword).toHaveBeenCalledWith(
				"",
				"a-strong-pass-1",
				"123456",
			),
		);
	});

	it("adds the code field when the server says it is needed", async () => {
		mocks.user = firstPasswordUser;
		mocks.changePassword.mockResolvedValue({
			success: false,
			code: "tfa_required",
			error: "Enter the code from your authenticator app",
		});
		renderAt("password");
		await submit();
		expect(screen.queryByLabelText("Authenticator code")).toBeNull();
		fireEvent.click(screen.getByRole("button", { name: "Set Password" }));
		expect(
			await screen.findByLabelText("Authenticator code"),
		).toBeInTheDocument();
	});

	it("does not ask for a code or check 2FA for a password change", async () => {
		mocks.user = { ...baseUser, has_password: true };
		renderAt("password");
		await screen.findByRole("heading", { name: "Change Password" });
		expect(screen.queryByLabelText("Authenticator code")).toBeNull();
		expect(mocks.tfaStatus).not.toHaveBeenCalled();
	});
});

describe("Profile Discord unlink guard", () => {
	const unlinkButton = () => screen.findByRole("button", { name: "Unlink" });

	it("blocks the unlink when Discord is the only way in", async () => {
		mocks.user = { ...baseUser, has_password: false, discord_id: "d1" };
		renderAt("connections");
		const button = await unlinkButton();
		expect(button).toBeDisabled();
		expect(button).toHaveAttribute(
			"title",
			"Cannot unlink - no other login method available",
		);
	});
});

describe("Profile email change refused by the server", () => {
	const MESSAGE =
		"This change would leave no active superadmin who can sign in with a PatchMon password, through the client portal or with SSO. Give another superadmin a way in first.";

	it("shows the refusal and puts the saved email back", async () => {
		mocks.user = { ...baseUser, has_password: false };
		mocks.updateProfile.mockResolvedValue({
			success: false,
			status: 409,
			error: MESSAGE,
		});
		renderAt("profile");
		const email = await screen.findByLabelText("Email Address");
		fireEvent.change(email, {
			target: { name: "email", value: "new@corp.test" },
		});
		expect(email).toHaveValue("new@corp.test");
		fireEvent.click(screen.getByRole("button", { name: "Save Changes" }));
		expect(await screen.findByText(MESSAGE)).toBeInTheDocument();
		expect(screen.getByLabelText("Email Address")).toHaveValue(
			"owner@corp.test",
		);
	});

	it("keeps the typed email after any other refusal", async () => {
		mocks.user = { ...baseUser, has_password: true };
		mocks.updateProfile.mockResolvedValue({
			success: false,
			status: 400,
			error: "Invalid email address",
		});
		renderAt("profile");
		const email = await screen.findByLabelText("Email Address");
		fireEvent.change(email, {
			target: { name: "email", value: "new@corp.test" },
		});
		fireEvent.click(screen.getByRole("button", { name: "Save Changes" }));
		expect(
			await screen.findByText("Invalid email address"),
		).toBeInTheDocument();
		expect(screen.getByLabelText("Email Address")).toHaveValue("new@corp.test");
	});
});

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import Profile from "../../pages/Profile";

const mocks = vi.hoisted(() => ({
	user: {},
	changePassword: vi.fn(),
	refetchUser: vi.fn(),
	discordUnlink: vi.fn(),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: mocks.user,
		updateProfile: vi.fn(),
		changePassword: mocks.changePassword,
		refetchUser: mocks.refetchUser,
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
	tfaAPI: {},
	trustedDevicesAPI: {},
}));

const renderAt = (tab) =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter initialEntries={[`/settings/profile?tab=${tab}`]}>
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

beforeEach(() => {
	vi.clearAllMocks();
	mocks.changePassword.mockResolvedValue({ success: true });
});

describe("Profile password for an account without one", () => {
	it("offers to set a first password without asking for a current one", async () => {
		mocks.user = {
			...baseUser,
			has_password: false,
			can_set_first_password: true,
			portal_linked: true,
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
			expect(mocks.changePassword).toHaveBeenCalledWith("", "a-strong-pass-1"),
		);
		await waitFor(() => expect(mocks.refetchUser).toHaveBeenCalled());
		expect(await screen.findByText(/Password set\./)).toBeInTheDocument();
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
			),
		);
		expect(mocks.refetchUser).not.toHaveBeenCalled();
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

describe("Profile Discord unlink guard", () => {
	const unlinkButton = () => screen.findByRole("button", { name: "Unlink" });

	it("counts client portal sign-in as another way in", async () => {
		mocks.user = {
			...baseUser,
			has_password: false,
			discord_id: "d1",
			portal_linked: true,
		};
		renderAt("connections");
		expect(await unlinkButton()).not.toBeDisabled();
	});

	it("still blocks the unlink when Discord is the only way in", async () => {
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

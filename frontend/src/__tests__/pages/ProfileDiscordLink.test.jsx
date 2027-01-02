import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import Profile from "../../pages/Profile";

const mocks = vi.hoisted(() => ({
	user: {},
	link: vi.fn(),
	logout: vi.fn(),
	refetchUser: vi.fn(),
	tfaStatus: vi.fn(),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: mocks.user,
		logout: mocks.logout,
		refetchUser: mocks.refetchUser,
		updateProfile: vi.fn(),
		changePassword: vi.fn(),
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
	authAPI: {},
	discordAPI: { unlink: vi.fn(), link: mocks.link },
	formatDate: () => "",
	isCorsError: () => false,
	tfaAPI: { status: mocks.tfaStatus },
	trustedDevicesAPI: {},
}));

const STARTED = "discord_link_started_at";
const REAUTH = "discord_link_reauth_at";
const DISCORD_URL = "https://discord.com/oauth2/authorize?state=s1";
const SECRET = "my-own-password";
const CODE = "123456";

const refusal = (status, data = {}, headers = {}) =>
	Object.assign(new Error("refused"), { response: { status, data, headers } });

const Where = () => {
	const { pathname, search } = useLocation();
	return <span data-testid="where">{pathname + search}</span>;
};

const renderAt = (search = "?tab=connections") =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter initialEntries={[`/settings/profile${search}`]}>
				<Profile />
				<Where />
			</MemoryRouter>
		</QueryClientProvider>,
	);

const signedInAs = ({ password = false, twoFactor = false, ...rest }) => {
	mocks.user = { id: "u1", username: "owner", has_password: password, ...rest };
	mocks.tfaStatus.mockResolvedValue({ data: { enabled: twoFactor } });
};

const clickLink = async () =>
	fireEvent.click(await screen.findByRole("button", { name: "Link" }));

const send = async (label, value) => {
	fireEvent.change(await screen.findByLabelText(label), { target: { value } });
	fireEvent.click(screen.getByRole("button", { name: "Continue to Discord" }));
};

const originalLocation = window.location;
let location;

beforeEach(() => {
	vi.clearAllMocks();
	sessionStorage.clear();
	localStorage.clear();
	mocks.link.mockResolvedValue({ data: { url: DISCORD_URL } });
	mocks.logout.mockResolvedValue(undefined);
	location = { ...originalLocation, href: "http://localhost/" };
	Object.defineProperty(window, "location", {
		configurable: true,
		value: location,
	});
});

afterEach(() => {
	Object.defineProperty(window, "location", {
		configurable: true,
		value: originalLocation,
	});
});

describe("Linking Discord asks for what the account has", () => {
	it("asks for the password and sends it once", async () => {
		signedInAs({ password: true });
		renderAt();
		await clickLink();
		const field = await screen.findByLabelText("Current Password");
		expect(screen.getByRole("dialog", { name: "Link Discord" })).toBeVisible();
		expect(field).toHaveFocus();
		expect(field).toHaveAttribute("type", "password");
		expect(field).toHaveAttribute("autocomplete", "current-password");
		expect(mocks.link).not.toHaveBeenCalled();
		await send("Current Password", SECRET);
		await waitFor(() => expect(location.href).toBe(DISCORD_URL));
		expect(mocks.link.mock.calls).toEqual([[{ currentPassword: SECRET }]]);
		await waitFor(() => expect(field).toHaveValue(""));
		expect(sessionStorage.getItem(STARTED)).not.toBeNull();
		expect(
			JSON.stringify({ ...sessionStorage, ...localStorage }),
		).not.toContain(SECRET);
	});

	it("asks for the password and the 2FA code when the account has both", async () => {
		signedInAs({ password: true, twoFactor: true });
		renderAt();
		await clickLink();
		const password = await screen.findByLabelText("Current Password");
		const code = screen.getByLabelText("Authenticator code");
		expect(password).toHaveFocus();
		expect(
			screen.getByText(
				/^Enter your PatchMon password and your two-factor authentication code to link Discord\./,
			),
		).toBeVisible();
		const go = screen.getByRole("button", { name: "Continue to Discord" });
		fireEvent.change(password, { target: { value: SECRET } });
		expect(go).toBeDisabled();
		fireEvent.change(code, { target: { value: CODE } });
		fireEvent.click(go);
		await waitFor(() => expect(location.href).toBe(DISCORD_URL));
		expect(mocks.link.mock.calls).toEqual([
			[{ currentPassword: SECRET, token: CODE }],
		]);
		await waitFor(() => expect(password).toHaveValue(""));
		expect(code).toHaveValue("");
	});

	it.each([
		["invalid_password", "Current Password", "Authenticator code", CODE],
		["invalid_tfa_code", "Authenticator code", "Current Password", SECRET],
	])(
		"after %s only the wrong one has to be typed again",
		async (code, wrong, right, kept) => {
			signedInAs({ password: true, twoFactor: true });
			mocks.link.mockRejectedValueOnce(refusal(400, { code }));
			renderAt();
			await clickLink();
			fireEvent.change(await screen.findByLabelText("Current Password"), {
				target: { value: SECRET },
			});
			await send("Authenticator code", CODE);
			await screen.findByRole("alert");
			await waitFor(() => expect(screen.getByLabelText(wrong)).toHaveValue(""));
			expect(screen.getByLabelText(wrong)).toBeInvalid();
			expect(screen.getByLabelText(wrong)).toHaveFocus();
			expect(screen.getByLabelText(right)).toHaveValue(kept);
			expect(screen.getByLabelText(right)).toBeValid();
		},
	);

	it("asks only for the 2FA code when the account has no password", async () => {
		signedInAs({ oidc_sub: "s1", twoFactor: true });
		renderAt();
		await clickLink();
		const field = await screen.findByLabelText("Authenticator code");
		expect(field).toHaveFocus();
		expect(field).toHaveAttribute("autocomplete", "one-time-code");
		expect(screen.queryByLabelText("Current Password")).toBeNull();
		await send("Authenticator code", ` ${CODE} `);
		await waitFor(() => expect(location.href).toBe(DISCORD_URL));
		expect(mocks.link.mock.calls).toEqual([[{ token: CODE }]]);
		await waitFor(() => expect(field).toHaveValue(""));
	});

	it("goes straight to Discord when the account has neither", async () => {
		signedInAs({});
		renderAt();
		await clickLink();
		await waitFor(() => expect(location.href).toBe(DISCORD_URL));
		expect(mocks.link.mock.calls).toEqual([[{}]]);
		expect(screen.queryByRole("dialog")).toBeNull();
	});

	it.each([
		["tfa_required", { password: true }, "Authenticator code"],
		["password_required", {}, "Current Password"],
	])("follows the server when it answers %s", async (code, user, label) => {
		signedInAs(user);
		mocks.tfaStatus.mockRejectedValue(new Error("offline"));
		mocks.link.mockRejectedValueOnce(refusal(400, { code }));
		renderAt();
		await clickLink();
		if (user.password) await send("Current Password", SECRET);
		const field = await screen.findByLabelText(label);
		await waitFor(() => expect(field).toHaveFocus());
		expect(field).toHaveValue("");
		if (user.password) {
			expect(screen.getByLabelText("Current Password")).toHaveValue(SECRET);
		}
	});

	it("gives focus back to Link on Escape, and forgets what was typed", async () => {
		signedInAs({ password: true });
		renderAt();
		const button = await screen.findByRole("button", { name: "Link" });
		button.focus();
		fireEvent.click(button);
		fireEvent.change(await screen.findByLabelText("Current Password"), {
			target: { value: SECRET },
		});
		fireEvent.keyDown(document, { key: "Escape" });
		expect(screen.queryByRole("dialog")).toBeNull();
		expect(button).toHaveFocus();
		fireEvent.click(button);
		expect(await screen.findByLabelText("Current Password")).toHaveValue("");
	});

	it("is ready again when Back restores the page from Discord", async () => {
		signedInAs({ password: true });
		renderAt();
		await clickLink();
		await send("Current Password", SECRET);
		await waitFor(() => expect(location.href).toBe(DISCORD_URL));
		act(() => {
			window.dispatchEvent(
				Object.assign(new Event("pageshow"), { persisted: true }),
			);
		});
		expect(screen.queryByRole("dialog")).toBeNull();
		expect(sessionStorage.getItem(STARTED)).toBeNull();
		await clickLink();
		expect(await screen.findByLabelText("Current Password")).toBeVisible();
	});
});

describe("Linking Discord refused before Discord", () => {
	it.each([
		[
			{ password: true },
			"Current Password",
			"invalid_password",
			"That password is not correct. Try again.",
		],
		[
			{ twoFactor: true },
			"Authenticator code",
			"invalid_tfa_code",
			"That code is not correct or has already been used. Enter a new one.",
		],
	])(
		"clears a wrong secret and lets the user try again",
		async (user, label, code, text) => {
			signedInAs(user);
			mocks.link.mockRejectedValueOnce(
				refusal(400, { code, error: "server words" }),
			);
			renderAt();
			await clickLink();
			await send(label, CODE);
			expect(await screen.findByRole("alert")).toHaveTextContent(text);
			const field = screen.getByLabelText(label);
			await waitFor(() => expect(field).toHaveValue(""));
			expect(field).toBeInvalid();
			expect(field).toHaveAccessibleDescription(expect.stringContaining(text));
			await waitFor(() => expect(field).toHaveFocus());
			expect(screen.queryByText("server words")).toBeNull();
			expect(sessionStorage.getItem(STARTED)).toBeNull();
			await send(label, "654321");
			await waitFor(() => expect(location.href).toBe(DISCORD_URL));
		},
	);

	it.each([
		[{ password: true }, "Current Password"],
		[{}, null],
	])(
		"offers a new sign-in when the last one is too old",
		async (user, label) => {
			signedInAs(user);
			mocks.link.mockRejectedValue(refusal(403, { code: "reauth_required" }));
			renderAt();
			await clickLink();
			if (label) await send(label, SECRET);
			expect(await screen.findByRole("alert")).toHaveTextContent(
				"For your security, sign in again before you link Discord. This signs you out here, and you come back to this page afterwards.",
			);
			const again = screen.getByRole("button", { name: "Sign in again" });
			await waitFor(() => expect(again).toHaveFocus());
			fireEvent.click(again);
			await waitFor(() =>
				expect(sessionStorage.getItem(REAUTH)).not.toBeNull(),
			);
			expect(mocks.logout).toHaveBeenCalledTimes(1);
		},
	);

	it.each([
		[
			"locked password",
			refusal(429, { remaining_seconds: 540 }, { "retry-after": "540" }),
			"Too many attempts. Try again in 9 minutes.",
		],
		[
			"locked 2FA",
			refusal(429, { code: "rate_limited" }),
			"Too many attempts. Try again in a few minutes.",
		],
		[
			"unavailable",
			refusal(503, { code: "temporarily_unavailable" }),
			"Discord cannot be linked at the moment. Try again shortly.",
		],
		[
			"no answer",
			new Error("Network Error"),
			"Discord cannot be linked at the moment. Try again shortly.",
		],
		[
			"Discord off",
			refusal(400, { error: "Discord authentication is not enabled" }),
			"Discord sign-in is not turned on here, so Discord cannot be linked. Ask an administrator.",
		],
		[
			"session ended",
			refusal(401, { code: "session_ended" }),
			"Discord was not linked, because your session has ended. Sign in again, then link Discord from your profile.",
		],
	])("explains: %s", async (_name, error, text) => {
		signedInAs({ password: true });
		mocks.link.mockRejectedValue(error);
		renderAt();
		await clickLink();
		await send("Current Password", SECRET);
		expect(await screen.findByRole("alert")).toHaveTextContent(text);
		await waitFor(() =>
			expect(screen.getByLabelText("Current Password")).toHaveValue(""),
		);
		expect(sessionStorage.getItem(STARTED) !== null).toBe(
			error.response?.status === 401,
		);
	});

	it("reloads the profile after saying Discord is already linked", async () => {
		signedInAs({});
		mocks.link.mockRejectedValue(refusal(409, { code: "discord_linked" }));
		renderAt();
		await clickLink();
		const dialog = await screen.findByRole("dialog");
		expect(within(dialog).getByRole("alert")).toHaveTextContent(
			"Your account already has a Discord account linked. Unlink it first, then link the other one.",
		);
		expect(mocks.refetchUser).not.toHaveBeenCalled();
		fireEvent.click(within(dialog).getByText("Close"));
		expect(mocks.refetchUser).toHaveBeenCalledTimes(1);
	});

	it.each([
		["https://main.example.test", true],
		["javascript:alert(1)", false],
	])("points to the main address: %s", async (address, linked) => {
		signedInAs({});
		mocks.link.mockRejectedValue(
			refusal(409, { code: "use_other_address", address }),
		);
		renderAt();
		await clickLink();
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"Discord can only be linked at this PatchMon's main address. Open that address, sign in there if asked, and link Discord from your profile.",
		);
		const link = screen.queryByRole("link", { name: address });
		if (linked) {
			expect(link).toHaveAttribute(
				"href",
				`${address}/settings/profile?tab=connections`,
			);
		} else {
			expect(link).toBeNull();
		}
	});
});

describe("Coming back from Discord", () => {
	it.each([
		["true", "", "Discord account linked successfully!"],
		[
			"false",
			"already_linked",
			"That Discord account is linked to another PatchMon user. Use a different Discord account, or unlink it from the other user first.",
		],
		[
			"false",
			"unlink_first",
			"Your account already has a Discord account linked. Unlink it first, then link the other one.",
		],
		[
			"false",
			"session_ended",
			"Discord was not linked, because the session that started it has ended. Link it again.",
		],
		[
			"false",
			"not_finished",
			"Discord was not linked. It was cancelled, took too long or could not be confirmed. Try again.",
		],
		["false", "", "Discord was not linked. Try again shortly."],
		["false", "constructor", "Discord was not linked. Try again shortly."],
		["false", "Call+0123", "Discord was not linked. Try again shortly."],
	])("discord_linked=%s error=%s", async (linked, error, text) => {
		signedInAs({ password: true });
		sessionStorage.setItem(STARTED, String(Date.now()));
		renderAt(`?discord_linked=${linked}${error ? `&error=${error}` : ""}`);
		expect(
			await screen.findByRole(linked === "true" ? "status" : "alert"),
		).toHaveTextContent(text);
		expect(screen.queryByText(/Call 0123/)).toBeNull();
		expect(
			screen.getByRole("heading", { name: "Connected Accounts" }),
		).toBeVisible();
		expect(screen.getByTestId("where")).toHaveTextContent(
			/^\/settings\/profile\?tab=connections$/,
		);
		expect(sessionStorage.getItem(STARTED)).toBeNull();
	});
});

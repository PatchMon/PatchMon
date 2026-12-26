import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import Profile from "../../pages/Profile";

const mocks = vi.hoisted(() => ({
	user: {},
	regenerate: vi.fn(),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: mocks.user,
		updateProfile: vi.fn(),
		changePassword: vi.fn(),
		refetchUser: vi.fn(),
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
	discordAPI: {},
	formatDate: () => "",
	isCorsError: () => false,
	tfaAPI: {
		status: () => Promise.resolve({ data: { enabled: true } }),
		regenerateBackupCodes: mocks.regenerate,
	},
	trustedDevicesAPI: {},
}));

const CODES = ["AAAAA1", "BBBBB2"];

const open = async (user) => {
	mocks.user = { id: "u1", username: "owner", ...user };
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter initialEntries={["/settings/profile?tab=tfa"]}>
				<Profile />
			</MemoryRouter>
		</QueryClientProvider>,
	);
	fireEvent.click(
		await screen.findByRole("button", { name: "Regenerate Codes" }),
	);
	expect(mocks.regenerate).not.toHaveBeenCalled();
};

const submit = (field, value) => {
	fireEvent.change(field, { target: { value } });
	fireEvent.click(screen.getByRole("button", { name: "Regenerate Codes" }));
};

describe("Regenerating backup codes", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		mocks.regenerate.mockResolvedValue({ data: { backupCodes: CODES } });
	});

	it.each([
		["Current Password", "password", "password", { has_password: true }],
		["Authenticator code", "token", "text", { has_password: false }],
	])(
		"asks for the %s and then shows the codes",
		async (label, param, type, user) => {
			await open(user);
			const field = await screen.findByLabelText(label);
			expect(field).toHaveAttribute("type", type);
			expect(
				screen.getByRole("button", { name: "Regenerate Codes" }),
			).toBeDisabled();
			submit(field, " 123456 ");
			expect(await screen.findByText("AAAAA1")).toBeVisible();
			expect(screen.getByText("BBBBB2")).toBeVisible();
			expect(mocks.regenerate.mock.calls).toEqual([[{ [param]: "123456" }]]);
		},
	);

	it("says why it was refused, and clears what was typed", async () => {
		mocks.regenerate.mockRejectedValueOnce({
			response: { status: 401, data: { error: "Invalid password" } },
		});
		await open({ has_password: true });
		const field = await screen.findByLabelText("Current Password");
		submit(field, "guess");
		expect(await screen.findByText("Invalid password")).toBeVisible();
		await waitFor(() => expect(field).toHaveValue(""));
		submit(field, "right");
		expect(await screen.findByText("AAAAA1")).toBeVisible();
	});

	it("says how long to wait after too many attempts", async () => {
		mocks.regenerate.mockRejectedValueOnce({
			response: {
				status: 429,
				data: { message: "Too many requests. Try again later." },
				headers: { "retry-after": "540" },
			},
		});
		await open({ has_password: true });
		submit(await screen.findByLabelText("Current Password"), "guess");
		expect(
			await screen.findByText("Too many attempts. Try again in 9 minutes."),
		).toBeVisible();
	});

	it("keeps the current codes on Cancel", async () => {
		await open({ has_password: true });
		fireEvent.change(await screen.findByLabelText("Current Password"), {
			target: { value: "typed" },
		});
		fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
		fireEvent.click(
			await screen.findByRole("button", { name: "Regenerate Codes" }),
		);
		expect(await screen.findByLabelText("Current Password")).toHaveValue("");
		expect(mocks.regenerate).not.toHaveBeenCalled();
	});
});

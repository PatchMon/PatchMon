import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import FirstTimeWizard from "../../components/FirstTimeWizard";
import { licenseAPI } from "../../utils/api";

const auth = vi.hoisted(() => ({
	setAuthState: vi.fn(),
	completeFirstTimeWizard: vi.fn(),
}));
vi.mock("../../contexts/AuthContext", () => ({ useAuth: () => auth }));
vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: {} }),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isDark: false, isGlass: false }),
	useThemeOptional: () => null,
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
vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	settingsAPI: {
		update: vi.fn(() => Promise.resolve({ data: {} })),
		getCurrentUrl: vi.fn(() =>
			Promise.resolve({ data: { server_url: "https://pm.example.invalid" } }),
		),
	},
	authAPI: { subscribeNewsletter: vi.fn(() => Promise.resolve({})) },
	licenseAPI: { getStatus: vi.fn(), getEntitlements: vi.fn() },
}));

const Where = () => <span data-testid="where">{useLocation().pathname}</span>;

const mockFetch = (adminMode) => {
	global.fetch = vi.fn((url) => {
		if (String(url).includes("login-settings")) {
			return Promise.resolve({
				ok: true,
				json: () =>
					Promise.resolve({ show_newsletter: false, admin_mode: adminMode }),
			});
		}
		return Promise.resolve({
			ok: true,
			json: () =>
				Promise.resolve({ token: "t", user: { id: "u1", role: "superadmin" } }),
		});
	});
};

const walkToFinish = async () => {
	render(
		<QueryClientProvider client={new QueryClient()}>
			<MemoryRouter initialEntries={["/setup"]}>
				<FirstTimeWizard />
				<Where />
			</MemoryRouter>
		</QueryClientProvider>,
	);
	for (const [label, value] of [
		[/^First Name/, "Ada"],
		[/^Last Name/, "Lovelace"],
		[/^Username/, "adalovelace"],
		[/^Email Address/, "ada@example.invalid"],
		[/^Password/, "Str0ng!Passw0rd#"],
		[/^Confirm Password/, "Str0ng!Passw0rd#"],
	]) {
		fireEvent.change(screen.getByLabelText(label), { target: { value } });
	}
	fireEvent.click(screen.getByRole("button", { name: "Next" }));
	await waitFor(() =>
		expect(screen.getByRole("button", { name: "Next" })).toBeEnabled(),
	);
	fireEvent.click(
		await screen.findByRole("button", { name: /Skip \(I.ll do it later\)/ }),
	);
};

describe("first-time wizard Activate step", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		licenseAPI.getStatus.mockResolvedValue({
			data: {
				state: "unlicensed",
				managed: false,
				install: { install_id: "inst-1" },
				seats: { active_hosts_30d: 0, macos_agents: 0 },
			},
		});
		licenseAPI.getEntitlements.mockResolvedValue({ data: { cloud: false } });
	});

	it("goes from the last step to Activate on a self-hosted install", async () => {
		mockFetch(false);
		await walkToFinish();
		fireEvent.click(await screen.findByRole("button", { name: "Next" }));
		fireEvent.click(await screen.findByRole("button", { name: "Continue" }));
		expect(
			await screen.findByRole("heading", { name: "Activate PatchMon" }),
		).toBeInTheDocument();
		expect(screen.getByText("Step 5 of 5: Activate")).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: /Access Dashboard/ }),
		).toBeNull();
		expect(auth.setAuthState).toHaveBeenCalledWith("t", expect.anything(), {
			keepWizardVisible: true,
		});
		expect(screen.getByTestId("where")).toHaveTextContent("/setup");
		fireEvent.click(screen.getByRole("button", { name: "Skip" }));
		expect(auth.completeFirstTimeWizard).toHaveBeenCalled();
		expect(screen.getByTestId("where")).toHaveTextContent(/^\/$/);
	});

	it("goes straight to the dashboard in admin mode", async () => {
		mockFetch(true);
		await walkToFinish();
		fireEvent.click(
			await screen.findByRole("button", { name: "Access Dashboard" }),
		);
		await waitFor(() =>
			expect(screen.getByTestId("where")).toHaveTextContent(/^\/$/),
		);
		expect(
			screen.queryByRole("heading", { name: "Activate PatchMon" }),
		).toBeNull();
		expect(licenseAPI.getStatus).not.toHaveBeenCalled();
	});
});

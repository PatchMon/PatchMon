import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import Integrations from "../../pages/settings/Integrations";

const state = vi.hoisted(() => ({
	macAgents: "unlicensed",
	perms: {},
	navigate: null,
	info: null,
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		entitlements: { ui: { mac_agents: state.macAgents } },
		canManageLicense: () => Boolean(state.perms.can_manage_license),
		hasPermission: (p) => Boolean(state.perms[p]),
	}),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: { admin_mode: false } }),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({
		info: state.info,
		success: vi.fn(),
		error: vi.fn(),
		warning: vi.fn(),
	}),
}));
vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => vi.fn(() => Promise.resolve(true)),
}));
vi.mock("react-router-dom", async (importOriginal) => ({
	...(await importOriginal()),
	useNavigate: () => state.navigate,
}));
vi.mock("../../components/macos/lazy", () => ({
	MacOSProfileDownload: () => <div data-testid="mac-profile-download" />,
}));
vi.mock("../../utils/api", () => {
	const token = {
		id: "t1",
		token_name: "Macs",
		token_key: "key-1",
		is_active: true,
		max_hosts_per_day: 10,
		hosts_created_today: 0,
		metadata: { integration_type: "direct-host" },
	};
	const get = vi.fn((url) =>
		Promise.resolve({
			data: url === "/auto-enrollment/tokens" ? [token] : [],
		}),
	);
	return {
		default: { get, post: vi.fn(), patch: vi.fn(), delete: vi.fn() },
		dashboardAPI: { getHosts: vi.fn(() => Promise.resolve({ data: [] })) },
		formatDate: (d) => String(d),
		settingsAPI: {
			get: vi.fn(() => Promise.resolve({ data: {} })),
			getServerUrl: vi.fn(() =>
				Promise.resolve({
					data: { server_url: "https://patchmon.example.com" },
				}),
			),
		},
	};
});

const renderPage = () =>
	render(
		<QueryClientProvider client={new QueryClient()}>
			<MemoryRouter
				initialEntries={["/settings/integrations?tab=auto-enrollment-direct"]}
			>
				<Integrations />
			</MemoryRouter>
		</QueryClientProvider>,
	);

const profileButton = () =>
	screen.findByRole("button", { name: /macOS profile/ });

describe("Integrations macOS profile licence", () => {
	beforeEach(() => {
		state.macAgents = "unlicensed";
		state.perms = {};
		state.navigate = vi.fn();
		state.info = vi.fn();
	});

	it("marks the profile No licence and sends licence managers to Licence settings", async () => {
		state.perms = { can_manage_license: true };
		renderPage();
		const button = await profileButton();
		expect(button).toHaveTextContent("No licence");
		fireEvent.click(button);
		expect(state.navigate).toHaveBeenCalledWith("/settings/licence");
		expect(screen.queryByTestId("mac-profile-download")).toBeNull();
	});

	it("shows a message to users who cannot add a licence", async () => {
		renderPage();
		fireEvent.click(await profileButton());
		expect(state.info).toHaveBeenCalledWith(
			"macOS agents need a licence. Ask an administrator to add one.",
		);
		expect(screen.queryByTestId("mac-profile-download")).toBeNull();
	});

	it("opens the profile download when licensed", async () => {
		state.macAgents = "licensed";
		renderPage();
		const button = await profileButton();
		expect(button).not.toHaveTextContent("No licence");
		fireEvent.click(button);
		expect(state.navigate).not.toHaveBeenCalled();
		expect(
			await screen.findByTestId("mac-profile-download"),
		).toBeInTheDocument();
	});
});

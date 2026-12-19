import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import CredentialsModal from "../../pages/hostdetail/CredentialsModal";

const state = vi.hoisted(() => ({
	macAgents: "unlicensed",
	perms: {},
	adminMode: false,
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
	useSettings: () => ({ settings: { admin_mode: state.adminMode } }),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ info: state.info }),
}));
vi.mock("react-router-dom", async (importOriginal) => ({
	...(await importOriginal()),
	useNavigate: () => state.navigate,
}));
vi.mock("../../components/macos/lazy", () => ({
	MacOSPackageInstall: () => <div data-testid="mac-package-install" />,
	OptionToggle: () => <div data-testid="mac-option-toggle" />,
}));
vi.mock("../../utils/api", () => ({
	adminHostsAPI: { regenerateCredentials: vi.fn() },
	dashboardAPI: { getHostDetail: vi.fn() },
	formatDate: (d) => String(d),
	settingsAPI: {
		get: vi.fn(() => Promise.resolve({ data: {} })),
		getServerUrl: vi.fn(() =>
			Promise.resolve({ data: { server_url: "https://patchmon.example.com" } }),
		),
	},
}));

const host = {
	id: "host-1",
	api_id: "api-1",
	friendly_name: "mac-01",
	expected_platform: "macos",
};

const installCommand = () =>
	screen.queryAllByRole("textbox").find((el) => /install/.test(el.value ?? ""));

const renderModal = (onClose = vi.fn(), target = host) => {
	render(
		<QueryClientProvider client={new QueryClient()}>
			<MemoryRouter>
				<CredentialsModal
					host={target}
					isOpen
					onClose={onClose}
					plaintextApiKey="key-1"
				/>
			</MemoryRouter>
		</QueryClientProvider>,
	);
	return onClose;
};

describe("CredentialsModal macOS licence", () => {
	beforeEach(() => {
		state.macAgents = "unlicensed";
		state.perms = {};
		state.adminMode = false;
		state.navigate = vi.fn();
		state.info = vi.fn();
	});

	it("shows No licence instead of the installer and sends Cloud licence managers to Licence settings", () => {
		state.adminMode = true;
		state.perms = { can_manage_billing: true, can_manage_license: true };
		const onClose = renderModal();
		expect(screen.getAllByText("No licence")).toHaveLength(1);
		expect(screen.queryByText("One-Line Installation")).toBeNull();
		expect(screen.queryByTestId("mac-package-install")).toBeNull();
		expect(screen.queryByTestId("mac-option-toggle")).toBeNull();
		expect(installCommand()).toBeUndefined();
		fireEvent.click(
			screen.getByRole("button", { name: /Open Licence settings/ }),
		);
		expect(state.navigate).toHaveBeenCalledWith("/settings/licence");
		expect(onClose).toHaveBeenCalled();
	});

	it("tells users without licence rights to ask an administrator", () => {
		renderModal();
		expect(
			screen.getByText(
				"macOS agents need a licence. Ask an administrator to add one.",
			),
		).toBeInTheDocument();
		expect(installCommand()).toBeUndefined();
		expect(screen.queryByRole("button", { name: /Open/ })).toBeNull();
		expect(screen.queryByTestId("mac-package-install")).toBeNull();
	});

	it("shows the installer when licensed", () => {
		state.macAgents = "licensed";
		renderModal();
		expect(screen.queryByText("No licence")).toBeNull();
		expect(screen.getByTestId("mac-package-install")).toBeInTheDocument();
		expect(installCommand()).toBeDefined();
	});

	it("leaves the install command alone for other hosts", () => {
		renderModal(vi.fn(), {
			id: "host-2",
			api_id: "api-2",
			friendly_name: "web-01",
			expected_platform: "linux",
		});
		expect(screen.queryByText("No licence")).toBeNull();
		expect(installCommand()).toBeDefined();
	});
});

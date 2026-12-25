import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import AddHostWizard, {
	installShellCommand,
} from "../../components/AddHostWizard";
import { adminHostsAPI } from "../../utils/api";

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
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: { admin_mode: false } }),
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
	adminHostsAPI: {
		create: vi.fn(() =>
			Promise.resolve({
				data: {
					hostId: "host-1",
					apiId: "api-1",
					friendlyName: "mac-01",
					apiKey: "key-1",
				},
			}),
		),
	},
	dashboardAPI: { getHostDetail: vi.fn() },
	hostGroupsAPI: { list: vi.fn(() => Promise.resolve({ data: [] })) },
	settingsAPI: {
		get: vi.fn(() => Promise.resolve({ data: {} })),
		getServerUrl: vi.fn(() =>
			Promise.resolve({ data: { server_url: "https://patchmon.example.com" } }),
		),
		checkServerUrlCors: vi.fn(() =>
			Promise.resolve({ data: { allowed: true } }),
		),
	},
}));

const renderWizard = (onClose = vi.fn()) => {
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<AddHostWizard isOpen onClose={onClose} />
			</MemoryRouter>
		</QueryClientProvider>,
	);
	return onClose;
};

const macOption = () => screen.getByRole("button", { name: /macOS/ });

describe("AddHostWizard macOS licence", () => {
	beforeEach(() => {
		state.macAgents = "unlicensed";
		state.perms = {};
		state.navigate = vi.fn();
		state.info = vi.fn();
	});

	it("marks macOS No licence and sends licence managers to Licence settings", () => {
		state.perms = { can_manage_license: true };
		const onClose = renderWizard();
		expect(within(macOption()).getByText("No licence")).toBeInTheDocument();
		fireEvent.click(macOption());
		expect(state.navigate).toHaveBeenCalledWith("/settings/licence");
		expect(onClose).toHaveBeenCalled();
		expect(screen.queryByTestId("mac-package-install")).toBeNull();
	});

	it("keeps the wizard open with a message for users who cannot add a licence", () => {
		const onClose = renderWizard();
		fireEvent.click(macOption());
		expect(state.info).toHaveBeenCalledWith(
			"macOS agents need a licence. Ask an administrator to add one.",
		);
		expect(state.navigate).not.toHaveBeenCalled();
		expect(onClose).not.toHaveBeenCalled();
		fireEvent.click(screen.getByRole("button", { name: "Next" }));
		fireEvent.change(screen.getByPlaceholderText("server.example.com"), {
			target: { value: "web-01" },
		});
		fireEvent.click(screen.getByRole("button", { name: "Next" }));
		expect(screen.queryByTestId("mac-package-install")).toBeNull();
	});

	it("starts the Mac flow when licensed", async () => {
		state.macAgents = "licensed";
		renderWizard();
		expect(within(macOption()).queryByText("No licence")).toBeNull();
		fireEvent.click(macOption());
		expect(state.navigate).not.toHaveBeenCalled();
		fireEvent.click(screen.getByRole("button", { name: "Next" }));
		fireEvent.change(screen.getByPlaceholderText("server.example.com"), {
			target: { value: "mac-01" },
		});
		fireEvent.click(screen.getByRole("button", { name: "Next" }));
		expect(
			await screen.findByTestId("mac-package-install"),
		).toBeInTheDocument();
	});
});

describe("AddHostWizard Proxmox", () => {
	it("creates a Linux host and gives a command without sudo", async () => {
		renderWizard();
		fireEvent.click(screen.getByRole("button", { name: "Proxmox" }));
		fireEvent.click(screen.getByRole("button", { name: "Next" }));
		fireEvent.change(screen.getByPlaceholderText("server.example.com"), {
			target: { value: "pve-01" },
		});
		fireEvent.click(screen.getByRole("button", { name: "Next" }));
		expect(
			await screen.findByText(/Run this command on your/),
		).toHaveTextContent(
			"Run this command on your Proxmox host to install the agent, as root.",
		);
		expect(adminHostsAPI.create).toHaveBeenLastCalledWith(
			expect.objectContaining({ expected_platform: "linux" }),
		);
		expect(
			installShellCommand({ platform: "proxmox", allowReboot: true }),
		).toBe("env PATCHMON_ALLOW_REBOOT=1 sh");
	});
});

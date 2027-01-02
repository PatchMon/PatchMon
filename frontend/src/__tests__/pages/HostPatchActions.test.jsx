import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const { getAll, wizardProps } = vi.hoisted(() => ({
	getAll: vi.fn(),
	wizardProps: { current: null },
}));

vi.mock("../../utils/api", () => ({
	packagesAPI: { getAll },
}));

vi.mock("../../components/PatchWizard", () => ({
	default: (props) => {
		wizardProps.current = props;
		return <div data-testid="patch-wizard" />;
	},
}));

import HostPatchActions from "../../pages/hostdetail/HostPatchActions";

const linuxHost = {
	friendly_name: "web-01",
	hostname: "web-01.lan",
	os_type: "Ubuntu",
	package_manager: "apt",
	stats: { security_updates: 2, outdated_packages: 5 },
};

const pkg = (name, row = {}) => ({
	name,
	packageHosts: [{ hostId: "h1", needsUpdate: true, ...row }],
});

const renderActions = (props = {}) => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={queryClient}>
			<HostPatchActions
				host={linuxHost}
				hostId="h1"
				connected
				onPatchAll={vi.fn()}
				onPatchSuccess={vi.fn()}
				{...props}
			/>
		</QueryClientProvider>,
	);
};

const securityButton = () =>
	screen.getByRole("button", { name: /Patch security updates/ });
const patchAllButton = () =>
	screen.getByRole("button", { name: /Patch all updates/ });

beforeEach(() => {
	getAll.mockReset();
	wizardProps.current = null;
	getAll.mockResolvedValue({
		data: {
			packages: [pkg("openssl"), pkg("libssl3")],
			pagination: { pages: 1 },
		},
	});
});

const openWizard = async () => {
	fireEvent.click(securityButton());
	await waitFor(() => expect(wizardProps.current).not.toBeNull());
	return wizardProps.current;
};

describe("Patch all on a Windows host", () => {
	const windowsHost = (patch_all, outdated_packages, security = 0) => ({
		...linuxHost,
		os_type: "Windows 11",
		stats: { security_updates: security, outdated_packages },
		patch_all,
	});
	const show = (host, { canViewPackages = true, connected = true } = {}) =>
		render(
			<QueryClientProvider client={new QueryClient()}>
				<MemoryRouter>
					<HostPatchActions
						host={host}
						hostId="h1"
						connected={connected}
						onPatchAll={vi.fn()}
						canViewPackages={canViewPackages}
					/>
				</MemoryRouter>
			</QueryClientProvider>,
		);
	const driver = { left_out: { driver: 1 } };

	it("counts only what it takes and links to the rest", () => {
		show(windowsHost({ updates: 4, apps: 2, ...driver }, 7));
		expect(patchAllButton()).toHaveTextContent("Patch all updates (6)");
		expect(patchAllButton()).toBeEnabled();
		expect(screen.getByText("0 security, 7 in total")).toBeInTheDocument();
		expect(screen.getByTestId("patch-all-left-out")).toHaveTextContent(
			"1 driver update isn't included. Choose it with Patch selected.",
		);
		expect(
			screen.getByRole("link", { name: "Choose it with Patch selected." }),
		).toHaveAttribute(
			"href",
			"/packages?host=h1&filter=outdated&select=driver",
		);
	});

	it("stays on, with a hint, when only such updates are left", () => {
		show(windowsHost({ updates: 0, apps: 0, ...driver }, 1));
		expect(patchAllButton()).toBeEnabled();
		expect(patchAllButton()).toHaveTextContent("Patch all updates (0)");
		expect(patchAllButton()).toHaveAccessibleDescription(
			/This host is up to date with Patch all\./,
		);
	});

	it("does not call the host up to date while a security update waits", () => {
		show(windowsHost({ updates: 0, apps: 0, left_out: { optional: 1 } }, 1, 1));
		expect(patchAllButton()).toBeEnabled();
		expect(patchAllButton()).toHaveAccessibleDescription(
			"Patch all installs none of the waiting updates; 1 is a security update. Choose it with Patch selected.",
		);
		expect(screen.queryByText(/up to date/)).toBeNull();
	});

	it("says nothing about being up to date while the agent is offline", () => {
		show(windowsHost({ updates: 0, apps: 0, ...driver }, 1), {
			connected: false,
		});
		expect(patchAllButton()).toBeDisabled();
		expect(screen.queryByText(/up to date/)).toBeNull();
	});

	it("gives no link to a user who cannot open the packages", () => {
		show(windowsHost({ updates: 1, apps: 0, ...driver }, 2), {
			canViewPackages: false,
		});
		expect(screen.getByTestId("patch-all-left-out")).toHaveTextContent(
			"1 driver update isn't included.",
		);
		expect(screen.queryByRole("link")).toBeNull();
	});
});

describe("HostPatchActions", () => {
	it("loads nothing until the security action is used", () => {
		renderActions();
		expect(securityButton()).toBeEnabled();
		expect(securityButton()).toHaveTextContent("Patch security updates (2)");
		expect(getAll).not.toHaveBeenCalled();
	});

	it("opens the patch wizard for this host with its security packages selected", async () => {
		renderActions();
		const props = await openWizard();
		expect(getAll).toHaveBeenCalledWith(
			expect.objectContaining({ host: "h1", isSecurityUpdate: "true" }),
		);
		expect(props.patchType).toBe("patch_package");
		expect(props.lockHosts).toBe(true);
		expect(props.packageNames).toEqual(["openssl", "libssl3"]);
		expect(props.presetHosts).toEqual([
			expect.objectContaining({ id: "h1", friendly_name: "web-01" }),
		]);
		expect(props.packageMeta).toBeUndefined();
		expect(props.notice).toBeUndefined();
	});

	it("reads every page of security packages", async () => {
		getAll
			.mockResolvedValueOnce({
				data: { packages: [pkg("a")], pagination: { pages: 2 } },
			})
			.mockResolvedValueOnce({
				data: { packages: [pkg("b")], pagination: { pages: 2 } },
			});
		renderActions();
		const props = await openWizard();
		expect(getAll).toHaveBeenCalledTimes(2);
		expect(getAll.mock.calls[1][0].page).toBe(2);
		expect(props.packageNames).toEqual(["a", "b"]);
	});

	it("disables the action with a reason when the packages cannot be loaded", async () => {
		getAll.mockRejectedValue(new Error("403"));
		renderActions();
		fireEvent.click(securityButton());
		await screen.findByText("Could not load this host's security updates.");
		expect(wizardProps.current).toBeNull();
		getAll.mockResolvedValue({
			data: { packages: [pkg("openssl")], pagination: { pages: 1 } },
		});
		const props = await openWizard();
		expect(props.packageNames).toEqual(["openssl"]);
	});

	it("forgets an empty result when the host reports new security updates", async () => {
		getAll.mockResolvedValue({
			data: { packages: [], pagination: { pages: 1 } },
		});
		const { rerender } = renderActions();
		fireEvent.click(securityButton());
		await waitFor(() => expect(securityButton()).toBeDisabled());
		const queryClient = new QueryClient();
		rerender(
			<QueryClientProvider client={queryClient}>
				<HostPatchActions
					host={{
						...linuxHost,
						stats: { security_updates: 3, outdated_packages: 5 },
					}}
					hostId="h1"
					connected
					onPatchAll={vi.fn()}
				/>
			</QueryClientProvider>,
		);
		expect(securityButton()).toBeEnabled();
		expect(securityButton()).toHaveTextContent("Patch security updates (3)");
	});

	it("passes Patch all through to the host's existing wizard", () => {
		const onPatchAll = vi.fn();
		renderActions({ onPatchAll });
		fireEvent.click(patchAllButton());
		expect(onPatchAll).toHaveBeenCalledTimes(1);
		expect(patchAllButton()).toHaveTextContent("Patch all updates (5)");
	});

	it("disables both actions with a reason while the agent is offline", () => {
		renderActions({ connected: false });
		expect(securityButton()).toBeDisabled();
		expect(patchAllButton()).toBeDisabled();
		expect(
			screen.getByText("Agent must be connected to patch"),
		).toBeInTheDocument();
	});

	it("disables both actions when nothing is pending", () => {
		renderActions({
			host: {
				...linuxHost,
				stats: { security_updates: 0, outdated_packages: 0 },
			},
		});
		expect(securityButton()).toBeDisabled();
		expect(patchAllButton()).toBeDisabled();
		expect(
			screen.getByText(
				/No security updates are pending on this host\. No updates are pending on this host\./,
			),
		).toBeInTheDocument();
	});

	it("refuses selected-package patching on Arch hosts but keeps Patch all", () => {
		renderActions({ host: { ...linuxHost, package_manager: "pacman" } });
		expect(securityButton()).toBeDisabled();
		expect(patchAllButton()).toBeEnabled();
		expect(screen.getByText(/does not support partial upgrades/)).toBeVisible();
	});

	it("offers only patchable Windows updates and passes their sources", async () => {
		getAll.mockResolvedValue({
			data: {
				packages: [
					pkg("KB5001", { patchSource: "wua", wuaGuid: "g1" }),
					pkg("Old.App", { patchable: false, notPatchableReason: "x" }),
				],
				pagination: { pages: 1 },
			},
		});
		renderActions({
			host: { ...linuxHost, os_type: "Windows", package_manager: "" },
		});
		const props = await openWizard();
		expect(props.packageNames).toEqual(["KB5001"]);
		expect(props.packageMeta).toEqual({
			KB5001: { source: "wua", featureUpgrade: false },
		});
	});

	it("explains when no pending Windows security update can be patched", async () => {
		getAll.mockResolvedValue({
			data: {
				packages: [pkg("Old.App", { patchable: false })],
				pagination: { pages: 1 },
			},
		});
		renderActions({
			host: { ...linuxHost, os_type: "Windows", package_manager: "" },
		});
		fireEvent.click(securityButton());
		await screen.findByText(/None of the pending security updates/);
		expect(wizardProps.current).toBeNull();
	});

	it("adds the App Store notice when a selected Mac update comes from the App Store", async () => {
		getAll.mockResolvedValue({
			data: {
				packages: [pkg("Xcode", { osType: "macOS", category: "app-store" })],
				pagination: { pages: 1 },
			},
		});
		renderActions({
			host: { ...linuxHost, os_type: "macOS", package_manager: "brew" },
		});
		const props = await openWizard();
		expect(props.notice).toMatch(/App Store updates are applied only/);
	});
});

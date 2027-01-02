import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import AddHostWizard from "../../components/AddHostWizard";

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ canManageLicense: () => false }),
}));
vi.mock("../../ee/macos/useMacLicenceGate", () => ({
	useMacLicenceGate: () => ({
		locked: false,
		destination: null,
		redirect: vi.fn(),
	}),
}));
vi.mock("../../utils/api", () => ({
	adminHostsAPI: { create: vi.fn() },
	dashboardAPI: { getHostDetail: vi.fn() },
	hostGroupsAPI: { list: vi.fn(() => Promise.resolve({ data: [] })) },
	settingsAPI: {
		get: vi.fn(() => Promise.resolve({ data: {} })),
		getServerUrl: vi.fn(() =>
			Promise.resolve({ data: { server_url: "https://patchmon.example.com" } }),
		),
		checkServerUrlCors: vi.fn(() => Promise.resolve({ data: {} })),
	},
}));

const renderWizard = (onClose) =>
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

describe("AddHostWizard keyboard", () => {
	it("closes on Escape", () => {
		const onClose = vi.fn();
		renderWizard(onClose);
		fireEvent.keyDown(document.activeElement, { key: "Escape" });
		expect(onClose).toHaveBeenCalledTimes(1);
	});

	it("opens as a labelled modal dialog without focusing the close button", () => {
		renderWizard(vi.fn());
		expect(
			screen.getByRole("dialog", { name: "Add New Host" }),
		).toHaveAttribute("aria-modal", "true");
		expect(screen.getByRole("button", { name: "Close" })).not.toHaveFocus();
	});
});

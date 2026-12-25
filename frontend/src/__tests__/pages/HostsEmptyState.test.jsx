import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ToastProvider } from "../../contexts/ToastContext";
import Hosts from "../../pages/Hosts";
import { DESKTOP_WIDTH, setViewport } from "../viewport";

vi.setConfig({ testTimeout: 15000 });

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));

vi.mock("../../ee/macos/useMacLicenceGate", () => ({
	useMacLicenceGate: () => ({
		locked: false,
		destination: null,
		redirect: vi.fn(),
	}),
}));
const { auth } = vi.hoisted(() => ({ auth: { manage: true } }));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		canViewHosts: () => true,
		canViewPackages: () => true,
		canManagePatching: () => true,
		canRebootHosts: () => true,
		canManageHosts: () => auth.manage,
	}),
}));

vi.mock("../../components/AddHostWizard", () => ({
	default: ({ isOpen }) =>
		isOpen ? <div role="dialog" aria-label="Add New Host" /> : null,
}));

vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	const ok = (data) => vi.fn(() => Promise.resolve({ data }));
	return {
		...actual,
		dashboardAPI: {
			getHosts: ok({
				items: [],
				total: 0,
				limit: 50,
				offset: 0,
			}),
			getHostFilterOptions: ok({
				osDistribution: [
					{ os_type: "Ubuntu", os_version: "22.04" },
					{ os_type: "Ubuntu", os_version: "24.04" },
				],
			}),
			getHostCounts: ok({ total: 0 }),
			getWsStatusSummary: ok({}),
		},
		hostGroupsAPI: {
			list: ok([
				{ id: "g1", name: "Web" },
				{ id: "g2", name: "DB" },
			]),
		},
		settingsAPI: { getPublic: ok({}), get: ok({}), update: ok({}) },
		userPreferencesAPI: { get: ok({}), update: ok({}) },
		alertsAPI: { getAlertConfigByType: ok({ data: {} }) },
		adminHostsAPI: {},
	};
});

const renderAt = (entry) => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={queryClient}>
			<ToastProvider>
				<MemoryRouter initialEntries={[entry]}>
					<Hosts />
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);
};

beforeEach(() => {
	auth.manage = true;
	setViewport(DESKTOP_WIDTH);
	localStorage.clear();
	vi.stubGlobal(
		"fetch",
		vi.fn(() =>
			Promise.resolve({ ok: true, json: () => Promise.resolve({ data: {} }) }),
		),
	);
});

afterEach(() => {
	vi.unstubAllGlobals();
});

describe("Hosts empty state", () => {
	it("offers Add Host inside the empty state", async () => {
		renderAt("/hosts");
		await screen.findByText("No hosts yet");
		const buttons = screen.getAllByRole("button", { name: "Add Host" });
		const inEmptyState = buttons.find((b) =>
			b.parentElement.textContent.includes("No hosts yet"),
		);
		expect(inEmptyState).toBeTruthy();
		fireEvent.click(inEmptyState);
		expect(
			screen.getByRole("dialog", { name: "Add New Host" }),
		).toBeInTheDocument();
	});

	it("leaves the button out without permission to manage hosts", async () => {
		auth.manage = false;
		renderAt("/hosts");
		await screen.findByText("No hosts yet");
		expect(
			screen.getByText("Ask someone who can manage hosts to add one."),
		).toBeInTheDocument();
		const emptyState = screen.getByText("No hosts yet").parentElement;
		expect(emptyState.querySelector("button")).toBeNull();
	});
});

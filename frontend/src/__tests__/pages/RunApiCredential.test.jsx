import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";
import Patching from "../../pages/Patching";
import RunDetail from "../../pages/patching/RunDetail";
import { patchingAPI } from "../../utils/patchingApi";

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: {} }),
}));
vi.mock("../../ee/msp/useClientMode", () => ({ useClientMode: () => false }));
vi.mock("../../contexts/AuthContext", () => {
	const useAuth = () => ({
		hasPermission: () => true,
		hasModule: () => false,
		canManagePatching: () => true,
	});
	return { useAuth, useAuthOptional: useAuth };
});
vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	dashboardAPI: {
		getHostOptions: vi.fn(() => Promise.resolve({ data: [] })),
	},
}));
vi.mock("../../utils/patchingApi", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		patchingAPI: {
			...actual.patchingAPI,
			getRuns: vi.fn(),
			getRunById: vi.fn(),
			getDashboard: vi.fn(() => Promise.resolve({ summary: {} })),
			getRunsNeedingYou: vi.fn(() => Promise.resolve({ runs: [] })),
		},
	};
});

const run = (extra) => ({
	id: "r1",
	host_id: "h1",
	patch_type: "patch_all",
	status: "completed",
	triggered_by_username: "alice",
	created_at: "2026-12-31T10:00:00Z",
	shell_output: "",
	hosts: { id: "h1", friendly_name: "db-01", os_type: "debian" },
	...extra,
});

const show = (entry, answer) => {
	patchingAPI.getRunById.mockResolvedValue(answer);
	patchingAPI.getRuns.mockResolvedValue({
		runs: [answer],
		pagination: { total: 1, pages: 1 },
	});
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<ToastProvider>
				<MemoryRouter initialEntries={[entry]}>
					<ConfirmProvider>
						<Routes>
							<Route path="/patching" element={<Patching />} />
							<Route path="/patching/runs/:id" element={<RunDetail />} />
						</Routes>
					</ConfirmProvider>
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);
};

describe.each([
	["run page", "/patching/runs/r1", 1],
	["runs list, card and table", "/patching?tab=runs", 2],
])("API credential on the %s", (_name, entry, places) => {
	beforeEach(() => vi.clearAllMocks());

	it("names the credential that started the run", async () => {
		show(entry, run({ api_credential_name: "Nightly job" }));
		expect(
			await screen.findAllByText(
				"Started by API credential Nightly job of alice",
			),
		).toHaveLength(places);
	});

	it("is hidden for a run without one", async () => {
		show(entry, run());
		expect((await screen.findAllByText("alice")).length).toBeGreaterThan(0);
		expect(screen.queryByText(/Started by API credential/)).toBeNull();
	});
});

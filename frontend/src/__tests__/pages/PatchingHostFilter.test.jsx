import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";
import Patching from "../../pages/Patching";
import { dashboardAPI } from "../../utils/api";
import { patchingAPI } from "../../utils/patchingApi";

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: {} }),
}));
vi.mock("../../ee/msp/useClientMode", () => ({ useClientMode: () => false }));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		hasPermission: () => true,
		hasModule: () => false,
		canManagePatching: () => true,
	}),
}));
vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	dashboardAPI: {
		getHostOptions: vi.fn(() =>
			Promise.resolve({
				data: [
					{ id: "h1", friendly_name: "alpha" },
					{ id: "h2", friendly_name: "beta" },
				],
			}),
		),
	},
}));
vi.mock("../../utils/patchingApi", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		patchingAPI: {
			...actual.patchingAPI,
			getRuns: vi.fn(() =>
				Promise.resolve({ runs: [], pagination: { total: 0, pages: 0 } }),
			),
			getDashboard: vi.fn(() => Promise.resolve({ summary: {} })),
			getRunsNeedingYou: vi.fn(() => Promise.resolve({ runs: [] })),
		},
	};
});

const Address = () => {
	const { pathname, search } = useLocation();
	return <p>{pathname + search}</p>;
};

const renderAt = (entry) =>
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
							<Route path="/policies" element={<Address />} />
						</Routes>
					</ConfirmProvider>
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);

const lastParams = () => patchingAPI.getRuns.mock.calls.at(-1)[0];

describe("Patching page", () => {
	it("names its one section and has no tabs", async () => {
		renderAt("/patching");
		expect(
			await screen.findByRole("heading", { name: "Runs & History" }),
		).toBeVisible();
		expect(screen.queryByRole("navigation")).toBeNull();
	});

	it("refreshes the figures, the runs and the hosts to filter on", async () => {
		vi.clearAllMocks();
		renderAt("/patching");
		await screen.findByRole("option", { name: "alpha" });
		const calls = [
			patchingAPI.getDashboard,
			patchingAPI.getRuns,
			patchingAPI.getRunsNeedingYou,
			dashboardAPI.getHostOptions,
		];
		for (const call of calls) expect(call).toHaveBeenCalledTimes(1);
		fireEvent.click(
			screen.getByRole("button", { name: "Refresh patching data" }),
		);
		await waitFor(() => {
			for (const call of calls) expect(call).toHaveBeenCalledTimes(2);
		});
	});

	it("sends the address of the old patch policies to Host Policies", async () => {
		renderAt("/patching?tab=policies");
		expect(await screen.findByText("/policies?tab=policies")).toBeVisible();
	});
});

describe("Patching runs host filter", () => {
	beforeEach(() => vi.clearAllMocks());

	it("starts on the host and status in the address", async () => {
		renderAt("/patching?tab=runs&host=h2&status=group%3Aapproval");
		await screen.findByRole("option", { name: "beta" });
		expect(screen.getByLabelText("Host")).toHaveValue("h2");
		expect(lastParams()).toMatchObject({
			host_id: "h2",
			status: "group:approval",
		});
	});

	it("changes host and clears with the other filters", async () => {
		renderAt("/patching?tab=runs");
		await screen.findByRole("option", { name: "alpha" });
		expect(lastParams()).not.toHaveProperty("host_id");
		fireEvent.change(screen.getByLabelText("Host"), {
			target: { value: "h1" },
		});
		await waitFor(() => expect(lastParams()).toHaveProperty("host_id", "h1"));
		fireEvent.click(screen.getByRole("button", { name: "Clear filters" }));
		expect(screen.getByLabelText("Host")).toHaveValue("");
	});
});

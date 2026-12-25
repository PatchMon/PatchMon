import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ComplianceOverview from "../../components/compliance/ComplianceOverview";
import PatchingOverview from "../../components/patching/PatchingOverview";
import { complianceAPI } from "../../utils/complianceApi";
import { patchingAPI } from "../../utils/patchingApi";

vi.mock("react-chartjs-2", () => ({
	Bar: () => null,
	Doughnut: () => null,
	Pie: () => null,
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isDark: false, isGlass: false }),
	useThemeOptional: () => null,
}));

vi.stubGlobal(
	"ResizeObserver",
	class {
		observe() {}
		disconnect() {}
	},
);

const renderAt = (page, url = "/") =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter initialEntries={[url]}>{page}</MemoryRouter>
		</QueryClientProvider>,
	);

const failure = () => Promise.reject(new Error("Server unavailable"));

describe("dashboard overview tabs", () => {
	beforeEach(() => {
		vi.restoreAllMocks();
		vi.spyOn(complianceAPI, "getActiveScans").mockResolvedValue({
			data: { activeScans: [] },
		});
	});

	it.each([
		["patching", patchingAPI, <PatchingOverview key="p" />],
		["compliance", complianceAPI, <ComplianceOverview key="c" />],
	])("shows a failed %s request and retries it", async (name, api, page) => {
		const request = vi.spyOn(api, "getDashboard").mockImplementation(failure);
		renderAt(page);
		expect(
			await screen.findByText(`Could not load ${name} dashboard`),
		).toBeInTheDocument();
		expect(screen.getByText("Server unavailable")).toBeInTheDocument();
		fireEvent.click(screen.getByRole("button", { name: "Try again" }));
		await waitFor(() => expect(request).toHaveBeenCalledTimes(2));
	});

	it.each(["openscap", "docker-bench"])(
		"shows the score distribution of %s scans",
		async (type) => {
			vi.spyOn(complianceAPI, "getDashboard").mockResolvedValue({
				data: {
					summary: {},
					recent_scans: [{ id: "s1", score: 85, profile: { type } }],
					profile_type_stats: [
						{
							type,
							hosts_scanned: 1,
							average_score: 85,
							total_rules: 20,
							total_passed: 17,
							total_failed: 3,
							total_warnings: 0,
						},
					],
				},
			});
			renderAt(<ComplianceOverview />, `/?tab=compliance&profile_type=${type}`);
			expect(await screen.findByText("Score Distribution")).toBeInTheDocument();
			expect(screen.getByText("1 scans")).toBeInTheDocument();
		},
	);
});

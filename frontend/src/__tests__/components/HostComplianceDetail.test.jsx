import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import HostComplianceDetail from "../../components/compliance/HostComplianceDetail";
import { complianceAPI } from "../../utils/complianceApi";

vi.mock("../../utils/complianceApi", () => ({
	complianceAPI: {
		getLatestScan: vi.fn(),
		getLatestScansByType: vi.fn(),
		getScanResults: vi.fn(),
	},
}));
vi.mock("../../utils/api", () => ({ formatDate: () => "date" }));

const show = () =>
	render(
		<QueryClientProvider client={new QueryClient()}>
			<MemoryRouter>
				<HostComplianceDetail hostId="h1" />
			</MemoryRouter>
		</QueryClientProvider>,
	);

describe("HostComplianceDetail", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		complianceAPI.getLatestScan.mockImplementation(async (_id, type) => ({
			data: {
				id: `scan-${type}`,
				passed: type === "openscap" ? 234 : 46,
				compliance_profiles: { type },
			},
		}));
		complianceAPI.getScanResults.mockResolvedValue({ results: [] });
	});

	it("opens on OpenSCAP and can switch to Docker Bench", async () => {
		complianceAPI.getLatestScansByType.mockResolvedValue({
			data: { "docker-bench": { score: 61.3 }, openscap: { score: 65.9 } },
		});
		show();
		expect(await screen.findByText("234")).toBeInTheDocument();
		fireEvent.click(screen.getByRole("button", { name: "Docker Bench (61%)" }));
		expect(await screen.findByText("46")).toBeInTheDocument();
		expect(complianceAPI.getLatestScan.mock.calls).toEqual([
			["h1", "openscap"],
			["h1", "docker-bench"],
		]);
	});

	it("shows no switch when only one scanner has results", async () => {
		complianceAPI.getLatestScansByType.mockResolvedValue({
			data: { "docker-bench": { score: 61.3 } },
		});
		show();
		expect(await screen.findByText("46")).toBeInTheDocument();
		expect(screen.queryByRole("navigation")).not.toBeInTheDocument();
	});

	it("still loads a scan when no scanner summary exists", async () => {
		complianceAPI.getLatestScansByType.mockRejectedValue(new Error("nope"));
		complianceAPI.getLatestScan.mockRejectedValue({
			response: { status: 404 },
		});
		show();
		expect(await screen.findByText("No scan yet")).toBeInTheDocument();
	});
});

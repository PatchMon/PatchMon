import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ComplianceHostDetail from "../../pages/compliance/HostDetail";
import { dashboardAPI } from "../../utils/api";
import { complianceAPI } from "../../utils/complianceApi";

vi.mock("../../components/compliance/HostComplianceDetail", () => ({
	default: () => null,
}));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ canManageCompliance: () => true }),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));
vi.mock("../../utils/api", () => ({
	dashboardAPI: { getHostDetail: vi.fn() },
}));
vi.mock("../../utils/complianceApi", () => ({
	complianceAPI: { getActiveScans: vi.fn(), getScanProgress: vi.fn() },
}));

const show = (progress) => {
	complianceAPI.getScanProgress.mockResolvedValue({ progress });
	render(
		<QueryClientProvider client={new QueryClient()}>
			<MemoryRouter initialEntries={["/compliance/hosts/h1"]}>
				<Routes>
					<Route
						path="/compliance/hosts/:id"
						element={<ComplianceHostDetail />}
					/>
				</Routes>
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

describe("compliance host scan progress", () => {
	beforeEach(() => {
		dashboardAPI.getHostDetail.mockResolvedValue({
			data: { id: "h1", friendly_name: "h1" },
		});
		complianceAPI.getActiveScans.mockResolvedValue({
			data: { activeScans: [{ hostId: "h1" }] },
		});
	});

	it("does not show one scanner's score as the whole run's", async () => {
		show({
			phase: "completed",
			progress: 100,
			message: "Scan completed! Score: 65.9%",
			timestamp: "t",
		});
		expect(await screen.findByText(/^Scan completed/)).toBeInTheDocument();
		expect(screen.queryByText(/Score: 65\.9%/)).not.toBeInTheDocument();
	});

	it("keeps other closing messages", async () => {
		show({
			phase: "completed",
			progress: 100,
			message: "No images to scan",
			timestamp: "t",
		});
		expect(await screen.findByText("No images to scan")).toBeInTheDocument();
	});

	it("shows a cancelled scan as ended", async () => {
		show({ phase: "cancelled", progress: 0, message: "", timestamp: "t" });
		expect(await screen.findByText("Scan cancelled")).toBeInTheDocument();
	});
});

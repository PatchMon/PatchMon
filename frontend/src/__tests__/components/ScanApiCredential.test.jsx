import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import HostComplianceDetail from "../../components/compliance/HostComplianceDetail";
import ScanHistoryTab from "../../components/compliance/ScanHistoryTab";
import ActiveBenchmarkScans from "../../components/compliance/widgets/ActiveBenchmarkScans";
import HostComplianceCard from "../../components/host/HostComplianceCard";
import { complianceAPI } from "../../utils/complianceApi";

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));
vi.mock("../../hooks/useHasMacHosts", () => ({
	useHasMacHosts: () => false,
	useHasWindowsHosts: () => false,
}));
vi.mock("../../utils/complianceApi", () => ({
	complianceAPI: {
		getScanHistory: vi.fn(),
		getLatestScan: vi.fn(),
		getActiveScans: vi.fn(),
		getScanResults: vi.fn(() =>
			Promise.resolve({ results: [], pagination: { total: 0 } }),
		),
	},
}));

const NAMED = "Started by API credential Nightly job";
const scan = (extra) => ({
	id: "s1",
	host_id: "h1",
	host_name: "web-01",
	profile_name: "CIS",
	profile_type: "openscap",
	compliance_profiles: { name: "CIS", type: "openscap" },
	status: "completed",
	passed: 3,
	failed: 1,
	started_at: "2026-12-31T10:00:00Z",
	completed_at: "2026-12-31T10:05:00Z",
	...extra,
});
const card = (latest, lastScan) => (
	<HostComplianceCard
		latestQuery={{ data: latest, isError: false }}
		lastScan={lastScan}
		scanner={{ label: "Ready", className: "" }}
		mode="enabled"
		scan={{ allowed: false }}
	/>
);
const show = (ui) =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>{ui}</MemoryRouter>
		</QueryClientProvider>,
	);

describe.each([
	["scan history", () => <ScanHistoryTab />, "web-01"],
	["scan details", () => <HostComplianceDetail hostId="h1" />, "Rule results"],
	["running scans card", () => <ActiveBenchmarkScans />, "web-02"],
	["host page card", (s) => card(s, s), "3 passed, 1 failed"],
])("API credential in the %s", (_name, page, ready) => {
	beforeEach(() => vi.clearAllMocks());

	it.each([
		["names it", "Nightly job", 1],
		["shows nothing without one", null, 0],
	])("%s", async (_what, api_credential_name, times) => {
		const answer = scan({ api_credential_name });
		complianceAPI.getScanHistory.mockResolvedValue({
			scans: [answer],
			pagination: { total: 1, total_pages: 1 },
		});
		complianceAPI.getLatestScan.mockResolvedValue({ data: answer });
		complianceAPI.getActiveScans.mockResolvedValue({
			data: {
				activeScans: [
					{
						id: "s3",
						hostId: "h2",
						hostName: "web-02",
						profileType: "openscap",
						startedAt: "2026-12-31T10:00:00Z",
						api_credential_name,
					},
				],
			},
		});
		show(page(answer));
		expect(await screen.findByText(ready)).toBeVisible();
		if (times) expect(await screen.findByText(NAMED)).toBeVisible();
		expect(screen.queryAllByText(NAMED)).toHaveLength(times);
	});
});

it("names the credential of a failed last scan, not of the latest result", () => {
	show(
		card(
			scan(),
			scan({ id: "s2", status: "failed", api_credential_name: "Nightly job" }),
		),
	);
	expect(screen.getAllByText(NAMED)).toHaveLength(1);
	expect(screen.getByText(NAMED).parentElement).toHaveTextContent(
		"Last scan did not complete",
	);
});

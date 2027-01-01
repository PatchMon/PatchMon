import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import HostScanStatus from "../vulnerabilities/HostScanStatus";
import { vulnAPI } from "../vulnerabilities/vulnApi";

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ hasModule: () => true }),
}));

const show = (data, on = true) => {
	vi.spyOn(vulnAPI, "getHostScan").mockResolvedValue({
		os: "Rocky Linux 9.5",
		scan_block: null,
		scan_progress: null,
		last_scan: null,
		...data,
	});
	return render(
		<QueryClientProvider client={new QueryClient()}>
			<MemoryRouter>
				<HostScanStatus hostId="h1" on={on} />
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

describe("the scan status beside the CVE scanning setting", () => {
	beforeEach(() => vi.restoreAllMocks());

	it.each([
		[
			{ scan_progress: "requested" },
			"The agent was asked to scan. The scan starts by itself.",
		],
		[{ scan_progress: "running" }, "A scan is running."],
		[
			{ scan_block: { reason: "offline" } },
			"The agent is offline. The first scan starts by itself when it reconnects.",
		],
	])("says %j", async (data, text) => {
		show(data);
		expect(await screen.findByText(text)).toBeInTheDocument();
	});

	it("says what a finished scan found and links to it", async () => {
		const at = new Date();
		at.setHours(0, 1, 0, 0);
		show({
			last_scan: {
				status: "completed",
				finished_at: at.toISOString(),
				cves_found: 507,
			},
		});
		expect(
			await screen.findByText(/Scanned at 00:01, 507 CVEs found\./),
		).toBeInTheDocument();
		expect(
			screen.getByRole("link", { name: "See the results" }),
		).toHaveAttribute("href", "/hosts/h1?tab=vulnerabilities");
	});

	it("names an unsupported system also while the setting is off", async () => {
		show(
			{ os: "Windows Server 2022", scan_block: { reason: "unsupported_os" } },
			false,
		);
		expect(
			await screen.findByText(
				"CVE scanning is not supported on Windows. Turning it on has no effect on this host.",
			),
		).toBeInTheDocument();
	});

	it("says nothing else while the setting is off", async () => {
		const { container } = show({ scan_progress: "running" }, false);
		await waitFor(() => expect(vulnAPI.getHostScan).toHaveBeenCalled());
		expect(container).toBeEmptyDOMElement();
	});
});

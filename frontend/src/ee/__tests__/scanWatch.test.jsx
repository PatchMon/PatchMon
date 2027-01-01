import {
	QueryClient,
	QueryClientProvider,
	useQuery,
} from "@tanstack/react-query";
import { act, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useScanWatch } from "../vulnerabilities/useVulnScan";
import { vulnAPI, vulnKeys } from "../vulnerabilities/vulnApi";

vi.mock("../../contexts/AuthContext", () => ({ useAuth: () => ({}) }));

const Page = () => {
	useQuery({
		queryKey: vulnKeys.host("h1"),
		queryFn: () => vulnAPI.getHost("h1"),
	});
	const { state, stopped, resume } = useScanWatch("h1");
	return (
		<button type="button" onClick={resume}>
			{stopped ? "stopped" : (state?.scan_progress ?? "idle")}
		</button>
	);
};

const pass = (ms) => act(() => vi.advanceTimersByTimeAsync(ms));

let scan;
let host;
beforeEach(() => {
	vi.useFakeTimers();
	scan = vi.spyOn(vulnAPI, "getHostScan");
	host = vi.spyOn(vulnAPI, "getHost").mockResolvedValue({ host: {} });
	scan.mockResolvedValue({ scan_progress: "running", last_scan: null });
});
afterEach(() => {
	vi.useRealTimers();
	vi.restoreAllMocks();
});

const show = async () => {
	render(
		<QueryClientProvider client={new QueryClient()}>
			<Page />
		</QueryClientProvider>,
	);
	await pass(10);
};

it("loads the host once when the scan ends, and not while it runs", async () => {
	await show();
	await pass(60000);
	expect(scan.mock.calls.length).toBeGreaterThan(5);
	expect(host).toHaveBeenCalledTimes(1);
	scan.mockResolvedValue({
		scan_progress: null,
		last_scan: { finished_at: "2027-01-01T00:00:00Z" },
	});
	await pass(10000);
	expect(host).toHaveBeenCalledTimes(2);
	const asked = scan.mock.calls.length;
	await pass(600000);
	expect(scan.mock.calls.length).toBe(asked);
	expect(host).toHaveBeenCalledTimes(2);
});

it.each([
	[{ scan_progress: "running" }],
	[{ scan_block: { reason: "offline" } }],
])("stops after 15 minutes and goes on when asked: %j", async (state) => {
	scan.mockResolvedValue({ last_scan: null, ...state });
	await show();
	await pass(16 * 60000);
	expect(screen.getByRole("button")).toHaveTextContent("stopped");
	const asked = scan.mock.calls.length;
	await pass(60 * 60000);
	expect(scan.mock.calls.length).toBe(asked);
	expect(host).toHaveBeenCalledTimes(1);
	await act(async () => screen.getByRole("button").click());
	await pass(60000);
	expect(scan.mock.calls.length).toBeGreaterThan(asked + 1);
	expect(screen.getByRole("button")).not.toHaveTextContent("stopped");
});

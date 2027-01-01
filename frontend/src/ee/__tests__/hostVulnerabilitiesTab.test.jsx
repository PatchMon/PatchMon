import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { expect, it, vi } from "vitest";
import HostVulnerabilitiesTab from "../vulnerabilities/HostVulnerabilitiesTab";
import { vulnAPI } from "../vulnerabilities/vulnApi";

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		canManageHosts: () => true,
		canManagePatching: () => true,
		canRebootHosts: () => true,
		hasPermission: () => true,
		entitlements: { modules: {} },
	}),
}));
vi.mock("../../contexts/ToastContext", () => ({ useToast: () => ({}) }));
vi.mock("../msp/useClientMode", () => ({ useClientMode: () => false }));
vi.mock("../msp/workspaces/useInWorkspace", () => ({
	useInWorkspace: () => false,
}));
vi.mock("../msp/workspaces/useWorkspacesOn", () => ({
	useWorkspacesOn: () => false,
}));

const HELD = "Held on this host.";
const held = { package: "openssl", status: "not_offered" };

it("says on the host and in the CVE panel that a package is held", async () => {
	vi.spyOn(vulnAPI, "getActions").mockResolvedValue([]);
	vi.spyOn(vulnAPI, "getHostScan").mockResolvedValue({});
	vi.spyOn(vulnAPI, "getHost").mockResolvedValue({
		host: { host_id: "h1", hostname: "web1", scanned: true, cves: 2 },
		vulnerabilities: [
			{ ...held, cve_id: "CVE-2026-0001", fix_note: HELD },
			{ ...held, cve_id: "CVE-2026-0002", package: "curl", fix_note: null },
		],
	});
	vi.spyOn(vulnAPI, "getCve").mockResolvedValue({
		cve: { id: "CVE-2026-0001" },
		affected: [{ ...held, host_id: "h1", hostname: "web1", fix_note: HELD }],
		total: 1,
	});
	render(
		<QueryClientProvider client={new QueryClient()}>
			<MemoryRouter>
				<HostVulnerabilitiesTab hostId="h1" hostName="web1" />
			</MemoryRouter>
		</QueryClientProvider>,
	);
	const open = await screen.findAllByRole("button", { name: "CVE-2026-0001" });
	const row = within(open[0].closest("tr"));
	expect(row.getByText("Fix not in your repos")).toBeInTheDocument();
	const note = row.getByRole("button", { name: HELD });
	act(() => note.focus());
	expect(screen.getByRole("tooltip")).toHaveTextContent(HELD);
	act(() => note.blur());
	fireEvent.click(note);
	expect(screen.getByRole("tooltip")).toHaveTextContent(HELD);
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(screen.getAllByRole("button", { name: HELD })).toHaveLength(1);

	fireEvent.click(open[0]);
	const panel = within(await screen.findByRole("dialog"));
	const table = within(await panel.findByRole("table"));
	expect(table.getByRole("button", { name: HELD })).toBeInTheDocument();
});

it("gives no all-clear when a clean host could not be refreshed", async () => {
	vi.spyOn(vulnAPI, "getActions").mockResolvedValue([]);
	vi.spyOn(vulnAPI, "getHostScan").mockResolvedValue({});
	const getHost = vi.spyOn(vulnAPI, "getHost").mockResolvedValue({
		host: { host_id: "h1", hostname: "web1", scanned: true, cves: 0 },
		vulnerabilities: [],
		last_scan: { status: "completed" },
	});
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<HostVulnerabilitiesTab hostId="h1" hostName="web1" />
			</MemoryRouter>
		</QueryClientProvider>,
	);
	expect(
		await screen.findByText("No known vulnerabilities"),
	).toBeInTheDocument();
	getHost.mockRejectedValue(new Error("boom"));
	fireEvent.click(
		screen.getByRole("button", { name: "Refresh host vulnerabilities" }),
	);
	expect(await screen.findByText("boom")).toBeInTheDocument();
	expect(screen.queryByText("No known vulnerabilities")).toBeNull();
});

it("gives no full all-clear for a patched host at the monthly limit", async () => {
	vi.spyOn(vulnAPI, "getActions").mockResolvedValue([]);
	vi.spyOn(vulnAPI, "getHostScan").mockResolvedValue({});
	vi.spyOn(vulnAPI, "getHost").mockResolvedValue({
		host: {
			host_id: "h1",
			hostname: "web1",
			scanned: true,
			not_checked: false,
			cves: 0,
			cve_limit: { resets_at: null, incomplete: false },
		},
		vulnerabilities: [],
		last_scan: { status: "failed", reason: "cve_limit" },
	});
	render(
		<QueryClientProvider client={new QueryClient()}>
			<MemoryRouter>
				<HostVulnerabilitiesTab hostId="h1" hostName="web1" />
			</MemoryRouter>
		</QueryClientProvider>,
	);
	expect(await screen.findByText("No CVEs found so far")).toBeInTheDocument();
	expect(screen.getByText(/Monthly CVE limit reached/)).toBeInTheDocument();
	expect(screen.queryByText("No known vulnerabilities")).toBeNull();
});

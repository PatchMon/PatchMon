import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ActionPanel from "../vulnerabilities/ActionPanel";
import ActionsTab from "../vulnerabilities/ActionsTab";
import { actionRows } from "../vulnerabilities/actionRows";
import CveDrawer from "../vulnerabilities/CveDrawer";
import CvesTab from "../vulnerabilities/CvesTab";
import HostsTab from "../vulnerabilities/HostsTab";
import HostVulnBoard from "../vulnerabilities/HostVulnBoard";
import PackagePanel from "../vulnerabilities/PackagePanel";
import PackagesTab from "../vulnerabilities/PackagesTab";
import VulnStats from "../vulnerabilities/VulnStats";
import { vulnAPI } from "../vulnerabilities/vulnApi";

vi.mock("../vulnerabilities/useVulnCoverage", () => ({
	useVulnCoverage: () => null,
	useNothingChecked: () => false,
	useCountsIncomplete: () => false,
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isDark: false, isGlass: false }),
	useThemeOptional: () => null,
}));
vi.mock("../msp/useClientMode", () => ({ useClientMode: () => false }));
vi.mock("../msp/workspaces/useWorkspacesOn", () => ({
	useWorkspacesOn: () => false,
}));

const results_from = "2026-12-03T12:00:00Z";
const WHOLE = "From the scan of 3 December 2026";
const PART =
	"On 1 of 2 hosts from an earlier scan, the oldest of 3 December 2026";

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

const marksOf = async () => {
	const table = await screen.findByRole("table");
	return (text) =>
		within(within(table).getByText(text).closest("tr")).queryAllByRole("img", {
			name: /earlier scan|From the scan/,
		});
};
const names = (marks) => marks.map((m) => m.getAttribute("aria-label"));

const todo = {
	canPatch: true,
	canReboot: true,
	patching: false,
	patchPackages: vi.fn(),
	patch: vi.fn(),
	reboot: vi.fn(),
};
const upgrade = (name, extra) => ({
	id: `upgrade_package:${name}`,
	kind: "upgrade_package",
	priority: 1,
	title: `Upgrade ${name}`,
	why: "Because.",
	can_patch: true,
	packages: [name],
	cves: [],
	impact: { cves: 1, hosts: 2 },
	...extra,
});
const hosts = [
	{ id: "h1", hostname: "web1", results_from },
	{ id: "h2", hostname: "web2" },
];
const marked = { results_from, hosts_from_earlier_scan: 1 };

describe("results of an earlier scan", () => {
	beforeEach(() => {
		vi.restoreAllMocks();
		vi.spyOn(vulnAPI, "getInstalls").mockResolvedValue([]);
		vi.spyOn(vulnAPI, "getServerNames").mockResolvedValue({});
		vi.spyOn(vulnAPI, "getCves").mockResolvedValue({ items: [], total: 0 });
	});

	it("are marked in the list of CVEs", async () => {
		vulnAPI.getCves.mockResolvedValue({
			items: [
				{ id: "CVE-2026-0001", hosts, host_count: 2, ...marked },
				{ id: "CVE-2026-0002", hosts, host_count: 2 },
			],
			total: 2,
		});
		show(<CvesTab onOpenCve={vi.fn()} />);
		const marks = await marksOf();
		expect(names(marks("CVE-2026-0001"))).toEqual([PART]);
		expect(marks("CVE-2026-0002")).toEqual([]);
	});

	it("are marked in the list of packages and named in its panel", async () => {
		const openssl = { name: "openssl", hosts: 2, fixable: 1, ...marked };
		vi.spyOn(vulnAPI, "getPackages").mockResolvedValue([
			openssl,
			{ name: "curl", hosts: 2, fixable: 1 },
		]);
		show(<PackagesTab todo={todo} onViewCves={vi.fn()} />);
		const marks = await marksOf();
		expect(names(marks("openssl"))).toEqual([PART]);
		expect(marks("curl")).toEqual([]);
		show(
			<PackagePanel
				pkg={{ ...openssl, fix: "fixable" }}
				onClose={vi.fn()}
				onOpenCve={vi.fn()}
				onViewCves={vi.fn()}
			/>,
		);
		expect(
			within(screen.getByRole("dialog")).getByText(PART),
		).toBeInTheDocument();
	});

	it("are marked in the list of actions and named in its panel", async () => {
		const actions = [
			upgrade("openssl", { hosts, ...marked }),
			upgrade("curl", { hosts: [hosts[1]] }),
		];
		show(<ActionsTab actions={actions} todo={todo} onViewCve={vi.fn()} />);
		const marks = await marksOf();
		expect(names(marks("Update openssl"))).toEqual([PART]);
		expect(marks("Update curl")).toEqual([]);
		show(
			<ActionPanel
				row={actionRows(actions)[0]}
				onClose={vi.fn()}
				onOpenCve={vi.fn()}
				onViewCves={vi.fn()}
			/>,
		);
		const panel = within(screen.getByRole("dialog"));
		expect(panel.getByText(PART)).toBeInTheDocument();
		expect(panel.getByText(WHOLE).closest("tr")).toHaveTextContent("web1");
	});

	it("are named at each host in the panel of a CVE", async () => {
		const row = { package: "openssl", status: "fixable" };
		vi.spyOn(vulnAPI, "getCve").mockResolvedValue({
			cve: { id: "CVE-2026-0001" },
			affected: [
				{ ...row, host_id: "h1", hostname: "web1", results_from },
				{
					...row,
					host_id: "h2",
					hostname: "web2",
				},
			],
			total: 2,
		});
		show(<CveDrawer cveId="CVE-2026-0001" onClose={vi.fn()} />);
		const table = await screen.findByRole("table");
		const [, one, two] = within(table).getAllByRole("row");
		expect(one).toHaveTextContent(WHOLE);
		expect(two).not.toHaveTextContent(WHOLE);
	});

	it("are marked in the list of hosts", async () => {
		const host = { scanned: true, last_scan_at: results_from, risk: 5 };
		vi.spyOn(vulnAPI, "getHosts").mockResolvedValue([
			{
				...host,
				host_id: "h1",
				hostname: "web1",
				last_scan_incomplete: true,
				results_from,
			},
			{ ...host, host_id: "h2", hostname: "web2" },
		]);
		show(<HostsTab onScan={vi.fn()} onViewHostCves={vi.fn()} />);
		const marks = await marksOf();
		expect(names(marks("web1"))[0]).toMatch(
			`Last scan incomplete. ${WHOLE}. The last scan brought`,
		);
		expect(marks("web2")).toEqual([]);
	});

	it("are marked above the CVEs of one host", () => {
		const board = (host) => (
			<HostVulnBoard
				hostId="h1"
				view={{ host }}
				name="web1"
				vulns={[
					{
						cve_id: "CVE-2026-0001",
						package: "openssl",
						status: "not_offered",
					},
				]}
				actions={[]}
				actionsQuery={{}}
				todo={todo}
				notes={[]}
				onOpenCve={vi.fn()}
			/>
		);
		const { unmount } = show(board({ results_from }));
		const list = () =>
			within(screen.getByRole("region", { name: /^CVEs on this host/ }));
		expect(list().getByRole("img", { name: WHOLE })).toBeInTheDocument();
		unmount();
		show(board({}));
		expect(list().queryByRole("img", { name: WHOLE })).toBeNull();
	});

	it("are marked at the number of scanned hosts", () => {
		const stats = (totals) => (
			<VulnStats summary={{ risk: {}, totals }} goTo={vi.fn()} />
		);
		const tile = () =>
			screen.getAllByTitle(/^Hosts scanned/)[0].closest("button");
		const { unmount } = show(stats({ hosts_total: 9, hosts_incomplete: 2 }));
		expect(tile()).toHaveTextContent("2 incomplete");
		expect(tile().querySelector(".lucide-history")).not.toBeNull();
		unmount();
		show(stats({ hosts_total: 9, hosts_incomplete: 0 }));
		expect(tile()).not.toHaveTextContent("incomplete");
		expect(tile().querySelector(".lucide-history")).toBeNull();
	});
});

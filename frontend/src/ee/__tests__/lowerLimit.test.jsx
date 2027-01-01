import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ActionsTab from "../vulnerabilities/ActionsTab";
import CvesTab from "../vulnerabilities/CvesTab";
import HostsTab from "../vulnerabilities/HostsTab";
import HostVulnerabilitiesTab from "../vulnerabilities/HostVulnerabilitiesTab";
import OverviewTab from "../vulnerabilities/OverviewTab";
import PackagePanel from "../vulnerabilities/PackagePanel";
import PackagesTab from "../vulnerabilities/PackagesTab";
import ScansTab from "../vulnerabilities/ScansTab";
import VulnStats from "../vulnerabilities/VulnStats";
import { lastScanSummary, vulnAPI } from "../vulnerabilities/vulnApi";
import {
	cutListsNow,
	hostLimitText,
	listCutText,
	nothingFoundText,
	packageLimitText,
} from "../vulnerabilities/vulnUtils";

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
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isDark: false, isGlass: false }),
	useThemeOptional: () => null,
}));
vi.mock("react-chartjs-2", () => ({ Doughnut: () => null, Line: () => null }));
vi.mock("../msp/useClientMode", () => ({ useClientMode: () => false }));
vi.mock("../msp/workspaces/useInWorkspace", () => ({
	useInWorkspace: () => false,
}));
vi.mock("../msp/workspaces/useWorkspacesOn", () => ({
	useWorkspacesOn: () => false,
}));
vi.mock("../vulnerabilities/useVulnCoverage", () => ({
	useVulnCoverage: () => null,
	useNothingChecked: () => false,
	useCountsIncomplete: () => true,
}));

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
const LIMIT = /This is a lower limit: the CVE service does not list every CVE/;
const reads = (button, text) => {
	act(() => button.focus());
	expect(screen.getByRole("tooltip")).toHaveTextContent(text);
	act(() => button.blur());
	expect(screen.queryByRole("tooltip")).toBeNull();
	fireEvent.click(button);
	expect(screen.getByRole("tooltip")).toHaveTextContent(text);
	fireEvent.mouseLeave(button);
};
const rowOf = async (text) =>
	within(await screen.findByRole("table"))
		.getByText(text)
		.closest("tr");
const cut = { counts_incomplete: true, items_cut: 1 };
const linux = {
	name: "linux",
	cves: 200,
	critical: 9,
	high: 90,
	hosts: 1,
	fixable: 200,
	service_total: 5845,
	...cut,
};
const curl = { name: "curl", cves: 3, critical: 1, high: 2, hosts: 1 };
const totals = {
	cves: 489,
	critical: 56,
	high: 241,
	kev: 3,
	fixable: 463,
	unconfirmed: 210,
};

describe("counts that are a lower limit", () => {
	beforeEach(() => {
		vi.restoreAllMocks();
		vi.spyOn(vulnAPI, "getActions").mockResolvedValue([]);
		vi.spyOn(vulnAPI, "getHostScan").mockResolvedValue({});
		vi.spyOn(vulnAPI, "getServerNames").mockResolvedValue({});
		vi.spyOn(vulnAPI, "getInstalls").mockResolvedValue([]);
	});

	it("show a plus in the tiles, apart from the unconfirmed CVEs", () => {
		const goTo = vi.fn();
		const { unmount } = show(
			<VulnStats
				summary={{ risk: { score: 86 }, totals, ...cut }}
				goTo={goTo}
			/>,
		);
		for (const [name, text, number] of [
			[
				/^Open CVEs: at least 489, 210 unconfirmed$/,
				"489+210 unconfirmed",
				489,
			],
			[/^Critical: at least 56, 241\+ high$/, "56+241+ high", 56],
			[/^Known exploited: at least 3$/, "3+", 3],
			[/^Fix available: at least 463$/, "463+", 463],
		]) {
			const tile = screen.getByRole("button", { name }).parentElement;
			expect(tile).toHaveTextContent(text);
			reads(
				within(tile).getByRole("button", {
					name: new RegExp(`^At least ${number}\\. ${LIMIT.source}`),
				}),
				LIMIT,
			);
		}
		const risk = screen.getByRole("button", { name: "Risk score: 86 of 100" });
		reads(
			within(risk.parentElement).getByRole("button", { name: /listed CVEs/ }),
			/counts only the listed CVEs/,
		);
		expect(goTo).not.toHaveBeenCalled();
		fireEvent.click(risk);
		expect(goTo).toHaveBeenCalledWith("hosts");
		unmount();
		show(<VulnStats summary={{ risk: {}, totals }} goTo={vi.fn()} />);
		expect(screen.queryByText("+")).toBeNull();
		expect(screen.queryByRole("button", { name: LIMIT })).toBeNull();
	});

	it("show a plus on the dashboard", () => {
		show(
			<OverviewTab
				summary={{
					...cut,
					totals,
					fixability: { fixable: 463 },
					severity_by_host: [
						{ host_id: "h1", hostname: "web1", critical: 12, risk: 9, ...cut },
						{ host_id: "h2", hostname: "web2", critical: 7, risk: 8 },
					],
					top_packages: [linux, curl],
				}}
				actions={[]}
				todo={{}}
				goTo={vi.fn()}
			/>,
		);
		expect(
			screen.getByRole("button", { name: /^Fix available: 463\+/ }),
		).toHaveTextContent("463+");
		expect(
			screen.getByRole("button", { name: /^web1: 12\+ critical.*lower limit/ }),
		).toHaveTextContent("12+");
		expect(
			screen.getByRole("button", { name: "web2: 7 critical CVEs" }),
		).toHaveTextContent(/^7$/);
		expect(
			screen.getByRole("button", { name: /^linux: 200\+ CVEs/ }),
		).toHaveTextContent("200+ CVEs");
		expect(
			screen.getByRole("button", { name: /^curl: 3 CVEs/ }),
		).toHaveTextContent("3 CVEs");
		expect(screen.getByText("of listed")).toBeInTheDocument();
		for (const name of [
			/^100% of the listed CVEs can be fixed today.*lower limit/,
			/^This is a lower limit/,
			/^The CVE service knows 5,845 CVEs for linux/,
		])
			reads(screen.getByRole("button", { name }), /lower limit/);
	});

	it("show a plus in the list of hosts", async () => {
		const host = { scanned: true, critical: 4, high: 5, kev: 0, fixable: 6 };
		vi.spyOn(vulnAPI, "getHosts").mockResolvedValue([
			{ ...host, host_id: "h1", hostname: "web1", ...cut },
			{ ...host, host_id: "h2", hostname: "web2" },
		]);
		show(<HostsTab onScan={vi.fn()} onViewHostCves={vi.fn()} />);
		const one = within(await rowOf("web1"));
		for (const n of ["4+", "5+", "6+"])
			expect(one.getByText(n)).toBeInTheDocument();
		expect(
			one.getByRole("button", {
				name: "View critical CVEs on web1: at least 4",
			}),
		).toBeInTheDocument();
		reads(one.getByRole("button", { name: LIMIT }), LIMIT);
		expect(await rowOf("web2")).not.toHaveTextContent("+");
	});

	it("show a plus in the list of packages, and the real number", async () => {
		vi.spyOn(vulnAPI, "getPackages").mockResolvedValue([linux, curl]);
		vi.spyOn(vulnAPI, "getCves").mockResolvedValue({
			items: Array.from({ length: 3 }, (_, i) => ({ id: `CVE-2026-000${i}` })),
			total: 200,
			...cut,
		});
		const knows =
			"The CVE service knows 5,845 CVEs for linux and does not list them all. The counts are a lower limit.";
		show(<PackagesTab todo={{}} onViewCves={vi.fn()} />);
		const row = within(await rowOf("linux"));
		expect(row.getByText("200+")).toBeInTheDocument();
		reads(row.getByRole("button", { name: knows }), knows);
		expect(row.getByText("9+ / 90+")).toBeInTheDocument();
		expect(await rowOf("curl")).not.toHaveTextContent("+");
		show(
			<PackagePanel
				pkg={{ ...linux, fix: "fixable" }}
				onClose={vi.fn()}
				onOpenCve={vi.fn()}
				onViewCves={vi.fn()}
			/>,
		);
		const panel = within(screen.getByRole("dialog"));
		expect(panel.getByText(knows)).toBeInTheDocument();
		expect(await panel.findByText("See all 200+ in CVEs")).toBeInTheDocument();
		const title = panel.getByRole("heading", { name: /^CVEs \(200\+\)/ });
		reads(within(title).getByRole("button"), LIMIT);
	});

	it("show a plus on the page of a host, and the real numbers", async () => {
		vi.spyOn(vulnAPI, "getHost").mockResolvedValue({
			host: {
				host_id: "h1",
				hostname: "web1",
				scanned: true,
				critical: 9,
				high: 90,
				fixable: 2,
				cut_lists: [{ package: "linux", listed: 200, total: 5845 }],
				...cut,
			},
			vulnerabilities: [
				{ cve_id: "CVE-2026-0001", package: "linux", status: "fixable" },
				{ cve_id: "CVE-2026-0002", package: "linux", status: "fixable" },
			],
			last_scan: { status: "completed", items_cut: 1 },
			listening: [
				{
					port: 1,
					proto: "tcp",
					address: "0.0.0.0",
					public: true,
					process: "kernel",
					package: "linux",
					cves: 7,
				},
				{
					port: 2,
					proto: "tcp",
					address: "0.0.0.0",
					public: true,
					process: "curl",
					package: "curl",
					cves: 1,
				},
			],
		});
		show(<HostVulnerabilitiesTab hostId="h1" hostName="web1" />);
		expect(
			await screen.findByText("CVEs on this host (2+)"),
		).toBeInTheDocument();
		expect(
			screen.getByText(
				"linux has 5,845 CVEs, 2 are listed. The counts are a lower limit.",
			),
		).toBeInTheDocument();
		for (const number of [9, 2])
			reads(
				screen.getByRole("button", {
					name: new RegExp(`^At least ${number}\\. ${LIMIT.source}`),
				}),
				LIMIT,
			);
		expect(screen.getByText("90+ high")).toBeInTheDocument();
		const ports = within(
			screen.getByRole("table", { name: "Reachable from the network" }),
		);
		const port = (name) => ports.getByText(name).closest("tr");
		expect(port("kernel (linux)")).toHaveTextContent(/7\+$/);
		reads(within(port("kernel (linux)")).getByRole("button"), LIMIT);
		expect(port("curl")).toHaveTextContent(/1$/);
		expect(within(port("curl")).queryByRole("button")).toBeNull();
	});

	it("show a plus in the list of CVEs and in the scans", async () => {
		vi.spyOn(vulnAPI, "getCves").mockResolvedValue({
			items: [{ id: "CVE-2026-0001", hosts: [] }],
			total: 1,
			...cut,
		});
		const { unmount } = show(<CvesTab onOpenCve={vi.fn()} />);
		const pager = await screen.findByText("1+ CVEs");
		reads(within(pager).getByRole("button", { name: LIMIT }), LIMIT);
		unmount();
		vi.spyOn(vulnAPI, "getScans").mockResolvedValue({
			items: [
				{
					id: "s1",
					host_id: "h1",
					hostname: "web1",
					status: "completed",
					cves_found: 200,
					items_cut: 1,
					cut_lists: [{ package: "linux", listed: 200, total: 5845 }],
				},
			],
			total: 1,
		});
		show(<ScansTab canManage onScan={vi.fn()} />);
		const row = await rowOf("web1");
		expect(row).toHaveTextContent("200+");
		expect(row).toHaveTextContent("linux has 5,845 CVEs, 200 are listed.");
	});
});

it("names the largest cut lists and counts the rest", () => {
	const list = (name, total) => ({ package: name, listed: 200, total });
	expect(
		listCutText({
			items_cut: 5,
			cut_lists: [list("linux", 5845), list("php", 0), list("chromium", 900)],
		}),
	).toBe(
		"linux has 5,845 CVEs, 200 are listed. php has more CVEs than the 200 that are listed. chromium has 900 CVEs, 200 are listed. 2 more packages have more CVEs than the CVE service lists. The counts are a lower limit.",
	);
	expect(listCutText({ items_cut: 1 })).toBe(
		"1 package has more CVEs than the CVE service lists. The counts are a lower limit.",
	);
	expect(listCutText({ items_cut: 0, cut_lists: [] })).toBeNull();
});

it("counts what a host still lists after a package report", () => {
	const host = {
		cut_lists: [
			{ package: "linux", listed: 200, total: 5845 },
			{ package: "php", listed: 200, total: 900 },
		],
	};
	const row = (cve_id, name) => ({ cve_id, package: name });
	const now = (vulns, items_cut) =>
		listCutText(cutListsNow({ ...host, items_cut }, vulns));
	expect(now([row("1", "linux"), row("1", "linux"), row("2", "php")], 2)).toBe(
		"linux has 5,845 CVEs, 1 is listed. php has 900 CVEs, 1 is listed. The counts are a lower limit.",
	);
	expect(now([row("2", "curl")], 2)).toBe(
		"linux has 5,845 CVEs, 0 are listed. php has 900 CVEs, 0 are listed. The counts are a lower limit.",
	);
	expect(now([], 3)).toMatch(/1 more package has more CVEs than/);
	expect(listCutText(cutListsNow({}, []))).toBeNull();
});

it("names what the counts of a host lack", () => {
	const text = (host) => hostLimitText({ counts_incomplete: true, ...host });
	expect(text({ items_cut: 2 })).toBe(
		"This is a lower limit: the CVE service does not list every CVE of some packages.",
	);
	expect(text({ results_incomplete: true })).toBe(
		"This is a lower limit: a scan could not check everything.",
	);
	expect(text({ items_cut: 2, results_incomplete: true })).toBe(
		"This is a lower limit: the CVE service does not list every CVE of some packages, or a scan could not check everything.",
	);
	expect(hostLimitText({ items_cut: 0 })).toBeNull();
});

it("says at least in the sentence about the last scan", () => {
	const scan = { status: "completed", finished_at: "2026-12-03T12:00:00Z" };
	expect(lastScanSummary({ ...scan, cves_found: 200, items_cut: 1 })).toMatch(
		/, at least 200 CVEs found\.$/,
	);
	expect(lastScanSummary({ ...scan, cves_found: 200 })).toMatch(
		/, 200 CVEs found\.$/,
	);
});

const expectNoTick = (region, text) => {
	const box = screen.getByRole("region", { name: region });
	expect(within(box).getByText(text)).toBeInTheDocument();
	expect(box.querySelector(".lucide-circle-check-big")).toBeNull();
	expect(box.querySelector('[class*="bg-success"]')).toBeNull();
	expect(box).not.toHaveTextContent("Nothing to do");
};

it("keeps the tick where the counts are complete", async () => {
	vi.restoreAllMocks();
	show(
		<OverviewTab
			summary={{ totals: {} }}
			actions={[]}
			todo={{}}
			goTo={vi.fn()}
		/>,
	);
	const box = screen.getByRole("region", { name: "What to do next" });
	expect(box).toHaveTextContent("Nothing to do right now");
	expect(box.querySelector(".lucide-circle-check-big")).not.toBeNull();
	expect(
		nothingFoundText({
			cut_moved: [{ package: "linux-image-6.8", kernel: true }],
		}),
	).toBe("Nothing found so far. Scan again to check the new kernel.");
});

const movedHost = {
	host_id: "h1",
	hostname: "web1",
	scanned: true,
	cves: 0,
	counts_incomplete: true,
	items_cut: 1,
	cut_lists: [],
	cut_moved: [{ package: "linux", kernel: false }],
};
const MOVED =
	"linux has another version since the last scan, so more CVEs can apply.";

it("gives no all-clear for a host whose cut package was updated since", async () => {
	vi.restoreAllMocks();
	vi.spyOn(vulnAPI, "getActions").mockResolvedValue([]);
	vi.spyOn(vulnAPI, "getHostScan").mockResolvedValue({});
	vi.spyOn(vulnAPI, "getHost").mockResolvedValue({
		host: movedHost,
		vulnerabilities: [],
		last_scan: {
			status: "completed",
			items_cut: 1,
			cut_lists: [{ package: "linux", listed: 200, total: 5845 }],
		},
	});
	show(<HostVulnerabilitiesTab hostId="h1" hostName="web1" />);
	expect(await screen.findByText("No CVEs found so far")).toBeInTheDocument();
	expect(screen.queryByText("No known vulnerabilities")).toBeNull();
	expect(screen.getAllByText(MOVED).length).toBeGreaterThan(0);
	expect(screen.queryByText(/5,845/)).toBeNull();
	expect(screen.getByText("CVEs on this host (0+)")).toBeInTheDocument();
	expectNoTick(
		"What to do on this host",
		"Nothing found so far. Scan again to check the new version.",
	);
});

it("gives no all-clear in empty lists and on the dashboard", async () => {
	vi.restoreAllMocks();
	vi.spyOn(vulnAPI, "getCves").mockResolvedValue({
		items: [],
		total: 0,
		...cut,
	});
	vi.spyOn(vulnAPI, "getPackages").mockResolvedValue([]);
	vi.spyOn(vulnAPI, "getServerNames").mockResolvedValue({});
	for (const [ui, text, clear] of [
		[
			<CvesTab key="c" onOpenCve={vi.fn()} />,
			"No CVEs found so far",
			"No open CVEs",
		],
		[
			<PackagesTab key="p" todo={{}} onViewCves={vi.fn()} />,
			"No CVEs found so far",
			"No vulnerable packages",
		],
		[
			<ActionsTab key="a" actions={[]} todo={{}} onViewCve={vi.fn()} />,
			"No actions found so far",
			"No actions needed",
		],
	]) {
		const { unmount } = show(ui);
		expect(await screen.findByText(text)).toBeInTheDocument();
		expect(screen.queryByText(clear)).toBeNull();
		unmount();
	}
	show(
		<OverviewTab
			summary={{
				...cut,
				totals: {},
				fixability: {},
				severity_by_host: [],
				top_packages: [],
			}}
			actions={[]}
			todo={{}}
			goTo={vi.fn()}
		/>,
	);
	expect(screen.getAllByText("No CVEs found so far")).toHaveLength(2);
	expectNoTick(
		"What to do next",
		"Nothing found so far, but more CVEs can apply.",
	);
	expect(screen.queryByText(/^No vulnerab/)).toBeNull();
});

it("says what changed since the last scan", () => {
	expect(hostLimitText(movedHost)).toBe(MOVED);
	expect(
		hostLimitText({
			...movedHost,
			items_cut: 7,
			cut_moved: ["a", "b", "c", "d", "e"]
				.map((name) => ({ package: name, kernel: false }))
				.concat({ package: "linux-image-6.8", kernel: true }),
		}),
	).toBe(
		"This is a lower limit: the CVE service does not list every CVE of some packages. The host runs another kernel since the last scan, so more CVEs can apply. a, b, c and 2 more packages have another version since the last scan, so more CVEs can apply.",
	);
	expect(
		packageLimitText({ name: "linux", version_changed: true, ...cut }),
	).toBe(
		"linux has another version on a host since its last scan, so more CVEs can apply. The counts are a lower limit.",
	);
});

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
	dashboardAPI,
	formatDate,
	hostGroupsAPI,
	setGlobalTimezone,
} from "../../utils/api";
import HostVulnerabilitiesTab from "../vulnerabilities/HostVulnerabilitiesTab";
import { RelativeTime, ShortTime } from "../vulnerabilities/shared";
import Vulnerabilities from "../vulnerabilities/Vulnerabilities";
import VulnerabilitiesOverview from "../vulnerabilities/VulnerabilitiesOverview";
import {
	scanErrorMessage,
	scanResultMessage,
	vulnAPI,
} from "../vulnerabilities/vulnApi";
import {
	actionsFixture,
	cveDetailFixture,
	cvesFixture,
	summaryFixture,
} from "./fixtures/vulnerabilities";

const toast = vi.hoisted(() => ({
	success: vi.fn(),
	error: vi.fn(),
	warning: vi.fn(),
	info: vi.fn(),
}));
const auth = vi.hoisted(() => ({
	manage: true,
	patch: true,
	reboot: true,
	module: true,
}));
const patchWizard = vi.hoisted(() => ({ props: null }));

vi.mock("../../contexts/ToastContext", () => ({ useToast: () => toast }));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		canManageHosts: () => auth.manage,
		canManagePatching: () => auth.patch,
		canRebootHosts: () => auth.reboot,
		hasModule: () => auth.module,
		hasPermission: () => true,
		canManageLicense: () => true,
		entitlements: { modules: { pmvas: auth.module ? "active" : "absent" } },
	}),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: {} }),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isDark: false, isGlass: false }),
	useThemeOptional: () => null,
}));
vi.mock("react-chartjs-2", () => ({
	Doughnut: () => <div data-testid="doughnut" />,
	Line: () => <div data-testid="line" />,
}));
vi.mock("../../components/PatchWizard", () => ({
	default: (props) => {
		patchWizard.props = props;
		return <div data-testid="patch-wizard" />;
	},
}));
vi.mock("../vulnerabilities/vulnApi", async (importOriginal) => {
	const mod = await importOriginal();
	return {
		...mod,
		vulnAPI: {
			getSummary: vi.fn(),
			getActions: vi.fn(),
			getCves: vi.fn(),
			getCve: vi.fn(),
			getInstalls: vi.fn(() => Promise.resolve([])),
			getAllAffected: vi.fn(),
			getServerNames: vi.fn(),
			getPackages: vi.fn(() => Promise.resolve([])),
			getHosts: vi.fn(() => Promise.resolve([])),
			getHost: vi.fn(),
			getFindings: vi.fn(() => Promise.resolve([])),
			getScans: vi.fn(() => Promise.resolve([])),
			scan: vi.fn(),
		},
	};
});

const endWizard = (info) =>
	act(() => {
		patchWizard.props.onSuccess("patch", info);
		patchWizard.props.onClose();
	});

const renderPage = (url = "/vulnerabilities") => {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={client}>
			<MemoryRouter initialEntries={[url]}>
				<Vulnerabilities />
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

const renderOverview = () => {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={client}>
			<MemoryRouter initialEntries={["/?tab=vulnerabilities"]}>
				<Routes>
					<Route path="/" element={<VulnerabilitiesOverview />} />
					<Route path="/vulnerabilities" element={<Vulnerabilities />} />
				</Routes>
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

const install = (host_id, pkg, status = "fixable") => ({
	host_id,
	name: "openssl",
	package: pkg,
	source: "package",
	status,
	installed_version: "1",
	candidate_version: "2",
});

describe("Vulnerabilities page", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		auth.manage = true;
		auth.patch = true;
		auth.reboot = true;
		auth.module = true;
		patchWizard.props = null;
		vulnAPI.getSummary.mockResolvedValue(summaryFixture);
		vulnAPI.getActions.mockResolvedValue(actionsFixture);
		vulnAPI.getCves.mockResolvedValue(cvesFixture);
		vulnAPI.getCve.mockResolvedValue(cveDetailFixture);
		vulnAPI.scan.mockResolvedValue({
			queued: [
				{ host_id: "h-web", hostname: "web-01" },
				{ host_id: "h-db", hostname: "db-01" },
			],
			skipped: [],
		});
	});

	it("leads the overview with ranked actions and their impact", async () => {
		renderOverview();
		const next = await screen.findByRole("region", {
			name: /what to do next/i,
		});
		await within(next).findByText("Update openssl");
		const items = within(next).getAllByRole("listitem");
		expect(items[0]).toHaveTextContent("Update openssl 14 CVEs, 3 hosts");
		expect(items[1]).toHaveTextContent(
			"Restart to use installed updates 12 CVEs, db-01",
		);
		expect(screen.getByText("Threat map: hosts by risk")).toBeInTheDocument();
		expect(screen.getByText("Can it be fixed?")).toBeInTheDocument();
		expect(screen.getByText("Top vulnerable packages")).toBeInTheDocument();
	});

	it("hands a patchable action to the existing patch wizard, locked to its hosts", async () => {
		vulnAPI.getInstalls.mockResolvedValue([
			install("h-web", "libssl3"),
			install("h-db", "openssl-libs"),
			install("h-ci", "libssl3"),
			install("h-ci", "openssl", "not_offered"),
		]);
		renderPage();
		const [button] = await screen.findAllByRole("button", {
			name: "Patch: Update openssl on 3 hosts",
		});
		expect(
			screen.queryByRole("button", { name: /^patch: restart/i }),
		).not.toBeInTheDocument();
		fireEvent.click(button);
		await screen.findByTestId("patch-wizard");
		expect(patchWizard.props).toMatchObject({
			mode: "trigger",
			patchType: "patch_package",
			packageNames: ["libssl3", "openssl-libs"],
			packagesByHost: {
				"h-web": ["libssl3"],
				"h-db": ["openssl-libs"],
				"h-ci": ["libssl3"],
			},
			lockHosts: true,
			lockPackages: true,
		});
		expect(patchWizard.props.presetHosts.map((h) => h.id)).toEqual([
			"h-web",
			"h-db",
			"h-ci",
		]);
	});

	it("offers patching, selection and reboots only to users who may do them", async () => {
		auth.manage = false;
		auth.patch = false;
		auth.reboot = false;
		renderPage();
		await screen.findAllByText("Update openssl");
		for (const name of [/^patch(:| selected)/i, /^select/i, /^reboot/i])
			expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
		expect(
			screen.getAllByRole("button", {
				name: "Details: Update openssl on 3 hosts",
			}).length,
		).toBeGreaterThan(0);
		expect(
			screen.queryByRole("button", { name: /scan all hosts now/i }),
		).not.toBeInTheDocument();
	});

	it("opens a package with its hosts and patches the chosen packages", async () => {
		const pkg = (name, rest) => ({
			name,
			binaries: [name],
			cves: 3,
			critical: 1,
			high: 0,
			hosts: 2,
			max_severity: "critical",
			fixable: 3,
			fix_version: "2",
			...rest,
		});
		vulnAPI.getPackages.mockResolvedValue([
			pkg("openssl"),
			pkg("rpcbind", { fixable: 0, no_fix: 1, fix_version: null }),
		]);
		vulnAPI.getInstalls.mockResolvedValue([
			{ ...install("h1", "libssl3"), hostname: "alpha" },
			{ ...install("h2", "libssl3", "not_offered"), hostname: "beta" },
		]);
		renderPage("/vulnerabilities?tab=packages");
		const table = await screen.findByRole("table", { name: "Packages" });
		expect(
			within(table).queryByRole("button", { name: "Select rpcbind" }),
		).not.toBeInTheDocument();
		fireEvent.click(within(table).getByRole("button", { name: "openssl" }));
		const dialog = await screen.findByRole("dialog", { name: "openssl" });
		expect(await within(dialog).findByText("beta")).toBeInTheDocument();
		fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
		fireEvent.click(
			within(table).getByRole("button", { name: "Select openssl" }),
		);
		fireEvent.click(screen.getByRole("button", { name: "Patch selected (1)" }));
		await screen.findByTestId("patch-wizard");
		expect(patchWizard.props.presetHosts.map((h) => h.id)).toEqual(["h1"]);
		expect(patchWizard.props.packageNames).toEqual(["libssl3"]);
	});

	describe("with a filter by host or group", () => {
		const scope = { host_id: undefined, group_id: "g1" };
		const row = (id, status = "fixable") => ({
			host_id: id,
			hostname: id,
			package: "openssl",
			source: "package",
			status,
		});

		beforeEach(() => {
			vulnAPI.getCves.mockResolvedValue({
				...cvesFixture,
				items: [{ ...cvesFixture.items[0], can_patch: true }],
			});
			vulnAPI.getAllAffected.mockImplementation(async (_, where) =>
				where?.group_id ? [row("h-db")] : [row("h-web"), row("h-db")],
			);
		});

		it("patches a CVE from its row only on those hosts", async () => {
			renderPage("/vulnerabilities?tab=cves&group_id=g1");
			fireEvent.click(
				(
					await screen.findAllByRole("button", { name: "Patch CVE-2026-0001" })
				)[0],
			);
			await screen.findByTestId("patch-wizard");
			expect(vulnAPI.getAllAffected).toHaveBeenCalledWith(
				"CVE-2026-0001",
				scope,
			);
			expect(patchWizard.props.presetHosts.map((h) => h.id)).toEqual(["h-db"]);
		});

		it("shows and patches only those hosts in the panel", async () => {
			vulnAPI.getCve.mockResolvedValue({
				...cveDetailFixture,
				affected: [row("h-db")],
				total: 1,
				fixable_hosts: 1,
			});
			renderPage("/vulnerabilities?tab=cves&group_id=g1&cve=CVE-2026-0001");
			const dialog = await screen.findByRole("dialog");
			fireEvent.click(
				await within(dialog).findByRole("button", { name: "Patch 1 host" }),
			);
			await screen.findByTestId("patch-wizard");
			expect(vulnAPI.getCve).toHaveBeenCalledWith("CVE-2026-0001", scope);
			expect(patchWizard.props.presetHosts.map((h) => h.id)).toEqual(["h-db"]);
		});

		it("lists, counts and patches actions only for those hosts", async () => {
			const scoped = {
				...actionsFixture[1],
				impact: { cves: 3 },
				hosts: [{ id: "h-db", hostname: "db-01" }],
			};
			vulnAPI.getActions.mockImplementation(async (where) =>
				where?.host_id ? [scoped] : actionsFixture,
			);
			renderPage("/vulnerabilities?tab=actions&host_id=h-db");
			fireEvent.click(
				(await screen.findAllByRole("button", { name: "Update openssl" }))[0],
			);
			const dialog = await screen.findByRole("dialog", {
				name: "Update openssl",
			});
			expect(
				within(dialog).getByText("CVEs fixed by this (3)"),
			).toBeInTheDocument();
			expect(vulnAPI.getCves).toHaveBeenCalledWith(
				expect.objectContaining({ host_id: "h-db" }),
			);
			fireEvent.click(
				within(dialog).getByRole("button", {
					name: "Patch openssl on 1 host",
				}),
			);
			await screen.findByTestId("patch-wizard");
			expect(patchWizard.props.presetHosts.map((h) => h.id)).toEqual(["h-db"]);
		});
	});

	it("names the hosts that are left when part of the first run failed", async () => {
		vulnAPI.getInstalls.mockResolvedValue([
			...["h-web", "h-ci"].flatMap((h) =>
				Array.from({ length: 143 }, (_, i) => install(h, `p${i}`)),
			),
			install("h-db", "openssl-libs"),
		]);
		renderPage();
		fireEvent.click(
			(
				await screen.findAllByRole("button", {
					name: "Patch: Update openssl on 3 hosts",
				})
			)[0],
		);
		fireEvent.click(
			await screen.findByRole("button", {
				name: "Patch all updates on 2 hosts",
			}),
		);
		await screen.findByTestId("patch-wizard");
		endWizard({ runs: [{ hostId: "h-web", runId: "r1" }], deferred: true });
		const next = await screen.findByRole("dialog", {
			name: "Still to do: 1 host",
		});
		expect(next).toHaveTextContent("No run was made for 1 host: ci-runner.");
		expect(within(next).getByRole("listitem")).toHaveTextContent("db-01");
	});

	it("still counts the hosts outside the chosen group after the first run", async () => {
		const hosts = Array.from({ length: 812 }, (_, i) => `h${i}`);
		vi.spyOn(hostGroupsAPI, "list").mockResolvedValue({
			data: [{ id: "big", name: "Big" }],
		});
		vi.spyOn(hostGroupsAPI, "getHosts").mockResolvedValue({
			data: hosts.slice(0, 400).map((id) => ({ id })),
		});
		vulnAPI.getActions.mockResolvedValue([
			{
				...actionsFixture[1],
				hosts: hosts.map((id) => ({ id, hostname: id })),
			},
		]);
		vulnAPI.getInstalls.mockResolvedValue([
			...Array.from({ length: 143 }, (_, i) => install("h0", `p${i}`)),
			...hosts.slice(1).map((h) => install(h, "openssl")),
		]);
		renderPage();
		fireEvent.click(
			(
				await screen.findAllByRole("button", {
					name: "Patch: Update openssl on 812 hosts",
				})
			)[0],
		);
		fireEvent.click(
			await screen.findByRole("button", { name: "Patch the other 811 hosts" }),
		);
		const groups = await screen.findByRole("dialog", {
			name: "This needs 811 hosts; one run takes 500",
		});
		await within(groups).findByRole("option", { name: "Big" });
		fireEvent.change(within(groups).getByLabelText("Host group"), {
			target: { value: "big" },
		});
		fireEvent.click(
			await screen.findByRole("button", { name: "Patch 399 hosts" }),
		);
		await screen.findByTestId("patch-wizard");
		endWizard({ runs: [{ hostId: "h1", runId: "r1" }], deferred: false });
		const next = await screen.findByRole("dialog", {
			name: "Still to do: 413 hosts",
		});
		expect(next).toHaveTextContent(
			"1 host needs more packages than one run can install.",
		);
		expect(next).toHaveTextContent(
			"412 hosts outside the group you chose are not patched now.",
		);
		fireEvent.click(
			within(next).getByRole("button", { name: "Patch all updates on 1 host" }),
		);
		await screen.findByTestId("patch-wizard");
		expect(patchWizard.props.presetHosts.map((h) => h.id)).toEqual(["h0"]);
		vi.restoreAllMocks();
	});

	it("says before the wizard opens that a host needs more than one run can hold", async () => {
		vulnAPI.getInstalls.mockResolvedValue([
			...Array.from({ length: 143 }, (_, i) => install("h-web", `p${i}`)),
			install("h-db", "openssl-libs"),
		]);
		renderPage();
		const open = async () =>
			fireEvent.click(
				(
					await screen.findAllByRole("button", {
						name: "Patch: Update openssl on 3 hosts",
					})
				)[0],
			);
		await open();
		let dialog = await screen.findByRole("dialog", {
			name: "More than 100 packages on 1 host",
		});
		expect(dialog).toHaveTextContent("143 packages");
		expect(screen.queryByTestId("patch-wizard")).toBeNull();
		fireEvent.click(
			within(dialog).getByRole("button", {
				name: "Patch all updates on 1 host",
			}),
		);
		await screen.findByTestId("patch-wizard");
		expect(patchWizard.props).toMatchObject({
			patchType: "patch_all",
			lockHosts: true,
			presetHosts: [{ id: "h-web" }],
		});
		endWizard({ runs: [{ hostId: "h-web", runId: "r1" }], deferred: false });
		const next = await screen.findByRole("dialog", {
			name: "Still to do: 1 host",
		});
		expect(screen.queryByTestId("patch-wizard")).toBeNull();
		fireEvent.click(within(next).getByRole("button", { name: "Patch 1 host" }));
		await screen.findByTestId("patch-wizard");
		expect(patchWizard.props).toMatchObject({
			patchType: "patch_package",
			presetHosts: [{ id: "h-db" }],
		});
		act(() => patchWizard.props.onClose());
		expect(screen.queryByRole("dialog")).toBeNull();
		await open();
		dialog = await screen.findByRole("dialog", { name: /more than 100/i });
		fireEvent.click(
			within(dialog).getByRole("button", { name: "Patch the other host" }),
		);
		await screen.findByTestId("patch-wizard");
		expect(patchWizard.props).toMatchObject({
			patchType: "patch_package",
			packageNames: ["openssl-libs"],
			presetHosts: [{ id: "h-db" }],
		});
	});

	it("says before the wizard opens that one run cannot take this many hosts, and narrows by group", async () => {
		const hosts = Array.from({ length: 812 }, (_, i) => `h${i}`);
		const members = { big: hosts.slice(0, 501), small: hosts.slice(810) };
		vi.spyOn(hostGroupsAPI, "list").mockResolvedValue({
			data: [
				{ id: "big", name: "Big" },
				{ id: "small", name: "Small" },
			],
		});
		vi.spyOn(hostGroupsAPI, "getHosts").mockImplementation(async (id) => ({
			data: members[id].map((h) => ({ id: h })),
		}));
		vulnAPI.getActions.mockResolvedValue([
			{
				...actionsFixture[1],
				hosts: hosts.map((id) => ({ id, hostname: id })),
			},
		]);
		vulnAPI.getInstalls.mockResolvedValue(
			hosts.map((h) => install(h, "openssl")),
		);
		renderPage();
		fireEvent.click(
			(
				await screen.findAllByRole("button", {
					name: "Patch: Update openssl on 812 hosts",
				})
			)[0],
		);
		const dialog = await screen.findByRole("dialog", {
			name: "This needs 812 hosts; one run takes 500",
		});
		expect(screen.queryByTestId("patch-wizard")).toBeNull();
		await within(dialog).findByRole("option", { name: "Big" });
		const choose = (value) =>
			fireEvent.change(within(dialog).getByLabelText("Host group"), {
				target: { value },
			});
		expect(
			within(dialog).getByRole("button", { name: "Patch" }),
		).toBeDisabled();
		choose("big");
		await within(dialog).findByText(/501 of these hosts.*still too many/);
		expect(
			within(dialog).getByRole("button", { name: "Patch" }),
		).toBeDisabled();
		const pages = [hosts.slice(501, 600), hosts.slice(600, 612)];
		const getHosts = vi
			.spyOn(dashboardAPI, "getHosts")
			.mockImplementation(async ({ offset }) => ({
				data: {
					items: pages[offset === 0 ? 0 : 1].map((id) => ({ id })),
					total: 111,
				},
			}));
		choose("ungrouped");
		await within(dialog).findByText(/111 hosts in no group/);
		expect(getHosts.mock.calls.map(([p]) => [p.group, p.offset])).toEqual([
			["ungrouped", 0],
			["ungrouped", 99],
		]);
		expect(
			within(dialog).getByRole("button", { name: "Patch 111 hosts" }),
		).toBeEnabled();
		choose("small");
		await within(dialog).findByText(/2 hosts in this group/);
		fireEvent.click(
			within(dialog).getByRole("button", { name: "Patch 2 hosts" }),
		);
		await screen.findByTestId("patch-wizard");
		expect(patchWizard.props.presetHosts.map((h) => h.id)).toEqual([
			"h810",
			"h811",
		]);
		vi.restoreAllMocks();
	});

	it.each([
		["cves", "getCves", "No open CVEs"],
		["scans", "getScans", "No scans yet"],
	])(
		"gives no all-clear on %s while loading or after an error",
		async (tab, method, clear) => {
			let fail;
			vulnAPI[method].mockImplementation((p) =>
				p.search
					? Promise.resolve({ items: [], total: 0 })
					: new Promise((_, reject) => {
							fail = reject;
						}),
			);
			renderPage(`/vulnerabilities?tab=${tab}&search=nothing`);
			await screen.findByText(/match your filters/);
			fireEvent.click(screen.getByRole("button", { name: "Clear filters" }));
			await waitFor(() => expect(fail).toBeDefined());
			expect(screen.queryByText(clear)).toBeNull();
			await act(async () => fail(new Error("boom")));
			expect(await screen.findByText("boom")).toBeInTheDocument();
			expect(screen.queryByText(clear)).toBeNull();
		},
	);

	it("gives no all-clear when an empty list could not be refreshed", async () => {
		vulnAPI.getPackages.mockResolvedValueOnce([]);
		renderPage("/vulnerabilities?tab=packages");
		await screen.findByText("No vulnerable packages");
		vulnAPI.getPackages.mockRejectedValue(new Error("boom"));
		fireEvent.click(
			screen.getByRole("button", { name: "Refresh vulnerability data" }),
		);
		expect(await screen.findByText("boom")).toBeInTheDocument();
		expect(screen.queryByText("No vulnerable packages")).toBeNull();
		vulnAPI.getPackages.mockResolvedValue([]);
	});

	it("opens the known exploited CVEs of a host from the Hosts tab", async () => {
		vulnAPI.getHosts.mockResolvedValueOnce([
			{ host_id: "h-web", hostname: "web-01", scanned: true, kev: 2 },
		]);
		renderPage("/vulnerabilities?tab=hosts");
		fireEvent.click(
			(
				await screen.findAllByRole("button", {
					name: "View known exploited CVEs on web-01",
				})
			)[0],
		);
		await waitFor(() =>
			expect(vulnAPI.getCves).toHaveBeenCalledWith(
				expect.objectContaining({
					host_id: "h-web",
					kev: "true",
					severity: undefined,
				}),
			),
		);
	});

	it("patches the chosen actions in one go", async () => {
		const upgrade = (id, hosts, packages) => ({
			...actionsFixture[1],
			id: `upgrade_package:${id}`,
			hosts: hosts.map((h) => ({ id: h, hostname: h })),
			packages,
		});
		vulnAPI.getActions.mockResolvedValue([
			upgrade("openssl", ["h1", "h2"], ["openssl"]),
			upgrade("curl", ["h2"], ["curl"]),
			upgrade("rsync", ["h3"], ["rsync"]),
		]);
		vulnAPI.getInstalls.mockResolvedValue([
			install("h1", "openssl"),
			install("h2", "openssl"),
			{ ...install("h2", "curl"), name: "curl" },
			{ ...install("h1", "curl"), name: "curl" },
		]);
		renderPage();
		const table = await screen.findByRole("table", { name: "Actions" });
		const patch = screen.getByRole("button", { name: "Patch selected (0)" });
		expect(patch).toBeDisabled();
		for (const name of ["Select Update openssl", "Select Update curl"])
			fireEvent.click(within(table).getByRole("button", { name }));
		fireEvent.click(screen.getByRole("button", { name: "Patch selected (2)" }));
		await screen.findByTestId("patch-wizard");
		expect(vulnAPI.getInstalls).toHaveBeenCalledWith(["openssl", "curl"]);
		expect(patchWizard.props.packagesByHost).toEqual({
			h1: ["openssl"],
			h2: ["curl", "openssl"],
		});
	});

	it("opens an action from the address and steps through the list with the arrow keys", async () => {
		renderPage("/vulnerabilities?tab=actions&action=upgrade_package:openssl");
		const dialog = await screen.findByRole("dialog", {
			name: "Update openssl",
		});
		expect(
			within(dialog).getByText(/Fixes a known exploited remote code/),
		).toBeInTheDocument();
		fireEvent.keyDown(dialog, { key: "ArrowDown" });
		expect(
			await screen.findByRole("dialog", {
				name: "Restart to use installed updates",
			}),
		).toBeInTheDocument();
		fireEvent.keyDown(document.body, { key: "ArrowUp" });
		expect(
			await screen.findByRole("dialog", { name: "Update openssl" }),
		).toBeInTheDocument();
	});

	it("filters the action plan by kind", async () => {
		renderPage("/vulnerabilities?tab=actions");
		await screen.findAllByText("Turn on the firewall");
		fireEvent.click(
			screen.getByRole("button", { name: /^Restart needed\s*1$/ }),
		);
		await waitFor(() =>
			expect(
				screen.queryByText("Turn on the firewall"),
			).not.toBeInTheDocument(),
		);
		expect(
			screen.getAllByText("Restart to use installed updates").length,
		).toBeGreaterThan(0);
	});

	it("loads the full advisory only when asked", async () => {
		renderPage("/vulnerabilities?tab=cves&cve=CVE-2026-0001");
		const dialog = await screen.findByRole("dialog");
		await within(dialog).findByText("Remote code execution in openssl.");
		expect(vulnAPI.getCve).toHaveBeenCalledTimes(1);
		expect(vulnAPI.getCve).toHaveBeenLastCalledWith("CVE-2026-0001", undefined);
		vulnAPI.getCve.mockResolvedValueOnce({
			...cveDetailFixture,
			cve: {
				...cveDetailFixture.cve,
				full: { details: "Full advisory text." },
				full_fetched_at: "2026-11-11T03:00:00Z",
			},
		});
		fireEvent.click(
			within(dialog).getByRole("button", { name: /load full advisory/i }),
		);
		await within(dialog).findByText("Full advisory text.");
		expect(vulnAPI.getCve).toHaveBeenLastCalledWith("CVE-2026-0001", {
			full: true,
		});
	});

	it("shows the affected rows of a CVE in pages and patches all of them", async () => {
		const row = (n, status = "fixable") => ({
			host_id: `h${n}`,
			hostname: `host-${n}`,
			package: `pkg-${n}`,
			installed_version: "1",
			fixed_version: "2",
			status,
		});
		const page = (affected, n) => ({
			...cveDetailFixture,
			affected,
			total: 3,
			page: n,
			page_size: 2,
			hosts: 3,
			fixable_hosts: 2,
			fixed_versions: ["2", "3"],
		});
		vulnAPI.getCve.mockImplementation(async (_, { page: n = 1 } = {}) =>
			n === 1 ? page([row(1), row(2, "no_fix")], 1) : page([row(3)], 2),
		);
		vulnAPI.getAllAffected.mockResolvedValue([
			row(1),
			row(2, "no_fix"),
			row(3),
		]);
		renderPage("/vulnerabilities?tab=cves&cve=CVE-2026-0001");
		const dialog = await screen.findByRole("dialog");
		expect(await within(dialog).findByText("2 of 3 shown")).toBeInTheDocument();
		fireEvent.click(within(dialog).getByRole("button", { name: "Show more" }));
		expect(
			(await within(dialog).findAllByText("host-3")).length,
		).toBeGreaterThan(0);
		expect(within(dialog).queryByText(/of 3 shown/)).not.toBeInTheDocument();
		expect(
			within(dialog).getByRole("button", { name: "Patch 2 hosts" }),
		).toBeInTheDocument();
	});

	it("does not open the patch window after the CVE was closed", async () => {
		vulnAPI.getCve.mockResolvedValue({
			...cveDetailFixture,
			total: 2,
			fixable_hosts: 2,
		});
		let answer;
		vulnAPI.getAllAffected.mockReturnValue(
			new Promise((resolve) => {
				answer = resolve;
			}),
		);
		renderPage("/vulnerabilities?tab=cves&cve=CVE-2026-0001");
		const dialog = await screen.findByRole("dialog");
		fireEvent.click(
			await within(dialog).findByRole("button", { name: "Patch 2 hosts" }),
		);
		await waitFor(() => expect(vulnAPI.getAllAffected).toHaveBeenCalled());
		fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
		await waitFor(() =>
			expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
		);
		await act(async () => answer(cveDetailFixture.affected));
		expect(screen.queryByTestId("patch-wizard")).not.toBeInTheDocument();
	});

	it("passes CVE filters from the URL to the API", async () => {
		renderPage(
			"/vulnerabilities?tab=cves&severity=critical&kev=1&host_id=h-web&status=no_fix&sort=cvss&order=asc",
		);
		await screen.findAllByText("CVE-2026-0001");
		expect(vulnAPI.getCves).toHaveBeenCalledWith(
			expect.objectContaining({
				severity: "critical",
				kev: "true",
				host_id: "h-web",
				status: "no_fix",
				sort: "cvss",
				order: "asc",
				page: 1,
			}),
		);
		expect(screen.getByText(/Host: web-01/)).toBeInTheDocument();
	});

	it("does not carry a full-advisory request over to the next CVE", async () => {
		const view = renderPage("/vulnerabilities?tab=cves&cve=CVE-2026-0001");
		const dialog = await screen.findByRole("dialog");
		fireEvent.click(
			await within(dialog).findByRole("button", {
				name: /load full advisory/i,
			}),
		);
		await waitFor(() =>
			expect(vulnAPI.getCve).toHaveBeenCalledWith("CVE-2026-0001", {
				full: true,
			}),
		);
		fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
		await waitFor(() =>
			expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
		);
		vulnAPI.getCve.mockClear();
		fireEvent.click(
			within(view.container).getAllByRole("button", {
				name: "CVE-2026-0001",
			})[0],
		);
		await screen.findByRole("dialog");
		await waitFor(() => expect(vulnAPI.getCve).toHaveBeenCalled());
		expect(vulnAPI.getCve.mock.calls.filter((c) => c[1]?.full)).toHaveLength(0);
	});

	it("clears the search box and URL with Clear all", async () => {
		renderPage("/vulnerabilities?tab=cves&search=openssl&severity=high");
		const box = await screen.findByRole("searchbox", {
			name: /search cve, package/i,
		});
		expect(box).toHaveValue("openssl");
		fireEvent.click(screen.getByRole("button", { name: "Clear filters" }));
		await waitFor(() => expect(box).toHaveValue(""));
		await new Promise((r) => setTimeout(r, 600));
		expect(box).toHaveValue("");
		expect(vulnAPI.getCves).toHaveBeenLastCalledWith(
			expect.not.objectContaining({ search: "openssl" }),
		);
	});

	it("filters CVEs by fix status from the donut legend", async () => {
		renderOverview();
		fireEvent.click(
			await screen.findByRole("button", { name: /restart to apply: 12/i }),
		);
		await waitFor(() =>
			expect(vulnAPI.getCves).toHaveBeenCalledWith(
				expect.objectContaining({ status: "reboot_required" }),
			),
		);
	});

	it("keeps unconfirmed CVEs out of the ring, so that it adds up to Open CVEs", async () => {
		vulnAPI.getSummary.mockResolvedValue({
			...summaryFixture,
			totals: { ...summaryFixture.totals, cves: 100, unconfirmed: 210 },
			fixability: {
				fixable: 60,
				reboot: 5,
				not_offered: 15,
				no_fix: 12,
				fix_unknown: 8,
				unconfirmed: 210,
			},
		});
		renderOverview();
		const slices = await screen.findAllByRole("button", {
			name: /view these cves$/i,
		});
		const values = slices.map((b) => Number(/: (\d+)\./.exec(b.ariaLabel)[1]));
		expect(values).toEqual([60, 5, 15, 12, 8]);
		expect(values.reduce((a, b) => a + b)).toBe(100);
		expect(screen.getByText("+210 unconfirmed")).toBeInTheDocument();
	});

	it("explains a CVE that the distribution has not confirmed", async () => {
		const real = await vi.importActual("../vulnerabilities/vulnApi");
		vulnAPI.getCve.mockResolvedValue(
			real.normaliseCveDetail({
				cve: { id: "CVE-2026-0001", severity: "high" },
				affected: [{ host_id: "h1", package: "x", status: "unconfirmed" }],
				total: 1,
			}),
		);
		renderPage("/vulnerabilities?tab=cves&cve=CVE-2026-0001");
		const dialog = await screen.findByRole("dialog");
		expect(
			await within(dialog).findByText(/has not confirmed it/),
		).toBeInTheDocument();
		expect(within(dialog).queryByText("No fix yet")).toBeNull();
	});

	it("shows an error, not an all-clear, when the action plan fails", async () => {
		vulnAPI.getActions.mockRejectedValue(new Error("boom"));
		renderOverview();
		expect(
			await screen.findByText("Could not load the action plan"),
		).toBeInTheDocument();
		expect(
			screen.queryByText(/nothing to do right now/i),
		).not.toBeInTheDocument();
	});

	it("hides the metered full advisory from users who cannot manage hosts", async () => {
		auth.manage = false;
		renderPage("/vulnerabilities?tab=cves&cve=CVE-2026-0001");
		const dialog = await screen.findByRole("dialog");
		await within(dialog).findByText(/manage hosts permission can load it/i);
		expect(
			within(dialog).queryByRole("button", { name: /load full advisory/i }),
		).not.toBeInTheDocument();
	});

	it("adds an Unknown column to the threat map when hosts have unrated CVEs", async () => {
		vulnAPI.getSummary.mockResolvedValue({
			...summaryFixture,
			severity_by_host: [{ ...summaryFixture.severity_by_host[0], unknown: 7 }],
		});
		renderOverview();
		expect(
			await screen.findByRole("button", { name: "web-01: 7 unknown CVEs" }),
		).toBeInTheDocument();
	});

	it("asks to enrol a host when none exist", async () => {
		vulnAPI.getSummary.mockResolvedValue({
			...summaryFixture,
			totals: { ...summaryFixture.totals, hosts_total: 0, hosts_scanned: 0 },
		});
		renderPage();
		expect(
			await screen.findByText("Enrol a host to start"),
		).toBeInTheDocument();
		expect(screen.getByRole("link", { name: /go to hosts/i })).toHaveAttribute(
			"href",
			"/hosts",
		);
	});

	it("offers the first scan when hosts exist but none was scanned", async () => {
		vulnAPI.getSummary.mockResolvedValue({
			...summaryFixture,
			totals: { ...summaryFixture.totals, hosts_total: 4, hosts_scanned: 0 },
		});
		renderPage();
		fireEvent.click(
			await screen.findByRole("button", { name: /scan 4 hosts now/i }),
		);
		await waitFor(() =>
			expect(vulnAPI.scan).toHaveBeenCalledWith({ all: true }),
		);
		expect(toast.success).toHaveBeenCalled();
	});

	it("opens on the Actions tab now the overview lives on the dashboard", async () => {
		renderPage();
		const nav = await screen.findByRole("navigation", {
			name: "Vulnerability sections",
		});
		expect(
			within(nav).queryByRole("button", { name: /overview/i }),
		).not.toBeInTheDocument();
		expect(
			within(nav).getByRole("button", { name: /actions/i }),
		).toHaveAttribute("aria-current", "page");
	});

	it("shows the enrol prompt on the dashboard tab when no host exists", async () => {
		vulnAPI.getSummary.mockResolvedValue({
			...summaryFixture,
			totals: { ...summaryFixture.totals, hosts_total: 0, hosts_scanned: 0 },
		});
		renderOverview();
		expect(
			await screen.findByText("Enrol a host to start"),
		).toBeInTheDocument();
	});

	it("shows the licence wall on the dashboard tab without the pmvas module", () => {
		auth.module = false;
		renderOverview();
		expect(
			screen.getByText(/needs a licence that includes/i),
		).toBeInTheDocument();
		expect(vulnAPI.getSummary).not.toHaveBeenCalled();
	});

	it("shows the upgrade screen without the pmvas module", () => {
		auth.module = false;
		renderPage();
		expect(
			screen.getByText(/needs a licence that includes/i),
		).toBeInTheDocument();
		expect(vulnAPI.getSummary).not.toHaveBeenCalled();
	});
});

describe("scan messages", () => {
	it("reports queued and skipped hosts", () => {
		expect(
			scanResultMessage(
				{
					queued: [{ host_id: "a", hostname: "web-01" }],
					skipped: [{ host_id: "b", hostname: "db-01", reason: "offline" }],
				},
				{ host_ids: ["a", "b"] },
			),
		).toEqual({
			level: "warning",
			text: "Scan requested for 1 host. 1 skipped (agent offline).",
		});
		expect(
			scanResultMessage(
				{
					queued: [],
					skipped: [{ host_id: "a", reason: "daily_limit", limit: 1 }],
				},
				{ all: true },
			),
		).toEqual({
			level: "warning",
			text: "No scans started. Your licence allows 1 CVE scan per host a day. The next scan runs tomorrow.",
			licenceLink: true,
		});
		expect(
			scanResultMessage(
				{
					queued: [{ host_id: "a" }],
					skipped: [
						{ host_id: "b", reason: "offline" },
						{ host_id: "c", reason: "host_limit", limit: 25 },
					],
				},
				{ all: true },
			),
		).toEqual({
			level: "warning",
			text: "Scan requested for 1 host. 2 skipped. Your licence covers 25 hosts including Macs. Add a pack to cover more.",
			licenceLink: true,
		});
		expect(
			scanResultMessage(
				{
					queued: [],
					skipped: [{ host_id: "a", reason: "agent_update_required" }],
				},
				{ host_ids: ["a"] },
			),
		).toEqual({
			level: "warning",
			text: "No scans started: Please update agent first.",
		});
	});

	it("explains the daily scan limit", () => {
		expect(scanErrorMessage({ response: { status: 429, data: {} } })).toBe(
			"Too many requests. Try again later.",
		);
		expect(
			scanErrorMessage({
				response: { status: 429, data: { message: "Slow down, please." } },
			}),
		).toBe("Slow down, please.");
		expect(
			scanErrorMessage({
				response: { status: 429, data: { error: "Rate limited" } },
			}),
		).toBe("Rate limited");
		expect(
			scanErrorMessage({
				response: { status: 429, data: { limit: 2 } },
			}),
		).toBe(
			"Your licence allows 2 CVE scans per host a day. The next scan runs tomorrow.",
		);
		expect(
			scanErrorMessage({
				response: { status: 402, data: { limit_key: "pmvas", limit: 1 } },
			}),
		).toBe(
			"Your licence covers 1 host including Macs. Add a pack to cover more.",
		);
	});
});

describe("Vulnerabilities coverage on all-clear states", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		auth.manage = true;
		auth.module = true;
		vulnAPI.getSummary.mockResolvedValue({
			...summaryFixture,
			totals: { ...summaryFixture.totals, unconfirmed: 2 },
		});
		vulnAPI.getActions.mockResolvedValue([]);
		vulnAPI.getCves.mockResolvedValue({ items: [], total: 0 });
		vulnAPI.getPackages.mockResolvedValue([]);
		vulnAPI.getFindings.mockResolvedValue([]);
	});

	it("says a host is not scanned because of the licence host limit", async () => {
		vulnAPI.getHosts.mockResolvedValueOnce([
			{
				host_id: "h1",
				hostname: "web1",
				scanned: false,
				limit_reason: "host_limit",
				limit_value: 25,
			},
			{ host_id: "h2", hostname: "web2", scanned: false, limit_reason: null },
		]);
		renderPage("/vulnerabilities?tab=hosts");
		expect(
			(await screen.findAllByText("Not scanned: host limit")).length,
		).toBeGreaterThan(0);
		expect(
			screen.getByText(
				/Your licence covers 25 hosts including Macs\. Add a pack to cover more\./,
			),
		).toBeInTheDocument();
		expect(
			screen.getByRole("link", { name: "Open the PatchMon portal" }),
		).toHaveAttribute("href", "https://portal.patchmon.net");
		expect(screen.getAllByText("Not scanned").length).toBeGreaterThan(0);
	});

	it("explains on the host page why it was not scanned", async () => {
		vulnAPI.getHost.mockResolvedValueOnce({
			host: {
				host_id: "h1",
				hostname: "web1",
				scanned: false,
				limit_reason: "host_limit",
				limit_value: 3,
			},
		});
		const client = new QueryClient({
			defaultOptions: { queries: { retry: false } },
		});
		render(
			<QueryClientProvider client={client}>
				<MemoryRouter>
					<HostVulnerabilitiesTab hostId="h1" hostName="web1" />
				</MemoryRouter>
			</QueryClientProvider>,
		);
		expect(
			await screen.findByText(
				/Your licence covers 3 hosts including Macs\. Add a pack to cover more\./,
			),
		).toBeInTheDocument();
	});

	it.each([
		["partial", /The last scan is incomplete: the host has more than 60,000/],
		["failed", /The last scan did not finish\./],
	])("says on the host page that the last scan is %s", async (status, text) => {
		vulnAPI.getHost.mockResolvedValueOnce({
			host: { host_id: "h1", hostname: "web1", scanned: true },
			last_scan: { status, error: "the host has more than 60,000 entries" },
		});
		const client = new QueryClient({
			defaultOptions: { queries: { retry: false } },
		});
		render(
			<QueryClientProvider client={client}>
				<MemoryRouter>
					<HostVulnerabilitiesTab hostId="h1" hostName="web1" />
				</MemoryRouter>
			</QueryClientProvider>,
		);
		expect(await screen.findByText(text)).toBeInTheDocument();
	});

	it("says how many hosts the empty action plan covers", async () => {
		renderPage("/vulnerabilities?tab=actions");
		await screen.findByText("No actions needed");
		expect(await screen.findByTestId("coverage-note")).toHaveTextContent(
			"Checked 3 of 4 hosts. 1 host has not been scanned yet",
		);
	});

	it("qualifies an empty CVE list with coverage and unconfirmed matches", async () => {
		renderPage("/vulnerabilities?tab=cves");
		await screen.findByText("No open CVEs");
		const note = await screen.findByTestId("coverage-note");
		expect(note).toHaveTextContent("Checked 3 of 4 hosts");
		expect(note).toHaveTextContent("2 unconfirmed matches are not counted");
	});

	it("qualifies empty packages and exposure lists", async () => {
		renderPage("/vulnerabilities?tab=packages");
		await screen.findByText("No vulnerable packages");
		expect(await screen.findByTestId("coverage-note")).toHaveTextContent(
			"Checked 3 of 4 hosts",
		);
	});

	it("qualifies the overview's nothing-to-do panel", async () => {
		renderOverview();
		await screen.findByText(/Nothing to do right now/);
		const notes = await screen.findAllByTestId("coverage-note");
		expect(notes[0]).toHaveTextContent("Checked 3 of 4 hosts");
	});
});

describe("exact times", () => {
	afterEach(() => setGlobalTimezone(null));

	it("use the time zone of the organisation", () => {
		setGlobalTimezone("Asia/Tokyo");
		render(
			<>
				<ShortTime value="2026-11-11T20:30:00Z" />
				<RelativeTime value="2026-11-11T20:30:00Z" />
			</>,
		);
		const times = document.querySelectorAll("time");
		expect(times).toHaveLength(2);
		for (const t of times)
			expect(t.title).toBe(formatDate("2026-11-11T20:30:00Z", "Asia/Tokyo"));
	});
});

describe("the vulnerabilities of one host", () => {
	const vuln = (n, rest) => ({
		cve_id: `CVE-2026-000${n}`,
		severity: "high",
		package: "libssl3",
		source_package: "openssl",
		source: "package",
		status: "fixable",
		...rest,
	});
	const showHost = () =>
		render(
			<QueryClientProvider
				client={
					new QueryClient({ defaultOptions: { queries: { retry: false } } })
				}
			>
				<MemoryRouter initialEntries={["/hosts/h-db?tab=vulnerabilities"]}>
					<HostVulnerabilitiesTab hostId="h-db" hostName="db-01" />
				</MemoryRouter>
			</QueryClientProvider>,
		);

	beforeEach(() => {
		vi.clearAllMocks();
		auth.manage = true;
		auth.patch = true;
		auth.reboot = true;
		auth.module = true;
		patchWizard.props = null;
		vulnAPI.getActions.mockResolvedValue([
			{
				...actionsFixture[1],
				impact: { cves: 2 },
				hosts: [{ id: "h-db", hostname: "db-01" }],
				packages: ["openssl-libs"],
			},
			{ ...actionsFixture[0] },
		]);
		vulnAPI.getSummary.mockResolvedValue(summaryFixture);
		vulnAPI.getHost.mockResolvedValue({
			host: { host_id: "h-db", hostname: "db-01", scanned: true, risk: 61 },
			vulnerabilities: [
				vuln(1),
				vuln(2),
				vuln(3, { package: "rpcbind", source_package: "rpcbind" }),
			],
			listening: [
				{ port: 22, proto: "tcp", process: "sshd", public: true, cves: 4 },
				{ port: 5432, proto: "tcp", process: "postgres", public: false },
			],
			firewall: { active: true, default_inbound: "deny" },
			findings: [],
		});
	});

	it("lists only its own actions, with its own number of CVEs", async () => {
		showHost();
		const todo = await screen.findByRole("region", {
			name: "What to do on this host",
		});
		await within(todo).findByText("Update openssl");
		expect(todo).toHaveTextContent("Update openssl 2 CVEs");
		expect(vulnAPI.getActions).toHaveBeenCalledWith({ host_id: "h-db" });
		expect(
			within(todo).getByRole("link", { name: /view all 2 actions/i }),
		).toHaveAttribute("href", "/vulnerabilities?tab=actions&host_id=h-db");
	});

	it("patches only this host", async () => {
		showHost();
		fireEvent.click(
			await screen.findByRole("button", {
				name: "Patch: Update openssl on 1 host",
			}),
		);
		await screen.findByTestId("patch-wizard");
		expect(patchWizard.props.presetHosts.map((h) => h.id)).toEqual(["h-db"]);
		expect(patchWizard.props.packageNames).toEqual(["openssl-libs"]);
	});

	it("names the ports other machines can reach", async () => {
		showHost();
		const ports = await screen.findByRole("table", {
			name: "Reachable from the network",
		});
		expect(ports).toHaveTextContent("22/tcpsshdWhere the firewall allows4");
		expect(ports).not.toHaveTextContent("5432");
	});
});

describe("the monthly CVE limit", () => {
	const year = new Date().getFullYear() + 1;
	const resets_at = `${year}-02-01T00:00:00Z`;
	const again = `New results start again on 1 February ${year}.`;
	const showHost = (host, rest = {}) => {
		vulnAPI.getHost.mockResolvedValue({
			host: {
				host_id: "h1",
				hostname: "web1",
				scanned: true,
				not_checked: false,
				cve_limit: { resets_at, incomplete: false },
				last_scan_at: "2025-01-14T12:00:00Z",
				...host,
			},
			vulnerabilities: [],
			last_scan: { status: "failed", error: null, reason: "cve_limit" },
			...rest,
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
	};
	const cve = {
		cve_id: "CVE-2025-0001",
		severity: "high",
		package: "openssl",
		status: "fixable",
	};

	beforeEach(() => {
		vi.clearAllMocks();
		auth.module = true;
		vulnAPI.getActions.mockResolvedValue([]);
		vulnAPI.getSummary.mockResolvedValue(summaryFixture);
	});

	it("names both dates above results that stay", async () => {
		showHost({}, { vulnerabilities: [cve] });
		expect(
			await screen.findByText(
				`Monthly CVE limit reached. ${again} The results below are from 14 January 2025.`,
			),
		).toBeInTheDocument();
		expect(screen.getAllByText("CVE-2025-0001").length).toBeGreaterThan(0);
		expect(screen.queryByText(/The last scan did not finish/)).toBeNull();
	});

	it.each([null, "2025-02-01T00:00:00Z"])(
		"leaves out the date of new results: %s",
		async (at) => {
			showHost(
				{ cve_limit: { resets_at: at, incomplete: false } },
				{ vulnerabilities: [cve] },
			);
			expect(
				await screen.findByText(
					"Monthly CVE limit reached. The results below are from 14 January 2025.",
				),
			).toBeInTheDocument();
		},
	);

	it("does not call a host with an empty list clean", async () => {
		showHost({ not_checked: true });
		expect(
			await screen.findByRole("heading", { name: "Not checked yet" }),
		).toBeInTheDocument();
		expect(
			screen.getByText(`Monthly CVE limit reached. ${again}`),
		).toBeInTheDocument();
		expect(screen.queryByText("No known vulnerabilities")).toBeNull();
		expect(screen.queryByText(/Nothing to do on this host/)).toBeNull();
	});

	it("explains the first scan of a host", async () => {
		showHost({ scanned: false, not_checked: true, last_scan_at: null });
		expect(await screen.findByText("Not checked yet")).toBeInTheDocument();
		expect(
			screen.getByText(`Monthly CVE limit reached. ${again}`),
		).toBeInTheDocument();
	});

	it("says that new results can be incomplete", async () => {
		showHost(
			{ cve_limit: { resets_at, incomplete: true } },
			{ vulnerabilities: [cve] },
		);
		expect(
			await screen.findByText(
				`Monthly CVE limit reached, so CVEs can be missing here. ${again}`,
			),
		).toBeInTheDocument();
	});

	it("keeps the limit from a client login, but not that the host is not checked", async () => {
		showHost(
			{ cve_limit: null, not_checked: true },
			{ last_scan: { status: "failed", error: null } },
		);
		expect(
			await screen.findByRole("heading", { name: "Not checked yet" }),
		).toBeInTheDocument();
		expect(screen.queryByText(/Monthly CVE limit/)).toBeNull();
	});

	it.each([
		["Proxmox VE 9.1", { scanned: true }, [cve], 1],
		["Proxmox VE 9.1", { scanned: true }, [], 1],
		["Proxmox Backup Server 4.0", { scanned: false }, [], 1],
		["Debian GNU/Linux 13", { scanned: true }, [cve], 0],
	])(
		"names the unchecked kernel of %s, %j",
		async (os, host, vulnerabilities, shown) => {
			showHost(
				{ os, cve_limit: null, ...host },
				{ vulnerabilities, last_scan: null },
			);
			await screen.findByText(
				host.scanned
					? `CVEs on this host (${vulnerabilities.length})`
					: "This host has not been scanned yet",
			);
			expect(
				screen.queryAllByText(
					"The Proxmox kernel is not checked for CVEs yet.",
				),
			).toHaveLength(shown);
		},
	);

	it.each([
		[
			{ count: 1, names: ["/opt/one"] },
			"1 program reports no version, so CVEs in its own code could not be checked: /opt/one.",
		],
		[
			{ count: 2, names: ["a.b/one", "a.b/two"] },
			"2 programs report no version, so CVEs in their own code could not be checked: a.b/one and a.b/two.",
		],
		[
			{ count: 5, names: ["a.b/one", "a.b/two"] },
			"5 programs report no version, so CVEs in their own code could not be checked: a.b/one, a.b/two and 3 more.",
		],
	])("names programs without a version: %j", async (no_version, text) => {
		showHost({ cve_limit: null }, { no_version, last_scan: null });
		expect(await screen.findByText(text)).toBeInTheDocument();
	});

	it("says nothing when every program has a version", async () => {
		showHost({ cve_limit: null }, { no_version: null, last_scan: null });
		await screen.findByText("CVEs on this host (0)");
		expect(screen.queryByText(/no version/)).toBeNull();
	});

	it("says that CVE details are missing", async () => {
		showHost(
			{ cve_limit: null },
			{
				vulnerabilities: [cve],
				last_scan: {
					status: "partial",
					error:
						"CVE details could not all be loaded, so CVEs can be missing here",
				},
			},
		);
		expect(
			await screen.findByText(
				"The last scan is incomplete: CVE details could not all be loaded, so CVEs can be missing here.",
			),
		).toBeInTheDocument();
	});

	it.each([
		[
			"that is partial with an error text",
			{ cve_limit: null },
			{ status: "partial", error: "3 items not answered by the CVE service" },
		],
		[
			"that is partial at the CVE limit",
			{ cve_limit: { resets_at, incomplete: true } },
			{ status: "partial", error: null, reason: "cve_limit" },
		],
		[
			"that is partial at the CVE limit, then a failed one",
			{ cve_limit: { resets_at, incomplete: true } },
			{ status: "failed", error: "timeout", reason: null },
		],
		[
			"that is partial in a client login",
			{ cve_limit: null },
			{ status: "partial", error: null, reason: null },
		],
		[
			"that failed",
			{ not_checked: false, cve_limit: null },
			{ status: "failed", error: "timeout", reason: null },
		],
	])(
		"does not call an empty list clean after a scan %s",
		async (_name, host, last_scan) => {
			showHost(host, { last_scan });
			const title = await screen.findByRole("heading", {
				name: "No CVEs found so far",
			});
			expect(
				screen.getByText(
					"The last scan did not check everything on this host, so CVEs can be missing here.",
				),
			).toBeInTheDocument();
			expect(
				title.parentElement.querySelector(".lucide-scan-search"),
			).not.toBeNull();
			expect(screen.queryByText("No known vulnerabilities")).toBeNull();
			expect(screen.queryByText(/matches a known CVE/)).toBeNull();
		},
	);

	it("calls an empty list clean after a complete scan", async () => {
		showHost(
			{ cve_limit: null },
			{ last_scan: { status: "completed", error: null, reason: null } },
		);
		const title = await screen.findByRole("heading", {
			name: "No known vulnerabilities",
		});
		expect(
			screen.getByText(
				"No installed package on this host matches a known CVE.",
			),
		).toBeInTheDocument();
		expect(title.parentElement.querySelector("svg")).not.toHaveClass(
			"lucide-scan-search",
		);
		expect(screen.queryByText("No CVEs found so far")).toBeNull();
	});

	it("keeps a host that is not checked apart from a partial scan", async () => {
		showHost(
			{ not_checked: true, cve_limit: { resets_at, incomplete: true } },
			{ last_scan: { status: "partial", error: null, reason: "cve_limit" } },
		);
		expect(
			await screen.findByRole("heading", { name: "Not checked yet" }),
		).toBeInTheDocument();
		expect(screen.queryByText("No CVEs found so far")).toBeNull();
	});

	const noData = {
		status: "partial",
		error: null,
		reason: "no_data",
		items_total: 310,
		items_no_data: 266,
		items_unanswered: 266,
	};
	const noDataText =
		"The CVE service has no data for Debian 13, so 266 of 310 packages on this host could not be checked. Scanning again does not change that. Ask PatchMon support about Debian 13.";

	it("names the system without data and never shows the host as clean", async () => {
		showHost(
			{
				cve_limit: null,
				not_checked: true,
				os: "Debian GNU/Linux 13 (trixie)",
				scan_block: null,
			},
			{ last_scan: noData },
		);
		expect(await screen.findByText(noDataText)).toBeInTheDocument();
		expect(
			screen.getByRole("heading", { name: "Not checked yet" }),
		).toBeInTheDocument();
		expect(screen.queryByText(/No known vulnerabilities/)).toBeNull();
		expect(screen.queryByText("Vulnerabilities (0)")).toBeNull();
		expect(screen.getByRole("button", { name: "Scan now" })).toBeEnabled();
	});

	it.each([
		[
			{ reason: "daily_limit", limit: 1 },
			/Your licence allows 1 CVE scan per host a day\. The next scan is possible on 2 January at 00:00\./,
		],
		[
			{ reason: "retry_wait", limit: null },
			/The last scan does not count towards today's limit\. A new scan is possible on 2 January at 00:00\./,
		],
		[
			{ reason: "scan_running", next: null },
			/A scan of this host is running\./,
		],
		[
			{ reason: "offline", next: null },
			/The agent is offline\. You can scan this host as soon as it reconnects\./,
		],
	])(
		"says why and when a scan can start: %j",
		async ({ next, ...block }, text) => {
			const next_scan_at =
				next === null ? null : new Date(year, 0, 2, 0, 0).toISOString();
			showHost(
				{ cve_limit: null, scan_block: { ...block, next_scan_at } },
				{ last_scan: { status: "completed" } },
			);
			expect(await screen.findByText(text)).toBeInTheDocument();
			expect(screen.getByRole("button", { name: "Scan now" })).toBeDisabled();
		},
	);

	it.each([
		["requested", /The agent was asked to scan this host/],
		["running", /A scan of this host is running\. The results appear here/],
	])("shows a scan that is %s", async (scan_progress, text) => {
		showHost(
			{ cve_limit: null, scanned: false, scan_progress },
			{ last_scan: null },
		);
		expect(await screen.findByText(text)).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Scan this host now" }),
		).toBeDisabled();
	});

	it("marks a host whose last scan was incomplete in the list", async () => {
		vulnAPI.getHosts.mockResolvedValue([
			{
				host_id: "h1",
				hostname: "web1",
				scanned: true,
				not_checked: false,
				last_scan_incomplete: true,
				risk: 33,
				critical: 4,
			},
		]);
		renderPage("/vulnerabilities?tab=hosts");
		expect(
			await screen.findByRole("img", { name: /^Last scan incomplete\. / }),
		).toBeInTheDocument();
		expect(screen.getByText("Last scan incomplete")).toBeInTheDocument();
	});

	it("says that Windows is not supported", async () => {
		showHost(
			{
				cve_limit: null,
				scanned: false,
				os: "Windows Server 2022",
				scan_block: { reason: "unsupported_os" },
			},
			{ last_scan: null },
		);
		expect(
			await screen.findByText("CVE scanning is not supported on Windows."),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: /Scan/ })).toBeNull();
	});

	it("names a system without data before its first scan", async () => {
		showHost(
			{
				cve_limit: null,
				scanned: false,
				os: "SUSE Linux Enterprise 15",
				no_coverage: true,
			},
			{ last_scan: null },
		);
		expect(
			await screen.findByText(/has no data for SUSE Linux Enterprise 15\./),
		).toBeInTheDocument();
	});

	it("explains a first scan that could not reach the CVE service", async () => {
		showHost(
			{ cve_limit: null, scanned: false, last_scan_at: null },
			{ last_scan: { status: "failed", error: null, reason: "unreachable" } },
		);
		expect(
			await screen.findByText(/PatchMon could not reach the CVE service\./),
		).toBeInTheDocument();
		expect(screen.getByText("Not checked yet")).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Scan again" })).toBeEnabled();
	});

	it("shows no count of CVEs for a scan without answers in the history", async () => {
		vulnAPI.getScans.mockResolvedValue([
			{
				...noData,
				id: "s1",
				host_id: "h1",
				hostname: "web1",
				os: "Debian GNU/Linux 13 (trixie)",
				cves_found: 0,
			},
		]);
		renderPage("/vulnerabilities?tab=scans");
		expect((await screen.findAllByText(noDataText)).length).toBe(2);
		expect(screen.getByText(/looked up, - CVEs$/)).toBeInTheDocument();
	});

	it("marks the host in the list and the scan in the history", async () => {
		vulnAPI.getHosts.mockResolvedValue([
			{
				host_id: "h1",
				hostname: "web1",
				scanned: true,
				not_checked: true,
				risk: 0,
				cve_limit: { resets_at, incomplete: false },
			},
		]);
		vulnAPI.getScans.mockResolvedValue([
			{
				id: "s1",
				host_id: "h1",
				hostname: "web1",
				status: "failed",
				error: null,
				reason: "cve_limit",
				resets_at,
			},
		]);
		const { unmount } = renderPage("/vulnerabilities?tab=hosts");
		expect((await screen.findAllByText("Not checked yet")).length).toBe(2);
		unmount();
		renderPage("/vulnerabilities?tab=scans");
		expect(
			(await screen.findAllByText(`Monthly CVE limit reached. ${again}`))
				.length,
		).toBe(2);
	});

	it("does not show an empty fleet as clean when nothing is checked", async () => {
		vulnAPI.getSummary.mockResolvedValue({
			...summaryFixture,
			cve_limit: { resets_at },
			totals: { hosts_total: 2, hosts_scanned: 0, hosts_not_checked: 2 },
		});
		vulnAPI.getCves.mockResolvedValue({ items: [], total: 0 });
		const { unmount } = renderPage("/vulnerabilities?tab=cves");
		expect(await screen.findByText("Not checked yet")).toBeInTheDocument();
		expect(screen.queryByText("No open CVEs")).toBeNull();
		expect(screen.getByTestId("coverage-note")).toHaveTextContent(
			"None of the 2 hosts has been checked yet, so nothing is known about them.",
		);
		unmount();
		renderOverview();
		expect(
			await screen.findByText("No host is checked yet"),
		).toBeInTheDocument();
		expect(screen.queryByText(/Nothing to do right now/)).toBeNull();
	});
});

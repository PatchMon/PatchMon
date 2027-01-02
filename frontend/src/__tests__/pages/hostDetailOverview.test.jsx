import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { Link, MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";
import HostDetail from "../../pages/HostDetail";
import api, {
	adminHostsAPI,
	alertsAPI,
	dashboardAPI,
	formatDate,
	hostGroupsAPI,
	setGlobalTimezone,
} from "../../utils/api";
import { complianceAPI } from "../../utils/complianceApi";
import { hostPolicyAPI } from "../../utils/hostPolicy";
import { patchingAPI } from "../../utils/patchingApi";
import { formatPlannedTime } from "../../utils/plannedTime";
import { linkedTo, NODE } from "../fixtures/hypervisor/link";
import { DESKTOP_WIDTH, MOBILE_WIDTH, setViewport } from "../viewport";

vi.setConfig({ testTimeout: 15000 });

const { state } = vi.hoisted(() => ({
	state: {
		reports: true,
		alertsEnabled: true,
		terminal: false,
		terminalMounts: 0,
	},
}));

vi.mock("../../components/SshTerminal", async () => {
	const { useEffect } = await import("react");
	return {
		default: () => {
			useEffect(() => {
				state.terminalMounts += 1;
			}, []);
			return <div data-testid="terminal" />;
		},
	};
});

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));

vi.mock("../../ee/macos/useMacLicenceGate", () => ({
	useMacLicenceGate: () => ({
		locked: false,
		destination: null,
		redirect: vi.fn(),
	}),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		hasPermission: () => true,
		hasModule: () => false,
		entitlements: {},
		canViewHosts: () => true,
		canViewPackages: () => true,
		canManageHosts: () => true,
		canManagePatching: () => true,
		canManagePolicies: () => state.policies,
		canManageCompliance: () => true,
		canRebootHosts: () => true,
		canUseRemoteAccess: () => state.terminal,
		canManageSettings: () => true,
		canViewReports: () => state.reports,
	}),
}));

vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	const ok = (data) => vi.fn(() => Promise.resolve({ data }));
	return {
		...actual,
		default: {
			get: vi.fn(() => Promise.resolve({ data: { reboots: [] } })),
			post: vi.fn(),
		},
		dashboardAPI: {
			getHostDetail: vi.fn(),
			getHostFilterOptions: ok({ hypervisors: [] }),
		},
		hostGroupsAPI: { list: ok([]) },
		repositoryAPI: { getByHost: ok([]) },
		settingsAPI: {
			getPublic: () =>
				Promise.resolve({ data: { alerts_enabled: state.alertsEnabled } }),
			get: ok({}),
			update: ok({}),
		},
		userPreferencesAPI: { get: ok({}), update: ok({}) },
		alertsAPI: {
			getAlertConfigByType: ok({ data: {} }),
			getHostDownEnabled: ok({ enabled: true }),
			getAlerts: vi.fn(),
		},
		adminHostsAPI: {
			getIntegrations: vi.fn(),
			getIntegrationSetupStatus: vi.fn(),
			requestComplianceStatus: ok({}),
			updateNotes: ok({}),
		},
	};
});

vi.mock("../../utils/patchingApi", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		patchingAPI: { ...actual.patchingAPI, getRuns: vi.fn() },
	};
});

vi.mock("../../utils/complianceApi", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		complianceAPI: {
			...actual.complianceAPI,
			getSSGInfo: () => Promise.resolve({}),
			getLatestScan: () =>
				Promise.resolve({
					data: { passed: 12, failed: 3, completed_at: "2026-12-30T10:00:00Z" },
				}),
			getHostScans: () => Promise.resolve({ data: { scans: [] } }),
			getInstallJobStatus: vi.fn(),
		},
	};
});

vi.mock("../../utils/hostPolicy", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		hostPolicyAPI: {
			getEffective: () =>
				Promise.resolve({
					reporting: {
						host_down_alerts: false,
						host_down_threshold_seconds: null,
					},
					sources: {
						"reporting.host_down_alerts": { kind: "host" },
						"reporting.host_down_threshold_seconds": { kind: "alert_settings" },
					},
				}),
			getDockerStatus: () => Promise.resolve({}),
		},
	};
});

const MISMATCH = "No SCAP content found for Debian 13.";

const host = {
	id: "h1",
	api_id: "api-h1",
	machine_id: "m1",
	hostname: "alpha.example.com",
	friendly_name: "alpha",
	os_type: "Debian",
	os_version: "13",
	status: "active",
	agent_version: "2.2.1",
	host_group_memberships: [],
	host_down_alerts_enabled: null,
	last_update: new Date().toISOString(),
	stats: { total_packages: 0, outdated_packages: 0, security_updates: 0 },
	dns_servers: ["10.0.0.53"],
	notes: "Spare database",
	ws_status: { connected: true, secure: true },
};

let client;

const renderAt = (entry = "/hosts/h1") => {
	client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	render(
		<QueryClientProvider client={client}>
			<ToastProvider>
				<MemoryRouter initialEntries={[entry]}>
					<ConfirmProvider>
						<Link to="/hosts/h2">Other host</Link>
						<Routes>
							<Route path="/hosts/:hostId" element={<HostDetail />} />
						</Routes>
					</ConfirmProvider>
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);
	return screen.findByTestId("host-status-sentence");
};

const card = (name) => screen.findByRole("region", { name });

const integrations = (compliance) =>
	adminHostsAPI.getIntegrations.mockResolvedValue({
		data: {
			compliance_mode: compliance ? "on-demand" : "disabled",
			data: {
				integrations: { docker: true, compliance },
				compliance_mode: compliance ? "on-demand" : "disabled",
			},
		},
	});

beforeEach(() => {
	setViewport(DESKTOP_WIDTH);
	localStorage.clear();
	state.reports = true;
	state.alertsEnabled = true;
	state.policies = false;
	state.terminal = false;
	state.terminalMounts = 0;
	vi.clearAllMocks();
	dashboardAPI.getHostDetail.mockResolvedValue({ data: host });
	integrations(true);
	adminHostsAPI.getIntegrationSetupStatus.mockResolvedValue({
		data: {
			status: {
				status: "error",
				scanner_info: { content_mismatch: true, mismatch_warning: MISMATCH },
			},
		},
	});
	complianceAPI.getInstallJobStatus.mockResolvedValue({ status: "none" });
	patchingAPI.getRuns.mockImplementation((params) =>
		Promise.resolve(
			params.status
				? {
						runs: [],
						pagination: { total: params.status === "group:approval" ? 2 : 0 },
					}
				: {
						runs: [
							{
								id: "r1",
								status: "completed",
								patch_type: "patch_all",
								created_at: "2026-12-30T10:00:00Z",
							},
						],
						pagination: { total: 1 },
					},
		),
	);
	alertsAPI.getAlerts.mockResolvedValue({
		data: {
			data: [
				{
					id: "a1",
					title: "alpha went offline",
					severity: "warning",
					created_at: "2026-12-30T10:00:00Z",
				},
			],
		},
	});
	vi.stubGlobal(
		"fetch",
		vi.fn(() =>
			Promise.resolve({
				ok: true,
				json: () => Promise.resolve({ data: { connected: true } }),
			}),
		),
	);
});

afterEach(() => vi.unstubAllGlobals());

describe("the Patch all button in the header", () => {
	const SECURITY_LEFT =
		"Patch all installs none of the waiting updates; 1 is a security update. Choose it with Patch selected.";
	const openWithLeftOut = (security_updates) => {
		dashboardAPI.getHostDetail.mockResolvedValue({
			data: {
				...host,
				os_type: "Windows 11",
				stats: { ...host.stats, outdated_packages: 1, security_updates },
				patch_all: { updates: 0, apps: 0, left_out: { optional: 1 } },
			},
		});
		return renderAt();
	};

	it.each([
		[0, "This host is up to date with Patch all."],
		[1, SECURITY_LEFT],
	])("stays on and says what is left, %i security updates", async (n, text) => {
		const sentence = await openWithLeftOut(n);
		const button = await screen.findByRole("button", {
			name: `Patch all: ${text}`,
		});
		expect(button).toBeEnabled();
		if (n > 0) expect(sentence).toHaveTextContent(SECURITY_LEFT);
	});

	it("does not call the host up to date while its agent is offline", async () => {
		fetch.mockResolvedValue({
			ok: true,
			json: () => Promise.resolve({ data: { connected: false } }),
		});
		const sentence = await openWithLeftOut(0);
		expect(
			await screen.findByRole("button", {
				name: "Patch all: Agent must be connected to patch",
			}),
		).toBeDisabled();
		await waitFor(() => expect(sentence).toHaveTextContent(/offline/));
		expect(sentence).not.toHaveTextContent(/up to date/);
	});
});

describe("Host page tabs", () => {
	it("lists the tabs in order and opens on Overview", async () => {
		await renderAt();
		await screen.findByRole("button", { name: "Compliance" });
		const nav = screen.getByRole("navigation", { name: "Host sections" });
		expect(
			within(nav)
				.getAllByRole("button")
				.map((b) => b.textContent),
		).toEqual([
			"Overview",
			"System",
			"Policy",
			"Vulnerabilities",
			"Activity",
			"Patching",
			"Docker",
			"Compliance",
		]);
		expect(
			within(nav).getByRole("button", { name: "Overview" }),
		).toHaveAttribute("aria-current", "page");
	});

	it("keeps the terminal mounted while tabs change", async () => {
		state.terminal = true;
		await renderAt();
		const terminal = await screen.findByTestId("terminal");
		for (const name of ["Terminal", "System", "Overview", "Terminal"]) {
			fireEvent.click(screen.getByRole("button", { name }));
			expect(screen.getByTestId("terminal")).toBe(terminal);
		}
		expect(state.terminalMounts).toBe(1);
	});

	it("shows the network under System, also from the old address", async () => {
		await renderAt("/hosts/h1?tab=network");
		expect(await screen.findByText("10.0.0.53")).toBeInTheDocument();
	});

	it("shows the host-down setting under Policy, also from the old address", async () => {
		await renderAt("/hosts/h1?tab=reporting");
		expect(
			(await screen.findAllByText("Host agent down alerts")).length,
		).toBeGreaterThan(0);
		expect(screen.getAllByText("Host override").length).toBeGreaterThan(0);
	});

	it("says who can change the policy values, with no button to change them", async () => {
		await renderAt("/hosts/h1?tab=policy");
		expect(
			await screen.findByText(/ask someone with the "Manage Policies"/),
		).toBeInTheDocument();
		expect(
			screen.getByRole("link", { name: /View in Policies/ }),
		).toBeInTheDocument();
		for (const name of ["Enabled", "Disabled", /Inherit/])
			expect(screen.queryByRole("button", { name })).toBeNull();
	});

	it("links to the host's override for someone who can change it", async () => {
		state.policies = true;
		await renderAt("/hosts/h1?tab=policy");
		expect(
			await screen.findByRole("link", { name: /Edit in Policies/ }),
		).toHaveAttribute("href", "/policies?tab=overrides&host=h1");
		expect(screen.queryByText(/ask someone with/)).toBeNull();
	});
});

describe("Host page Overview", () => {
	it("links the runs to this host and says what waits for approval", async () => {
		await renderAt();
		const runs = await card("Recent patch runs");
		expect(
			await within(runs).findByRole("link", { name: /View run details/ }),
		).toHaveAttribute("href", "/patching/runs/r1");
		expect(
			within(runs).getByRole("link", { name: "View all runs of this host" }),
		).toHaveAttribute("href", "/patching?tab=runs&host=h1");
		expect(
			await within(runs).findByRole("link", {
				name: "2 runs are waiting for approval",
			}),
		).toHaveAttribute(
			"href",
			"/patching?tab=runs&host=h1&status=group%3Aapproval",
		);
	});

	it("asks for the alerts of this host only", async () => {
		await renderAt();
		const alerts = await card("Recent alerts");
		expect(
			await within(alerts).findByRole("link", { name: "alpha went offline" }),
		).toHaveAttribute("href", "/reporting?tab=alerts&alert=a1");
		expect(
			within(alerts).getByRole("link", {
				name: "View all alerts of this host",
			}),
		).toHaveAttribute("href", "/reporting?tab=alerts&host=h1");
		expect(alertsAPI.getAlerts).toHaveBeenCalledWith(
			expect.objectContaining({ host_id: "h1" }),
		);
	});

	it("does not ask for alerts without permission to see them", async () => {
		state.reports = false;
		await renderAt();
		await card("Notes");
		expect(screen.queryByRole("region", { name: "Recent alerts" })).toBeNull();
		expect(alertsAPI.getAlerts).not.toHaveBeenCalled();
	});

	it("shows the Compliance card only when compliance is on", async () => {
		integrations(false);
		await renderAt();
		const enabled = await card("Enabled integrations");
		await within(enabled).findByText("Docker");
		expect(screen.queryByRole("region", { name: "Compliance" })).toBeNull();
	});

	it.each([
		[
			"everything on",
			{},
			["Recent patch runs", "Compliance", "Recent alerts", "Notes"],
			false,
		],
		[
			"compliance off",
			{ compliance: false },
			["Recent patch runs", "Recent alerts", "Notes"],
			true,
		],
		[
			"alerts off",
			{ alertsEnabled: false },
			["Recent patch runs", "Compliance", "Notes"],
			true,
		],
		[
			"no permission for alerts",
			{ reports: false },
			["Recent patch runs", "Compliance", "Notes"],
			true,
		],
		[
			"compliance and alerts off",
			{ compliance: false, alertsEnabled: false },
			["Recent patch runs", "Notes"],
			false,
		],
		[
			"compliance off, no permission for alerts",
			{ compliance: false, reports: false },
			["Recent patch runs", "Notes"],
			false,
		],
	])(
		"fills the rows two by two: %s",
		async (_name, setup, names, notesFillRow) => {
			const { compliance = true, ...flags } = setup;
			integrations(compliance);
			Object.assign(state, flags);
			await renderAt();
			const enabled = await card("Enabled integrations");
			await within(enabled).findByText("Docker");
			const all = ["Recent patch runs", "Compliance", "Recent alerts", "Notes"];
			await waitFor(() =>
				expect(
					screen
						.getAllByRole("region")
						.map((r) => r.getAttribute("aria-label"))
						.filter((n) => all.includes(n)),
				).toEqual(names),
			);
			for (const name of names)
				expect(screen.getByRole("region", { name })).toHaveClass(
					name === "Notes" && notesFillRow ? "lg:col-span-6" : "lg:col-span-3",
				);
		},
	);

	it.each([
		["activity", () => screen.findByPlaceholderText(/^Search errors/)],
		["policy", () => screen.findByRole("heading", { name: "Policy" })],
	])(
		"opens the %s section first on a phone when a link asks for it",
		async (tab, section) => {
			setViewport(390);
			const scroll = vi.fn();
			Element.prototype.scrollIntoView = scroll;
			try {
				renderAt(`/hosts/h1?tab=${tab}`);
				const shown = await section();
				const info = await screen.findByText("Host information");
				expect(
					shown.compareDocumentPosition(info) &
						Node.DOCUMENT_POSITION_FOLLOWING,
				).toBeTruthy();
				expect(scroll).toHaveBeenCalled();
				expect(screen.getAllByRole("heading", { name: "Policy" })).toHaveLength(
					1,
				);
			} finally {
				delete Element.prototype.scrollIntoView;
			}
		},
	);

	it("shows the last compliance result", async () => {
		await renderAt();
		const compliance = await card("Compliance");
		expect(
			await within(compliance).findByText("12 passed, 3 failed"),
		).toBeInTheDocument();
		expect(within(compliance).getByText("On demand only")).toBeInTheDocument();
	});

	it("shows the dates in the organisation's time zone", async () => {
		setGlobalTimezone("Asia/Tokyo");
		try {
			await renderAt();
			const inTokyo = formatDate("2026-12-30T10:00:00Z", "Asia/Tokyo");
			expect(inTokyo).toMatch(/0?7:00:00|19:00:00/);
			expect(
				await within(await card("Recent patch runs")).findByText(inTokyo),
			).toBeInTheDocument();
			expect(
				await within(await card("Compliance")).findByText(
					formatPlannedTime("2026-12-30T10:00:00Z"),
				),
			).toBeInTheDocument();
		} finally {
			setGlobalTimezone(null);
		}
	});

	it("keeps the notes low until somebody opens them", async () => {
		await renderAt();
		const box = within(await card("Notes")).getByRole("textbox");
		expect(box).toHaveClass("lg:min-h-[3.75rem]");
		fireEvent.focus(box);
		expect(box).not.toHaveClass("lg:min-h-[3.75rem]");
		fireEvent.blur(box);
		expect(box).not.toHaveClass("lg:min-h-[3.75rem]");
	});

	it("saves the notes", async () => {
		await renderAt();
		const notes = within(await card("Notes"));
		const box = notes.getByRole("textbox", { name: "Host notes" });
		await waitFor(() => expect(box).toHaveValue("Spare database"));
		fireEvent.change(box, { target: { value: "New text" } });
		fireEvent.click(notes.getByRole("button", { name: "Save Notes" }));
		await waitFor(() =>
			expect(adminHostsAPI.updateNotes).toHaveBeenCalledWith("h1", "New text"),
		);
	});

	const reloadWith = async (notes) => {
		dashboardAPI.getHostDetail.mockResolvedValue({ data: { ...host, notes } });
		await act(() => client.refetchQueries({ queryKey: ["host", "h1"] }));
	};
	const notesBox = async () => {
		const box = await screen.findByRole("textbox", { name: "Host notes" });
		await waitFor(() => expect(box).toHaveValue("Spare database"));
		return box;
	};

	it("keeps what is typed while an earlier version is being saved", async () => {
		await renderAt();
		const box = await notesBox();
		fireEvent.change(box, { target: { value: "x" } });
		fireEvent.click(screen.getByRole("button", { name: "Save Notes" }));
		fireEvent.change(box, { target: { value: "xy" } });
		await reloadWith("x");
		expect(box).toHaveValue("xy");
	});

	it("keeps an unsaved draft when somebody else saves, and otherwise follows", async () => {
		await renderAt();
		const box = await notesBox();
		await reloadWith("Changed by a colleague");
		await waitFor(() => expect(box).toHaveValue("Changed by a colleague"));
		fireEvent.change(box, { target: { value: "My draft" } });
		await reloadWith("Changed again");
		expect(box).toHaveValue("My draft");
	});

	it("does not carry a draft to another host", async () => {
		await renderAt();
		fireEvent.change(await notesBox(), { target: { value: "My draft" } });
		dashboardAPI.getHostDetail.mockResolvedValue({
			data: { ...host, id: "h2", friendly_name: "beta" },
		});
		fireEvent.click(screen.getByRole("link", { name: "Other host" }));
		await screen.findByRole("heading", { level: 1, name: "beta" });
		await notesBox();
	});

	it("reloads the alerts with Actions > Refresh", async () => {
		await renderAt();
		await screen.findByRole("link", { name: "alpha went offline" });
		const before = alertsAPI.getAlerts.mock.calls.length;
		fireEvent.click(screen.getByRole("button", { name: "Actions" }));
		fireEvent.click(screen.getByRole("menuitem", { name: "Refresh" }));
		await waitFor(() =>
			expect(alertsAPI.getAlerts.mock.calls.length).toBeGreaterThan(before),
		);
	});

	it("follows a scanner install after leaving the Compliance tab", async () => {
		complianceAPI.getInstallJobStatus.mockResolvedValue({ status: "active" });
		await renderAt("/hosts/h1?tab=compliance");
		await screen.findByText("Installation progress");
		fireEvent.click(screen.getByRole("button", { name: "Overview" }));
		const compliance = within(await card("Compliance"));
		expect(compliance.getByText("Installing…")).toBeInTheDocument();
		complianceAPI.getInstallJobStatus.mockResolvedValue({ status: "failed" });
		expect(
			await compliance.findByText("Error", {}, { timeout: 4000 }),
		).toBeInTheDocument();
	});

	it("does not call a host without packages up to date", async () => {
		await renderAt();
		expect(
			await screen.findByRole("button", { name: /No package data/ }),
		).toBeInTheDocument();
	});

	it("stacks every card on a phone, with the old sections below", async () => {
		setViewport(MOBILE_WIDTH);
		await renderAt();
		for (const name of [
			"Host information",
			"Agent information",
			"Enabled integrations",
			"Recent patch runs",
			"Recent alerts",
			"Notes",
		])
			expect(await card(name)).toBeInTheDocument();
		expect(screen.getByText("10.0.0.53")).toBeInTheDocument();
		expect(
			(await screen.findAllByText("Host agent down alerts")).length,
		).toBeGreaterThan(0);
		expect(
			screen.queryByRole("navigation", { name: "Host sections" }),
		).toBeNull();
	});
});

describe("Host page height", () => {
	const LONG = "verylongvalue";
	const long = (text) => `${text} ${LONG} ${"and more ".repeat(12)}`.trim();
	const AT = "2026-12-30T10:00:00Z";

	afterEach(() => vi.restoreAllMocks());

	it("keeps every long value on one line when everything comes together", async () => {
		const groups = [1, 2, 3, 4, 5].map((n) => ({
			id: `g${n}`,
			name: long(`Group ${n}`),
			color: "#3b82f6",
		}));
		vi.spyOn(hostGroupsAPI, "list").mockResolvedValue({ data: groups });
		dashboardAPI.getHostDetail.mockResolvedValue({
			data: {
				...host,
				friendly_name: long("Production database"),
				hostname: `db.${LONG}.example.com`,
				machine_id: `65e5736e-${LONG}`,
				ip: `2001:${LONG}`,
				os_type: "Proxmox VE",
				os_version: long("9.1"),
				host_group_memberships: groups.map((g) => ({ host_groups: g })),
			},
		});
		const policy = { kind: "group", policy_id: "p1", policy_name: long("P") };
		vi.spyOn(hostPolicyAPI, "getEffective").mockResolvedValue({
			integrations: { docker_enabled: true, compliance_mode: "on_demand" },
			sources: {
				"integrations.docker_enabled": policy,
				"integrations.compliance_mode": policy,
			},
		});
		const started = {
			api_credential_name: long("Nightly"),
			api_credential_type: "api",
		};
		vi.spyOn(complianceAPI, "getLatestScan").mockResolvedValue({
			data: { passed: 1, failed: 2, completed_at: AT, ...started },
		});
		vi.spyOn(complianceAPI, "getHostScans").mockResolvedValue({
			data: {
				scans: [{ status: "failed", error_message: long("oscap"), ...started }],
			},
		});
		adminHostsAPI.getIntegrationSetupStatus.mockResolvedValue({
			data: {
				status: {
					status: "ready",
					scanner_info: {
						content_file: `/usr/share/ssg-${LONG}-ds.xml`,
						available_profiles: [
							{ id: "x", type: "openscap", name: long("CIS Level 2") },
						],
					},
				},
			},
		});
		api.get.mockImplementation((url) =>
			Promise.resolve({
				data: url.endsWith("/hypervisor-link")
					? linkedTo({ node: { ...NODE, name: long("pve1") } })
					: { reboots: [], snapshots: [] },
			}),
		);
		vi.spyOn(patchingAPI, "getNextActivity").mockResolvedValue({
			kind: "window",
			starts_at: "2099-01-03T02:00:00Z",
			ends_at: "2099-01-03T04:00:00Z",
			policy_name: long("Weekly"),
		});
		patchingAPI.getRuns.mockImplementation((params) =>
			Promise.resolve({
				runs: params.status
					? []
					: [1, 2, 3, 4].map((n) => ({
							id: `r${n}`,
							status: "failed",
							patch_type: "patch_package",
							package_names: [`lib${LONG}${n}`, "curl"],
							created_at: AT,
						})),
				pagination: { total: params.status === "group:approval" ? 2 : 4 },
			}),
		);
		alertsAPI.getAlerts.mockResolvedValue({
			data: {
				data: [1, 2, 3].map((n) => ({
					id: `a${n}`,
					title: long(`Alert ${n}`),
					severity: "informational",
					created_at: AT,
				})),
			},
		});
		vi.spyOn(Element.prototype, "clientWidth", "get").mockReturnValue(60);

		await renderAt();
		const compliance = await card("Compliance");
		await within(compliance).findByText(/^Last scan did not complete/);
		await within(compliance).findByText(/^CIS Level 2/);
		await screen.findByTestId("host-next-activity");
		const integrationsCard = await card("Enabled integrations");
		await within(integrationsCard).findByText(/^pve1/);
		await within(integrationsCard).findAllByText(/^P verylongvalue/);
		const agent = await card("Agent information");
		expect(await within(agent).findByText(/^\+\d$/)).toBeInTheDocument();
		const alerts = await card("Recent alerts");
		await within(alerts).findByText(/^Alert 1/);

		expect(within(alerts).getAllByRole("listitem")).toHaveLength(2);
		expect(
			within(await card("Recent patch runs")).getAllByRole("listitem"),
		).toHaveLength(3);

		const values = [];
		const walker = document.createTreeWalker(document.body, 4);
		while (walker.nextNode()) {
			const parent = walker.currentNode.parentElement;
			if (
				walker.currentNode.data.includes(LONG) &&
				!parent.closest("h1, textarea")
			)
				values.push(parent);
		}
		expect(values.length).toBeGreaterThan(18);
		expect(
			values
				.filter((el) => !el.closest(".truncate, .lg\\:truncate"))
				.map((el) => el.textContent),
		).toEqual([]);
	});
});

describe("Host page Actions menu", () => {
	it("works from the keyboard and returns focus on Escape", async () => {
		await renderAt();
		const trigger = screen.getByRole("button", { name: "Actions" });
		fireEvent.click(trigger);
		const menu = screen.getByRole("menu", { name: "Host actions" });
		const items = within(menu).getAllByRole("menuitem");
		expect(items[0]).toHaveFocus();
		fireEvent.keyDown(menu, { key: "ArrowUp" });
		expect(items.at(-1)).toHaveFocus();
		expect(items.at(-1)).toHaveTextContent("Delete");
		fireEvent.keyDown(menu, { key: "Escape" });
		expect(screen.queryByRole("menu")).toBeNull();
		expect(trigger).toHaveFocus();
	});

	it("opens with Arrow Down", async () => {
		await renderAt();
		fireEvent.keyDown(screen.getByRole("button", { name: "Actions" }), {
			key: "ArrowDown",
		});
		expect(screen.getByRole("menu", { name: "Host actions" })).toBeVisible();
	});

	it("closes on a click outside", async () => {
		await renderAt();
		fireEvent.click(screen.getByRole("button", { name: "Actions" }));
		fireEvent.pointerDown(document.body);
		expect(screen.queryByRole("menu")).toBeNull();
	});
});

describe("SCAP content message", () => {
	it("shows when no install is running", async () => {
		await renderAt("/hosts/h1?tab=compliance");
		expect(await screen.findByText(MISMATCH)).toBeInTheDocument();
	});

	it.each(["waiting", "active"])(
		"is hidden while an install is %s",
		async (status) => {
			complianceAPI.getInstallJobStatus.mockResolvedValue({ status });
			await renderAt("/hosts/h1?tab=compliance");
			await screen.findByText("Installation progress");
			expect(screen.queryByText(MISMATCH)).toBeNull();
		},
	);
});

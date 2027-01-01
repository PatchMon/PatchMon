import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const access = vi.hoisted(() => ({ licensed: true, manage: true }));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		canManageHosts: () => access.manage,
		canManagePatching: () => access.manage,
		hasModule: () => access.licensed,
	}),
}));
vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	default: { get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn() },
	dashboardAPI: { getHostFilterOptions: vi.fn(), getHostOptions: vi.fn() },
}));

import HostIntegrationsCard from "../../components/host/HostIntegrationsCard";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";
import { vulnKeys } from "../../ee/vulnerabilities/vulnApi";
import api, { dashboardAPI } from "../../utils/api";
import {
	AMBIGUOUS,
	linkedTo,
	NODE,
	NONE,
	UNLINKED,
} from "../fixtures/hypervisor/link";
import guestSnapshots from "../fixtures/hypervisor/server/guest_snapshots.json";
import linkWaiting from "../fixtures/hypervisor/server/link_waiting.json";

const LINUX = { id: "h1", friendly_name: "db-01", os_type: "Debian" };
const VULN = "integrations.vuln_scanning_enabled";
const integrations = {
	data: {
		integrations: { docker: true, compliance: true },
		compliance_mode: "on-demand",
		compliance_openscap_enabled: true,
		compliance_docker_bench_enabled: false,
	},
};
let link;
let policy;
let snapshots;

const show = ({ host = LINUX, seed, ...props } = {}) => {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	seed?.(client);
	return render(
		<QueryClientProvider client={client}>
			<ToastProvider>
				<MemoryRouter>
					<ConfirmProvider>
						<HostIntegrationsCard
							query={{ data: integrations }}
							hostId="h1"
							host={host}
							nodeKnown
							onOpenPolicy={vi.fn()}
							{...props}
						/>
					</ConfirmProvider>
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);
};

const row = (label) => screen.getByText(label).closest("li");
const runsOn = () => screen.findByRole("button", { name: /^Runs on/ });

beforeEach(() => {
	vi.clearAllMocks();
	access.licensed = true;
	access.manage = true;
	link = NONE;
	snapshots = [];
	policy = {
		integrations: {
			docker_enabled: true,
			compliance_mode: "on_demand",
			openscap_enabled: null,
			docker_bench_enabled: true,
			vuln_scanning_enabled: true,
		},
		sources: {
			"integrations.docker_enabled": {
				kind: "group",
				policy_id: "p1",
				policy_name: "Production",
			},
			"integrations.compliance_mode": { kind: "host" },
			"integrations.openscap_enabled": { kind: "default" },
			"integrations.docker_bench_enabled": { kind: "host" },
			[VULN]: { kind: "default", policy_id: "p0", policy_name: "Default" },
		},
	};
	dashboardAPI.getHostFilterOptions.mockResolvedValue({
		data: { hypervisors: [] },
	});
	api.get.mockImplementation((url) =>
		Promise.resolve({
			data: url.endsWith("/effective-policy")
				? policy
				: url.endsWith("/guest-snapshots")
					? { snapshots }
					: link,
		}),
	);
});

const tooltip = async (text) => {
	fireEvent.focus(screen.getByRole("button", { name: text }));
	return (await screen.findByRole("tooltip")).textContent;
};

describe("where a setting comes from", () => {
	it("names the policy, the default policy or the host, and explains it on focus", async () => {
		show();
		await screen.findByText("Production");
		expect(row("Docker").textContent).toBe("DockerProductionOn");
		expect(row("Compliance").textContent).toBe(
			"ComplianceThis host, on demand, OpenSCAPOn",
		);
		expect(row("Vulnerabilities").textContent).toBe("VulnerabilitiesDefaultOn");
		expect(await tooltip("Production")).toBe("From policy Production");
	});

	it("explains the scanners on the Compliance row", async () => {
		show();
		await screen.findByText("Production");
		expect(await tooltip(/^This host/)).toBe(
			"Set on this host. On demand only. OpenSCAP is on. Docker Bench is off",
		);
		expect(screen.queryByText("OpenSCAP")).toBeNull();
		expect(screen.queryByText("Docker Bench")).toBeNull();
	});

	it("gives a scanner its own row when it is not as usual, without a source that is not applied yet", async () => {
		show({
			query: {
				data: {
					data: {
						...integrations.data,
						compliance_openscap_enabled: false,
						compliance_docker_bench_enabled: true,
					},
				},
			},
		});
		await screen.findByText("Production");
		expect(row("OpenSCAP").textContent).toBe("OpenSCAPOff");
		expect(row("Docker Bench").textContent).toBe("Docker BenchThis hostOn");
	});
});

describe("Vulnerabilities", () => {
	it.each([
		[true, "On"],
		[false, "Off"],
		[null, "Off"],
	])("follows the effective policy: %s", async (on, text) => {
		policy.integrations.vuln_scanning_enabled = on;
		show();
		await waitFor(() => expect(row("Vulnerabilities")).toHaveTextContent(text));
	});

	it("says when the host forbids it", async () => {
		policy.integrations.vuln_scanning_enabled = false;
		policy.sources[VULN] = { kind: "host_lock" };
		show();
		expect(await screen.findByText("Blocked on the host")).toBeVisible();
	});

	it("is locked without a licence", () => {
		access.licensed = false;
		show();
		expect(row("Vulnerabilities")).toHaveTextContent("Locked");
	});

	it.each(["Windows", "FreeBSD"])("is not supported on %s", (os_type) => {
		access.licensed = false;
		show({ host: { ...LINUX, os_type } });
		expect(row("Vulnerabilities")).toHaveTextContent("Not supported");
	});

	it.each([
		[{ host: { scanned: false } }, "Not scanned yet"],
		[
			{
				host: { last_scan_at: new Date().toISOString() },
				last_scan: { status: "partial" },
			},
			"Last scan just now, incomplete",
		],
	])(
		"shows a scan that is already loaded, and asks for none",
		async (view, text) => {
			show({ seed: (c) => c.setQueryData(vulnKeys.host("h1"), view) });
			expect(await screen.findByText(new RegExp(text))).toBeVisible();
			expect(
				api.get.mock.calls.some(([url]) => url.includes("vulnerabilities")),
			).toBe(false);
		},
	);
});

describe("Runs on", () => {
	it.each([
		["linked", linkedTo(), "Linked"],
		["verified", linkedTo({ trust: "verified" }), "Verified"],
		["changed", linkedTo({ problem: "changed" }), "Needs attention"],
		["matched by two guests", AMBIGUOUS, "Needs attention"],
		["waiting for its guest", linkWaiting, "Needs attention"],
		[
			"not verified after a try",
			linkedTo({ problem_code: "proof_failed" }),
			"Needs attention",
		],
		[
			"being verified again",
			linkedTo({ problem_code: "proof_failed", verifying: true }),
			"Checking",
		],
		[
			"on a node that is offline",
			linkedTo({ trust: "verified", node: { ...NODE, online: false } }),
			"Needs attention",
		],
		[
			"on a node with an old guest list",
			linkedTo({
				trust: "verified",
				node: { ...NODE, online: true, reported_at: "2026-12-01T00:00:00Z" },
			}),
			"Needs attention",
		],
		["unlinked by a person", UNLINKED, "Not linked"],
	])("shows a host that is %s", async (_n, data, text) => {
		link = data;
		show();
		await waitFor(async () => expect(await runsOn()).toHaveTextContent(text));
	});

	it("needs attention when a snapshot task is stuck", async () => {
		link = linkedTo({ trust: "verified" });
		snapshots = [
			{ ...guestSnapshots.snapshots[0], stuck_code: "guest_locked" },
		];
		show();
		await waitFor(async () =>
			expect(await runsOn()).toHaveTextContent("Needs attention"),
		);
	});

	it("opens the link with its actions", async () => {
		link = linkedTo({ can_verify: true });
		show();
		const button = await runsOn();
		expect(button).toHaveTextContent("pve1, VM 104");
		fireEvent.click(button);
		const dialog = await screen.findByRole("dialog", {
			name: "Linked hypervisor",
		});
		for (const name of ["Verify", "Change the linked guest", "Unlink"])
			expect(screen.getByRole("button", { name })).toBeEnabled();
		fireEvent.click(screen.getByRole("button", { name: "Close dialog" }));
		expect(dialog).not.toBeInTheDocument();
	});

	it("is not there without any hypervisor", async () => {
		show();
		await screen.findByText("Production");
		await waitFor(() =>
			expect(dashboardAPI.getHostFilterOptions).toHaveBeenCalled(),
		);
		expect(screen.queryByText("Runs on")).toBeNull();
	});

	it("lets people choose when there is a hypervisor", async () => {
		dashboardAPI.getHostFilterOptions.mockResolvedValue({
			data: { hypervisors: [{ node_host_id: "node-1" }] },
		});
		show();
		await waitFor(async () =>
			expect(await runsOn()).toHaveTextContent("Choose its guest"),
		);
	});

	it("leads from a node to its guests", async () => {
		const onOpenGuests = vi.fn();
		show({ isHypervisor: true, onOpenGuests });
		fireEvent.click(screen.getByRole("button", { name: /See its guests/ }));
		expect(onOpenGuests).toHaveBeenCalledTimes(1);
		await screen.findByText("Production");
		expect(screen.queryByText("Runs on")).toBeNull();
	});
});

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("../../utils/hypervisorApi", async (importOriginal) => ({
	...(await importOriginal()),
	hypervisorAPI: { deleteSnapshot: vi.fn() },
}));

import RunSteps from "../../components/patching/RunSteps";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";
import { hypervisorAPI } from "../../utils/hypervisorApi";
import { failureExplanation, runOutcome } from "../../utils/runOutcome";
import { runPhases } from "../../utils/runPhases";

const SNAPSHOT = {
	id: "s1",
	name: "patchmon-20261230T0200-1a2b3c4d",
	node_name: "pve1",
	external_id: "104",
	id_label: "VMID",
	kind: "vm",
	platform: "proxmox",
	state: "present",
	taken_at: "2026-12-30T02:00:00Z",
	delete_after: "2099-01-02T02:00:00Z",
	healthy: true,
	frozen: true,
};
const step = (kind, status, extra) => ({ kind, status, ...extra });
const run = (changes) => ({
	id: "r1",
	host_id: "h1",
	hosts: { friendly_name: "db-01" },
	status: "running",
	created_at: "2026-12-30T01:59:00Z",
	started_at: "2026-12-30T02:00:00Z",
	reboot_policy: "never",
	...changes,
});

const TAKING = run({
	phase: "pre",
	steps: [
		step("guest_check", "succeeded"),
		step("guest_snapshot", "running"),
		step("health_check", "pending"),
	],
});
const REFUSED = run({
	status: "failed",
	phase: "pre",
	failure: { cause: "unknown" },
	steps: [
		step("guest_check", "failed", { code: "not_linked" }),
		step("guest_snapshot", "skipped"),
	],
});
const WITHOUT = run({
	status: "completed",
	phase: "post",
	steps: [
		step("guest_check", "warned", { code: "node_offline" }),
		step("health_check", "succeeded"),
	],
});

const show = (r, canManage = true) =>
	render(
		<QueryClientProvider client={new QueryClient()}>
			<ToastProvider>
				<MemoryRouter>
					<ConfirmProvider>
						<RunSteps run={r} canManage={canManage} />
					</ConfirmProvider>
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);

const states = (r) =>
	Object.fromEntries(runPhases(r).map((p) => [p.id, [p.title, p.state]]));

beforeEach(() => vi.clearAllMocks());

describe("run progress with a snapshot", () => {
	it("never says updates are being installed while the snapshot is taken", () => {
		expect(states(TAKING)).toMatchObject({
			snapshot: ["Taking a snapshot", "current"],
			start: ["Start on the host", "upcoming"],
			install: ["Install updates", "upcoming"],
			health: ["Health check", "upcoming"],
		});
		expect(runOutcome(TAKING).detail).toMatch(/Nothing has been installed yet/);
	});

	it("says a refused run was not patched", () => {
		expect(states(REFUSED)).toMatchObject({
			snapshot: ["No snapshot, so not patched", "failed"],
			start: ["Start on the host", "skipped"],
			install: ["Install updates", "skipped"],
		});
		expect(runOutcome(REFUSED).headline).toBe("db-01 was not patched.");
		expect(failureExplanation(REFUSED)).toBeNull();
	});

	it("marks a run that went on without a snapshot", () => {
		expect(states(WITHOUT)).toMatchObject({
			snapshot: ["No snapshot taken", "skipped"],
			health: ["Host is healthy", "done"],
		});
		expect(runOutcome(WITHOUT)).toMatchObject({ tone: "warning" });
		expect(runOutcome(WITHOUT).detail).toMatch(/^Patched without a snapshot\./);
	});

	it("leaves a run without steps as it was", () => {
		const ids = Object.keys(states(run({})));
		expect(ids).not.toContain("snapshot");
		expect(ids).not.toContain("health");
		expect(states(run({})).install).toEqual(["Installing updates", "current"]);
	});
});

describe("RunSteps", () => {
	it("shows nothing for a run with no snapshot steps", () => {
		show(run({}));
		expect(screen.queryByText("Snapshot before patching")).toBeNull();
	});

	it("gives the reason and what to do when the host was not patched", () => {
		show(REFUSED);
		expect(screen.getByText(/This host was not patched/)).toBeVisible();
		expect(
			screen.getByText("db-01 is not linked to a hypervisor."),
		).toBeVisible();
		expect(screen.getByText(/Link it\./)).toBeVisible();
	});

	it("shows how to go back, and deletes only after a confirmation", async () => {
		hypervisorAPI.deleteSnapshot.mockResolvedValue({});
		show(run({ status: "completed", guest_snapshot: SNAPSHOT }));
		await userEvent.click(screen.getByText("How to go back to this snapshot"));
		expect(
			screen.getByText("qm rollback 104 patchmon-20261230T0200-1a2b3c4d"),
		).toBeVisible();
		await userEvent.click(
			screen.getByRole("button", { name: /^Delete snapshot/ }),
		);
		expect(hypervisorAPI.deleteSnapshot).not.toHaveBeenCalled();
		await userEvent.click(
			within(await screen.findByRole("dialog")).getByRole("button", {
				name: "Delete snapshot",
			}),
		);
		await waitFor(() =>
			expect(hypervisorAPI.deleteSnapshot).toHaveBeenCalledWith("s1"),
		);
	});

	it("says what to do when snapshots were switched off and removal is refused", () => {
		show(
			run({
				guest_snapshot: { ...SNAPSHOT, last_code: "snapshots_not_allowed" },
			}),
		);
		expect(screen.getByText(/tried to delete this snapshot/)).toHaveTextContent(
			"Snapshots are not allowed on pve1. As root on pve1, set this line in /etc/patchmon/policy.yaml: allow_guest_snapshots: true",
		);
	});

	it("offers no delete when the snapshot has no ID to delete", () => {
		show(run({ guest_snapshot: { ...SNAPSHOT, id: undefined } }));
		expect(screen.getByText(SNAPSHOT.name)).toBeVisible();
		expect(screen.queryByRole("button", { name: /Delete/ })).toBeNull();
	});

	it("explains why someone without permission cannot delete it", () => {
		show(run({ guest_snapshot: SNAPSHOT }), false);
		expect(screen.queryByRole("button", { name: /Delete/ })).toBeNull();
		expect(screen.getByText(/"Manage Patching" permission/)).toBeVisible();
	});
});

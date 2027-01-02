import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";

vi.mock("../../utils/hypervisorApi", async (importOriginal) => ({
	...(await importOriginal()),
	hypervisorAPI: { deleteSnapshot: vi.fn() },
}));

import RunSteps, { SnapshotDetails } from "../../components/patching/RunSteps";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";
import { hypervisorAPI } from "../../utils/hypervisorApi";
import { runOutcome } from "../../utils/runOutcome";
import { runPhases } from "../../utils/runPhases";

const SNAPSHOT = {
	id: "s1",
	host_id: "h1",
	node_host_id: "node-1",
	patch_run_id: "r1",
	name: "patchmon-20261230T0200-1a2b3c4d",
	node_name: "pve1",
	external_id: "104",
	kind: "vm",
	platform: "proxmox",
	id_label: "VMID",
	state: "present",
	taken_at: "2026-12-30T02:00:14Z",
	delete_after: "2099-01-02T02:00:00Z",
	deleted_at: null,
	healthy: null,
	frozen: true,
	uncovered_mounts: 0,
	attempts: 0,
	last_code: null,
	last_error: null,
	stuck_code: null,
};
const PARAMS = { node: "pve1", id: "104", label: "VMID", n: null, m: null };
const step = (kind, status, code = null, detail = null) => ({
	kind,
	status,
	code,
	detail,
	params: code ? PARAMS : null,
	started_at: "2026-12-30T02:00:01Z",
	finished_at: "2026-12-30T02:00:05Z",
});
const run = (changes) => ({
	id: "r1",
	host_id: "h1",
	hosts: { friendly_name: "db-01" },
	created_at: "2026-12-30T01:59:00Z",
	started_at: "2026-12-30T02:00:00Z",
	completed_at: "2026-12-30T02:03:00Z",
	reboot_policy: "never",
	...changes,
});

const wrap = (ui) =>
	render(
		<QueryClientProvider client={new QueryClient()}>
			<ToastProvider>
				<MemoryRouter>
					<ConfirmProvider>{ui}</ConfirmProvider>
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	).container;
const show = (r) => wrap(<RunSteps run={r} canManage />);
const phases = (r) =>
	Object.fromEntries(
		runPhases(r).map((p) => [p.id, [p.title, p.state, p.note]]),
	);

describe("a run that someone stops", () => {
	const during = (state) =>
		run({
			status: "cancelled",
			phase: "pre",
			steps: [
				step("guest_check", "succeeded"),
				step("guest_snapshot", "skipped"),
				step("health_check", "skipped"),
			],
			guest_snapshot: {
				...SNAPSHOT,
				state,
				delete_after: "2026-12-30T02:02:00Z",
			},
		});

	it.each(["creating", "present", "deleting"])(
		"while the snapshot is taken: says that it is deleted (%s)",
		(state) => {
			const stopped = during(state);
			show(stopped);
			expect(
				screen.getByText(
					"Nothing was patched, so PatchMon deletes this snapshot.",
				),
			).toBeVisible();
			expect(screen.queryByText("How to go back to this snapshot")).toBeNull();
			expect(runOutcome(stopped).headline).toBe(
				"The patch on db-01 was cancelled before it started.",
			);
			expect(phases(stopped)).toMatchObject({
				start: ["Cancelled before starting", "stopped", null],
				install: ["Install updates", "skipped", null],
				health: ["Health check", "skipped", null],
			});
		},
	);

	it("while it patches: says that the snapshot stays, and blames no health check", () => {
		const stopped = run({
			status: "cancelled",
			phase: "post",
			steps: [
				step("guest_check", "succeeded"),
				step("guest_snapshot", "succeeded"),
				step("health_check", "failed", null, "The patch run cancelled."),
			],
			guest_snapshot: { ...SNAPSHOT, healthy: false },
		});
		show(stopped);
		expect(
			screen.getByText(
				/^This run was stopped\. PatchMon keeps the snapshot until .+2099.+, so that you can go back\.$/,
			),
		).toBeVisible();
		expect(screen.getByText("How to go back to this snapshot")).toBeVisible();
		expect(phases(stopped)).toMatchObject({
			snapshot: ["Snapshot taken", "done", null],
			install: ["Stopped", "stopped", null],
			health: ["Health check", "skipped", null],
		});
	});
});

describe("a maintenance window that closes first", () => {
	const DETAIL = "The maintenance window closed before the run could start";
	const TEXT = "The maintenance window closed before patching could start.";
	const closed = (steps, state) =>
		run({
			status: "timed_out",
			phase: "pre",
			failure: { cause: "window_closed" },
			steps,
			guest_snapshot: { ...SNAPSHOT, state },
		});

	it("while the snapshot is taken", () => {
		const late = closed(
			[
				step("guest_check", "succeeded"),
				step("guest_snapshot", "failed", "window_closed", DETAIL),
				step("health_check", "skipped"),
			],
			"deleting",
		);
		const card = show(late);
		expect(screen.getByText("This host was not patched.")).toBeVisible();
		expect(screen.getByText(TEXT)).toBeVisible();
		expect(card).toHaveTextContent(
			"Nothing was patched, so PatchMon deletes this snapshot.",
		);
		expect(runOutcome(late)).toMatchObject({
			headline: "The patch on db-01 did not start before its window closed.",
			detail: "Nothing was installed.",
		});
	});

	it("after the snapshot is ready: the run did not start, and no health check failed", () => {
		const late = closed(
			[
				step("guest_check", "succeeded"),
				step("guest_snapshot", "succeeded"),
				step("health_check", "failed", "window_closed", DETAIL),
			],
			"present",
		);
		show(late);
		expect(screen.getByText(TEXT)).toBeVisible();
		expect(screen.queryByText(/no snapshot could be taken/)).toBeNull();
		expect(phases(late)).toMatchObject({
			snapshot: ["Snapshot taken", "done", null],
			start: ["Not patched", "failed", TEXT],
			install: ["Install updates", "skipped", null],
			health: ["Health check", "skipped", null],
		});
	});

	it("says so for a host that went offline after its snapshot", () => {
		const offline = run({
			status: "failed",
			phase: "pre",
			steps: [
				step("guest_check", "succeeded"),
				step("guest_snapshot", "succeeded"),
				step("health_check", "failed", "guest_offline", "x"),
			],
			guest_snapshot: SNAPSHOT,
		});
		show(offline);
		expect(
			screen.getByText("db-01 went offline before patching could start."),
		).toBeVisible();
		expect(runOutcome(offline).detail).toBe(
			"It went offline before patching could start, so nothing was installed.",
		);
	});
});

describe("a run with the snapshot of an earlier run", () => {
	const kept = run({
		status: "timed_out",
		phase: "pre",
		failure: { cause: "window_closed" },
		steps: [
			step("guest_check", "succeeded"),
			step("guest_snapshot", "failed", "window_closed", "x"),
		],
		guest_snapshot: { ...SNAPSHOT, patch_run_id: "r0", healthy: false },
	});

	it("does not say that it is deleted, and shows how to go back", () => {
		const card = show(kept);
		expect(card).toHaveTextContent(
			"This snapshot was taken for an earlier run.",
		);
		expect(card).not.toHaveTextContent(/deletes this snapshot/);
		expect(card).toHaveTextContent(
			/The last run did not finish, or the host was not healthy after it\. PatchMon keeps the snapshot until .+2099/,
		);
		expect(card).not.toHaveTextContent(/for longer/);
		expect(screen.getByText("How to go back to this snapshot")).toBeVisible();
	});
});

describe("a snapshot that cannot be deleted", () => {
	const due = (changes) => ({
		...SNAPSHOT,
		healthy: true,
		delete_after: "2026-12-26T02:00:00Z",
		attempts: 3,
		...changes,
	});
	const text = (snapshot) =>
		wrap(<SnapshotDetails snapshot={snapshot} canManage onDelete={() => {}} />);

	it.each([
		[
			"snapshot_failed",
			"PatchMon tried 3 times to delete this snapshot and could not. Deleting it on pve1 failed. Check the task log on pve1. It tries again by itself.",
		],
		[
			"snapshot_timeout",
			"PatchMon tried 3 times to delete this snapshot and could not. Deleting it on pve1 did not finish in time. It tries again by itself.",
		],
		[
			"provider_busy",
			"PatchMon tried 3 times to delete this snapshot and could not. pve1 is already making or removing another snapshot. Try again later. It tries again by itself.",
		],
	])("says why after several tries: %s", (last_code, sentence) => {
		const card = text(due({ last_code, last_error: "raw" }));
		expect(card).toHaveTextContent(sentence);
		expect(card).toHaveTextContent("Waits for the next try");
		expect(card).not.toHaveTextContent(/The snapshot of this host/);
	});

	it("does not promise to delete a snapshot that is not PatchMon's any more", () => {
		const card = text(due({ last_code: "not_our_snapshot" }));
		expect(card).toHaveTextContent(
			"It was changed outside PatchMon. Delete it on pve1 if you no longer need it.",
		);
		expect(card).not.toHaveTextContent(
			/tries again|next try|Due now|Deleted automatically/,
		);
	});

	const orphan = (changes) =>
		due({
			node_host_id: null,
			clustered: null,
			last_code: "node_offline",
			...changes,
		});

	it.each(["creating", "present", "deleting"])(
		"closes only the record once the node is no longer in PatchMon (%s)",
		async (state) => {
			hypervisorAPI.deleteSnapshot.mockResolvedValue({
				status: 200,
				data: { id: "s1", state: "missing" },
			});
			const card = show(
				run({
					status: "completed",
					phase: "post",
					steps: [step("guest_snapshot", "succeeded")],
					guest_snapshot: orphan({ state }),
				}),
			);
			expect(card).toHaveTextContent(
				"pve1 is no longer in PatchMon, so PatchMon cannot delete this snapshot. Remove it there by hand, then delete it here to close its record.",
			);
			expect(card).not.toHaveTextContent(
				/tries again|Being taken|Being deleted|Deleted automatically/,
			);
			await userEvent.click(
				screen.getByRole("button", { name: /^Delete snapshot/ }),
			);
			const dialog = await screen.findByRole("dialog", {
				name: "Delete this snapshot from PatchMon",
			});
			expect(dialog).toHaveTextContent(
				`pve1 is no longer in PatchMon, so nothing is deleted there. Remove ${SNAPSHOT.name} on pve1 by hand first.`,
			);
			await userEvent.click(
				within(dialog).getByRole("button", { name: "Delete snapshot" }),
			);
			expect(
				await screen.findByText(
					"PatchMon closed the record of this snapshot. Nothing was deleted on pve1. If the snapshot is still there, remove it by hand.",
				),
			).toBeVisible();
		},
	);

	it("shows no recovery steps once its record is closed", () => {
		const card = text(due({ state: "missing", stuck_code: "guest_locked" }));
		expect(card).toHaveTextContent("No longer there");
		expect(card).not.toHaveTextContent(/Needs attention|recover/);
	});

	it.each([
		[true, true],
		[false, false],
		[null, false],
	])(
		"warns about other nodes only in a cluster (clustered: %s)",
		async (clustered, warned) => {
			show(
				run({
					status: "completed",
					phase: "post",
					steps: [step("guest_snapshot", "succeeded")],
					guest_snapshot: due({ clustered, last_code: "guest_not_here" }),
				}),
			);
			await userEvent.click(
				screen.getByRole("button", { name: /^Delete snapshot/ }),
			);
			const dialog = await screen.findByRole("dialog");
			expect(dialog).toHaveTextContent(/looks for the guest/);
			const text = "Check nodes that PatchMon does not manage first.";
			if (warned) expect(dialog).toHaveTextContent(text);
			else expect(dialog).not.toHaveTextContent(text);
		},
	);
});

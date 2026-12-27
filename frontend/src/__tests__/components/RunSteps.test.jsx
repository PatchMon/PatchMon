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
import { formatDate } from "../../utils/api";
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

	const STUCK = run({
		status: "failed",
		phase: "pre",
		steps: [
			step("guest_check", "succeeded"),
			step("guest_snapshot", "failed", {
				code: "guest_paused",
				detail: "Server text",
				params: { node: "pve1", id: "104", label: "VMID", n: null, m: null },
			}),
		],
		guest_snapshot: {
			...SNAPSHOT,
			state: "creating",
			taken_at: null,
			stuck_code: "guest_paused",
		},
	});

	it("says once that the guest needs a person, and leads to the recovery steps", () => {
		show(STUCK);
		expect(screen.getByText(/its guest needs your attention/)).toBeVisible();
		expect(screen.getByText("Needs attention")).toBeVisible();
		expect(screen.queryByText("Being taken")).toBeNull();
		expect(
			screen.getAllByText(
				"An interrupted snapshot task on pve1 left db-01 paused, so it does not run.",
			),
		).toHaveLength(1);
		expect(screen.getByText(/task history/)).toBeVisible();
		expect(
			screen.getByRole("link", { name: /How to recover the guest/ }),
		).toHaveAttribute(
			"href",
			"https://patchmon.net/docs/patchmon-admin-guide#if-a-snapshot-task-was-interrupted",
		);
		expect(runOutcome(STUCK).detail).toMatch(/has to recover the guest/);
	});

	it("still says what happened once the guest has been recovered", () => {
		show({
			...STUCK,
			steps: [step("guest_snapshot", "failed", { code: "guest_left_locked" })],
			guest_snapshot: { ...STUCK.guest_snapshot, stuck_code: null },
		});
		expect(
			screen.getByText(
				"An interrupted snapshot task on pve1 left db-01 locked.",
			),
		).toBeVisible();
	});

	it.each([
		[
			"guest_frozen",
			"After a snapshot, the file systems of db-01 (VMID 104 on pve1) may still be frozen, so programs in it cannot write. PatchMon does not repair this and patches nothing on this host until they are thawed.",
			/may still be frozen after a snapshot, so nothing was installed/,
		],
		[
			"task_hanging",
			"A snapshot task for db-01 (VMID 104 on pve1) has been running for more than 10 minutes and does not end. The guest may be frozen. PatchMon does not stop the task and patches nothing on this host until it has ended.",
			/does not end, so nothing was installed/,
		],
	])("says what a person has to look at: %s", (code, text, outcome) => {
		const bad = {
			...STUCK,
			steps: [step("guest_snapshot", "failed", { code, detail: "Server" })],
			guest_snapshot: { ...STUCK.guest_snapshot, stuck_code: code },
		};
		const { container } = show(bad);
		expect(screen.getAllByText(text)).toHaveLength(1);
		expect(screen.getByText(/its guest needs your attention/)).toBeVisible();
		expect(
			screen.getByRole("link", { name: /How to recover the guest/ }),
		).toBeVisible();
		expect(runOutcome(bad).detail).toMatch(outcome);
		expect(container.textContent).not.toMatch(/PatchMon (repairs|thaws|stops)/);
		expect(screen.queryByRole("button", { name: /Delete/ })).toBeNull();
	});

	it.each([
		[null, true],
		[false, false],
		[undefined, false],
	])(
		"says when it is not known whether the guest runs again (thawed: %s)",
		(thawed, said) => {
			const { container } = show({
				...STUCK,
				steps: [step("guest_snapshot", "failed", { code: "guest_frozen" })],
				guest_snapshot: {
					...STUCK.guest_snapshot,
					stuck_code: "guest_frozen",
					thawed,
				},
			});
			expect(container.textContent).toMatch(/may still be frozen/);
			expect(
				/does not know whether the guest is running again/.test(
					container.textContent,
				),
			).toBe(said);
		},
	);

	it("gives the start of a hanging task in local time everywhere", () => {
		const since = "2026-12-30T02:00:00Z";
		const bad = {
			...STUCK,
			steps: [
				step("guest_snapshot", "failed", {
					code: "task_hanging",
					params: { node: "pve1", id: "104", label: "VMID", since },
				}),
			],
			guest_snapshot: { ...STUCK.guest_snapshot, stuck_code: "task_hanging" },
		};
		const { container } = show(bad);
		const text = `has been running since ${formatDate(since)} and does not end`;
		expect(container).toHaveTextContent(text);
		expect(runPhases(bad).find((p) => p.id === "snapshot").note).toContain(
			text,
		);
	});

	it("says that the node is busy", () => {
		show(
			run({
				status: "failed",
				phase: "pre",
				steps: [
					step("guest_check", "failed", {
						code: "node_busy",
						params: { node: "pve1" },
					}),
				],
			}),
		);
		expect(
			screen.getByText(/^pve1 is still being patched or restarted\./),
		).toBeVisible();
	});

	it("does not call a busy guest stuck", () => {
		const busy = run({
			status: "failed",
			phase: "pre",
			steps: [step("guest_check", "failed", { code: "guest_locked" })],
		});
		show(busy);
		expect(screen.getByText(/is busy with another task/)).toBeVisible();
		expect(
			screen.queryByRole("link", { name: /How to recover the guest/ }),
		).toBeNull();
		expect(runOutcome(busy).detail).toMatch(/could not take a snapshot first/);
	});

	it("says it on the snapshot when the task that deletes it was interrupted", () => {
		show(
			run({
				status: "completed",
				phase: "post",
				guest_snapshot: {
					...SNAPSHOT,
					last_code: "snapshot_timeout",
					stuck_code: "guest_locked",
				},
			}),
		);
		expect(screen.getByRole("alert")).toHaveTextContent(
			"An interrupted snapshot task on pve1 left this host locked.",
		);
		expect(
			screen.getByRole("link", { name: /How to recover the guest/ }),
		).toBeVisible();
		expect(screen.getByText("Needs attention")).toBeVisible();
		expect(screen.queryByText("Available")).toBeNull();
		expect(screen.queryByText(/tries again by itself/)).toBeNull();
		expect(screen.queryByText("How to go back to this snapshot")).toBeNull();
		expect(screen.queryByRole("button", { name: /Delete/ })).toBeNull();
	});

	it("reads well when the hypervisor's name is not shared", async () => {
		const { container } = show(
			run({
				status: "completed",
				guest_snapshot: { ...SNAPSHOT, node_name: null, node_host_id: null },
			}),
		);
		await userEvent.click(screen.getByText("How to go back to this snapshot"));
		expect(screen.getByText("VM 104")).toBeVisible();
		expect(container.textContent).toMatch(/Or as root on the hypervisor:/);
		expect(container.textContent).not.toMatch(/null|undefined/);
	});

	it.each([
		["guest_not_here", /VMID 104 is no longer on pve1\./],
		["proof_failed", /pve1 could not confirm that guest 104 is this host\./],
	])(
		"keeps the snapshot and says why when it cannot be deleted: %s",
		(code, text) => {
			show(run({ guest_snapshot: { ...SNAPSHOT, last_code: code } }));
			expect(
				screen.getByText(/tried to delete this snapshot/),
			).toHaveTextContent(text);
			expect(screen.getByText("Available")).toBeVisible();
		},
	);

	const deleteLeft = async (code = "guest_not_here") => {
		show(run({ guest_snapshot: { ...SNAPSHOT, last_code: code } }));
		await userEvent.click(
			screen.getByRole("button", { name: /^Delete snapshot/ }),
		);
		const dialog = await screen.findByRole("dialog");
		expect(dialog).toHaveTextContent(
			"If that guest was deleted, only the record of the snapshot is closed.",
		);
		await userEvent.click(
			within(dialog).getByRole("button", { name: "Delete snapshot" }),
		);
	};

	it.each(["guest_not_here", "identity_changed"])(
		"does not say deleted when only the record is closed: %s",
		async (code) => {
			hypervisorAPI.deleteSnapshot.mockResolvedValue({
				status: 200,
				data: { id: "s1", state: "missing" },
			});
			await deleteLeft(code);
			expect(
				await screen.findByText(
					/closed the record of this snapshot\. Nothing was deleted on a hypervisor\./,
				),
			).toBeVisible();
			expect(screen.queryByText("The snapshot is being deleted")).toBeNull();
		},
	);

	it.each([
		[
			"guest_on_another_node",
			"VMID 104 is on pve2. Verify the link of its host, and PatchMon can remove the snapshot there.",
		],
		[
			"cluster_not_reporting",
			"pve2 has not sent its guest list since 25 Dec 2026, 14:05 UTC, so VMID 104 may still be there.",
		],
	])(
		"shows the server's reason when the guest may still exist: %s",
		async (code, error) => {
			hypervisorAPI.deleteSnapshot.mockRejectedValue({
				response: { status: 409, data: { code, error } },
			});
			await deleteLeft();
			expect(await screen.findByText(error)).toBeVisible();
		},
	);

	it("mentions a deleted guest only when the guest is not where it was", () => {
		show(run({ guest_snapshot: SNAPSHOT }));
		expect(screen.queryByText(/If the guest was deleted/)).toBeNull();
	});

	it("shows the same whether or not the hypervisor confirmed the freeze", () => {
		const texts = [true, false, null].map((frozen) => {
			const { container, unmount } = show(
				run({ guest_snapshot: { ...SNAPSHOT, frozen } }),
			);
			const text = container.textContent;
			unmount();
			return text;
		});
		expect(texts[0]).toContain(SNAPSHOT.name);
		expect(new Set(texts).size).toBe(1);
	});

	it.each([
		["2099-01-02T02:00:00Z", 1, 0],
		[null, 1, 0],
		["2020-01-02T02:00:00Z", 0, 1],
	])(
		"says that it keeps the snapshot only until it is due (%s)",
		(delete_after, kept, waits) => {
			show(
				run({
					status: "completed",
					guest_snapshot: {
						...SNAPSHOT,
						healthy: false,
						delete_after,
						last_code: "node_no_answer",
					},
				}),
			);
			expect(screen.queryAllByText(/PatchMon keeps the snapshot/)).toHaveLength(
				kept,
			);
			expect(screen.queryAllByText("Waits for the next try")).toHaveLength(
				waits,
			);
			expect(screen.getByText(/It tries again by itself/)).toBeVisible();
		},
	);

	it("says that a snapshot is due now when nothing was tried yet", () => {
		show(
			run({
				guest_snapshot: { ...SNAPSHOT, delete_after: "2020-01-02T02:00:00Z" },
			}),
		);
		expect(screen.getByText("Due now")).toBeVisible();
		expect(screen.queryByText(/2020/)).toBeNull();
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

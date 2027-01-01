import { describe, expect, it } from "vitest";
import {
	PHASE,
	REBOOT_QUEUE_GRACE_MS,
	restartNeedsLookup,
	restartStillMoving,
	restartVerdictPending,
	roughSpan,
	runPhases,
	runRebootFor,
} from "../../utils/runPhases";

const NOW = Date.parse("2026-12-03T12:00:00Z");
const ago = (ms) => new Date(NOW - ms).toISOString();
const MIN = 60_000;

const run = (overrides = {}) => ({
	id: "run-1",
	status: "queued",
	dry_run: false,
	created_at: ago(30 * MIN),
	started_at: "",
	completed_at: "",
	scheduled_at: "",
	triggered_by_username: "alice",
	approved_by_username: null,
	reboot_policy: "never",
	reboot_required: null,
	hosts: { id: "h1" },
	...overrides,
});

const phasesOf = (r, viewer = null, opts = {}) =>
	runPhases(r, viewer, { now: NOW, ...opts });

const shape = (list) => list.map((p) => [p.id, p.state, p.title]);

describe("runPhases", () => {
	it("says why a run waits before its snapshot", () => {
		const waiting = (step) =>
			phasesOf(
				run({
					status: "running",
					phase: "pre",
					hosts: { id: "h1", friendly_name: "db-01" },
					steps: [
						{ kind: "guest_check", status: "pending", ...step },
						{ kind: "guest_snapshot", status: "pending" },
						{ kind: "health_check", status: "pending" },
					],
				}),
			).find((p) => p.id === "snapshot");
		expect(
			waiting({ code: "node_offline", params: { node: "pve1" } }),
		).toMatchObject({
			state: PHASE.CURRENT,
			title: "Waiting for the hypervisor",
			note: "The agent on pve1 is offline. PatchMon waits up to 2 minutes for it.",
		});
		expect(waiting({ code: null })).toMatchObject({
			title: "Getting ready for a snapshot",
			note: null,
		});
	});

	it("returns nothing without a run", () => {
		expect(runPhases(null)).toEqual([]);
		expect(runPhases({})).toEqual([]);
	});

	it("numbers every step from 1", () => {
		const list = phasesOf(run());
		expect(list.map((p) => p.step)).toEqual([1, 2, 3, 4, 5]);
	});

	it("names the viewer as you", () => {
		expect(phasesOf(run(), { username: "Alice" })[0].title).toBe(
			"Asked for by you",
		);
		expect(phasesOf(run(), { username: "bob" })[0].title).toBe(
			"Asked for by alice",
		);
		expect(phasesOf(run({ triggered_by_username: null }))[0].title).toBe(
			"Asked for",
		);
	});

	it("queued: waits for the host to pick it up", () => {
		expect(shape(phasesOf(run()))).toEqual([
			["asked", PHASE.DONE, "Asked for by alice"],
			["start", PHASE.CURRENT, "Waiting for the host to pick it up"],
			["install", PHASE.UPCOMING, "Install updates"],
			["check", PHASE.UPCOMING, "Check the result"],
			["restart", PHASE.SKIPPED, "Reboot"],
		]);
		expect(phasesOf(run())[0].time).toBe(ago(30 * MIN));
		expect(phasesOf(run())[4].detail).toBe("Not asked for");
	});

	it("scheduled, and queued with a future time: waits to start at that time", () => {
		const at = new Date(NOW + 60 * MIN).toISOString();
		for (const status of ["scheduled", "queued"]) {
			const start = phasesOf(run({ status, scheduled_at: at }))[1];
			expect(start).toMatchObject({
				state: PHASE.CURRENT,
				title: "Waiting to start",
				time: at,
			});
		}
	});

	it("pending_approval: waits for approval before anything starts", () => {
		expect(shape(phasesOf(run({ status: "pending_approval" })))).toEqual([
			["asked", PHASE.DONE, "Asked for by alice"],
			["approval", PHASE.CURRENT, "Waiting for approval"],
			["start", PHASE.UPCOMING, "Start on the host"],
			["install", PHASE.UPCOMING, "Install updates"],
			["check", PHASE.UPCOMING, "Check the result"],
			["restart", PHASE.SKIPPED, "Reboot"],
		]);
	});

	it("an approved four-eyes run hands over to the new run", () => {
		expect(
			shape(phasesOf(run({ status: "approved", approved_by_username: "bob" }))),
		).toEqual([
			["asked", PHASE.DONE, "Asked for by alice"],
			["approval", PHASE.DONE, "Approved by bob"],
			["handoff", PHASE.DONE, "Patch run created"],
		]);
	});

	it("running: shows the approver, start time and elapsed install time", () => {
		const list = phasesOf(
			run({
				status: "running",
				started_at: ago(5 * MIN),
				approved_by_username: "bob",
				reboot_policy: "if_required",
			}),
		);
		expect(shape(list)).toEqual([
			["asked", PHASE.DONE, "Asked for by alice"],
			["approval", PHASE.DONE, "Approved by bob"],
			["start", PHASE.DONE, "Started on the host"],
			["install", PHASE.CURRENT, "Installing updates"],
			["check", PHASE.UPCOMING, "Check the result"],
			["restart", PHASE.UPCOMING, "Reboot"],
		]);
		expect(list[2].time).toBe(ago(5 * MIN));
		expect(list[3].detail).toBe("5 min");
		expect(list[5].detail).toBe("Only if needed");
	});

	it("completed while the host report is still due: checking the result", () => {
		const list = phasesOf(
			run({
				status: "completed",
				started_at: ago(10 * MIN),
				completed_at: ago(2 * MIN),
				hosts: { id: "h1", awaiting_post_patch_report_run_id: "run-1" },
			}),
		);
		expect(list[2]).toMatchObject({
			id: "install",
			state: PHASE.DONE,
			title: "Updates installed",
			time: ago(2 * MIN),
		});
		expect(list[3]).toMatchObject({
			state: PHASE.CURRENT,
			title: "Checking the result",
		});
	});

	it("completed with the report in: result checked, without the time of a later report", () => {
		const list = phasesOf(
			run({
				status: "completed",
				started_at: ago(10 * MIN),
				completed_at: ago(2 * MIN),
				hosts: { id: "h1", last_update: ago(1 * MIN) },
			}),
		);
		expect(list[3]).toMatchObject({
			state: PHASE.DONE,
			title: "Result checked",
			time: null,
		});
		expect(list.every((p) => p.state !== PHASE.CURRENT)).toBe(true);
	});

	describe("reboot after a completed run", () => {
		const done = (overrides = {}) =>
			run({
				status: "completed",
				started_at: ago(10 * MIN),
				completed_at: ago(5 * MIN),
				reboot_policy: "always",
				...overrides,
			});
		const restart = (r, reboot) => phasesOf(r, null, { reboot }).at(-1);

		it("is not needed when the policy is if_required and the host did not ask", () => {
			expect(
				restart(
					done({ reboot_policy: "if_required", reboot_required: false }),
					null,
				),
			).toMatchObject({ state: PHASE.SKIPPED, detail: "Not needed" });
		});

		it("waits for the host's verdict when if_required has none yet", () => {
			expect(
				restart(
					done({ reboot_policy: "if_required", reboot_required: null }),
					null,
				),
			).toMatchObject({ state: PHASE.UPCOMING, detail: "Only if needed" });
		});

		it("counts the queue grace from the run's last change", () => {
			expect(
				restart(done({ updated_at: ago(REBOOT_QUEUE_GRACE_MS / 2) }), null)
					.state,
			).toBe(PHASE.UPCOMING);
		});

		it("is upcoming while the reboot record is still loading", () => {
			expect(restart(done(), undefined).state).toBe(PHASE.UPCOMING);
		});

		it("is upcoming just after completion, then not queued", () => {
			const fresh = done({ completed_at: ago(REBOOT_QUEUE_GRACE_MS / 2) });
			expect(restart(fresh, null).state).toBe(PHASE.UPCOMING);
			expect(restart(done(), null)).toMatchObject({
				state: PHASE.SKIPPED,
				detail: "Not queued",
			});
		});

		it.each([
			["queued", PHASE.CURRENT, "Reboot queued"],
			["sent", PHASE.CURRENT, "Reboot sent to the host"],
			["rebooting", PHASE.CURRENT, "Rebooting"],
			["completed", PHASE.DONE, "Rebooted"],
			["failed", PHASE.FAILED, "Reboot failed"],
			["refused", PHASE.FAILED, "Reboot refused"],
			["timed_out", PHASE.FAILED, "Reboot timed out"],
			["cancelled", PHASE.STOPPED, "Reboot cancelled"],
		])("maps a %s reboot", (status, state, title) => {
			const p = restart(done(), {
				status,
				patch_run_id: "run-1",
				completed_at: ago(MIN),
				error_message: status === "refused" ? "policy.yaml forbids it" : null,
			});
			expect(p).toMatchObject({ state, title });
			if (status === "refused") expect(p.note).toBe("policy.yaml forbids it");
			if (status === "completed") expect(p.time).toBe(ago(MIN));
		});

		it("shows a scheduled reboot with its time", () => {
			const at = new Date(NOW + 10 * MIN).toISOString();
			expect(
				restart(done(), { status: "queued", scheduled_at: at }),
			).toMatchObject({
				state: PHASE.CURRENT,
				title: "Reboot scheduled",
				time: at,
			});
		});
	});

	it.each([
		["failed", "Install failed"],
		["timed_out", "Install timed out"],
		["agent_disconnected", "Host disconnected"],
	])(
		"%s after starting: install fails, later steps are skipped",
		(status, title) => {
			const list = phasesOf(
				run({
					status,
					started_at: ago(10 * MIN),
					completed_at: ago(MIN),
					reboot_policy: "always",
				}),
			);
			expect(shape(list)).toEqual([
				["asked", PHASE.DONE, "Asked for by alice"],
				["start", PHASE.DONE, "Started on the host"],
				["install", PHASE.FAILED, title],
				["check", PHASE.SKIPPED, "Check the result"],
				["restart", PHASE.SKIPPED, "Reboot"],
			]);
		},
	);

	it.each([
		["failed", "Did not start"],
		["timed_out", "Did not start in time"],
		["agent_disconnected", "Host disconnected before starting"],
	])("%s before starting: the start step fails", (status, title) => {
		const list = phasesOf(run({ status }));
		expect(list[1]).toMatchObject({ state: PHASE.FAILED, title });
		expect(list.slice(2).map((p) => p.state)).toEqual([
			PHASE.SKIPPED,
			PHASE.SKIPPED,
			PHASE.SKIPPED,
		]);
	});

	it("cancelled while running is stopped, not failed", () => {
		const list = phasesOf(
			run({
				status: "cancelled",
				started_at: ago(10 * MIN),
				completed_at: ago(MIN),
			}),
		);
		expect(list[2]).toMatchObject({ state: PHASE.STOPPED, title: "Stopped" });
		expect(list.some((p) => p.state === PHASE.FAILED)).toBe(false);
	});

	it("cancelled before starting", () => {
		expect(phasesOf(run({ status: "cancelled" }))[1]).toMatchObject({
			state: PHASE.STOPPED,
			title: "Cancelled before starting",
		});
	});

	describe("dry runs", () => {
		const dry = (overrides = {}) => run({ dry_run: true, ...overrides });

		it("pending_validation: waits for the host to answer", () => {
			expect(shape(phasesOf(dry({ status: "pending_validation" })))).toEqual([
				["asked", PHASE.DONE, "Asked for by alice"],
				["preview", PHASE.CURRENT, "Waiting for the host to answer"],
				["approval", PHASE.UPCOMING, "Approval"],
				["handoff", PHASE.UPCOMING, "Install updates"],
			]);
		});

		it("queued for an offline host: still waits for the host", () => {
			expect(phasesOf(dry({ status: "queued" }))[1]).toMatchObject({
				state: PHASE.CURRENT,
				title: "Waiting for the host to answer",
			});
		});

		it("running: checks what would change", () => {
			const list = phasesOf(
				dry({ status: "running", started_at: ago(30_000) }),
			);
			expect(list[1]).toMatchObject({
				state: PHASE.CURRENT,
				title: "Checking what would change",
				detail: "30 s",
			});
		});

		it.each(["validated", "dry_run_completed"])(
			"%s: waits for approval",
			(status) => {
				const list = phasesOf(dry({ status, completed_at: ago(MIN) }));
				expect(list[1]).toMatchObject({
					state: PHASE.DONE,
					title: "Preview finished",
					time: ago(MIN),
				});
				expect(list[2]).toMatchObject({
					state: PHASE.CURRENT,
					title: "Waiting for approval",
				});
			},
		);

		it("used without an approval: says so and names no approval", () => {
			const used = dry({
				status: "approved",
				completed_at: ago(MIN),
				used_without_approval: true,
			});
			expect(shape(phasesOf(used))).toEqual([
				["asked", PHASE.DONE, "Asked for by alice"],
				["preview", PHASE.DONE, "Preview finished"],
				["handoff", PHASE.DONE, "Used for a patch run"],
			]);
			expect(
				shape(phasesOf({ ...used, used_without_approval: false })).map(
					(p) => p[2],
				),
			).toContain("Approved");
		});

		it("approved: hands over to the patch run", () => {
			expect(
				shape(
					phasesOf(
						dry({
							status: "approved",
							completed_at: ago(MIN),
							approved_by_username: "alice",
						}),
						"alice",
					),
				),
			).toEqual([
				["asked", PHASE.DONE, "Asked for by you"],
				["preview", PHASE.DONE, "Preview finished"],
				["approval", PHASE.DONE, "Approved by you"],
				["handoff", PHASE.DONE, "Patch run created"],
			]);
		});

		it("approved without a finished preview: preview skipped", () => {
			expect(phasesOf(dry({ status: "approved" }))[1]).toMatchObject({
				state: PHASE.SKIPPED,
				title: "Preview skipped",
			});
		});

		it("failed: preview fails, later steps skipped", () => {
			expect(shape(phasesOf(dry({ status: "failed" })))).toEqual([
				["asked", PHASE.DONE, "Asked for by alice"],
				["preview", PHASE.FAILED, "Preview failed"],
				["approval", PHASE.SKIPPED, "Approval"],
				["handoff", PHASE.SKIPPED, "Install updates"],
			]);
		});

		it("cancelled: preview stopped", () => {
			expect(phasesOf(dry({ status: "cancelled" }))[1]).toMatchObject({
				state: PHASE.STOPPED,
				title: "Preview cancelled",
			});
		});

		it("has no reboot step", () => {
			expect(
				phasesOf(dry({ reboot_policy: "always" })).some(
					(p) => p.id === "restart",
				),
			).toBe(false);
		});
	});
});

describe("reboot lookup helpers", () => {
	const completed = (overrides = {}) =>
		run({
			status: "completed",
			completed_at: ago(MIN),
			reboot_policy: "always",
			...overrides,
		});

	it("only looks up reboots for a completed run whose policy wants one", () => {
		expect(restartNeedsLookup(completed())).toBe(true);
		expect(
			restartNeedsLookup(
				completed({ reboot_policy: "if_required", reboot_required: true }),
			),
		).toBe(true);
		expect(
			restartNeedsLookup(
				completed({ reboot_policy: "if_required", reboot_required: false }),
			),
		).toBe(false);
		expect(restartNeedsLookup(completed({ reboot_policy: "never" }))).toBe(
			false,
		);
		expect(restartNeedsLookup(completed({ dry_run: true }))).toBe(false);
		expect(restartNeedsLookup(run({ reboot_policy: "always" }))).toBe(false);
	});

	it("keeps polling while the reboot is active or not yet queued", () => {
		expect(restartStillMoving(completed(), null, NOW)).toBe(true);
		expect(
			restartStillMoving(completed({ completed_at: ago(10 * MIN) }), null, NOW),
		).toBe(false);
		expect(restartStillMoving(completed(), { status: "sent" }, NOW)).toBe(true);
		expect(restartStillMoving(completed(), { status: "completed" }, NOW)).toBe(
			false,
		);
	});

	it("polls for the reboot verdict of a recent if_required run", () => {
		const pending = completed({
			reboot_policy: "if_required",
			reboot_required: null,
		});
		expect(restartVerdictPending(pending, NOW)).toBe(true);
		expect(
			restartVerdictPending({ ...pending, reboot_required: false }, NOW),
		).toBe(false);
		expect(
			restartVerdictPending({ ...pending, completed_at: ago(60 * MIN) }, NOW),
		).toBe(false);
		expect(restartVerdictPending(completed(), NOW)).toBe(false);
	});

	it("finds the reboot belonging to this run", () => {
		expect(runRebootFor(undefined, "run-1")).toBeUndefined();
		expect(runRebootFor([{ patch_run_id: "other" }], "run-1")).toBeNull();
		expect(
			runRebootFor([{ patch_run_id: "other" }], "run-1", 1),
		).toBeUndefined();
		expect(
			runRebootFor(
				[
					{ id: "a", patch_run_id: "other" },
					{ id: "b", patch_run_id: "run-1" },
				],
				"run-1",
			),
		).toMatchObject({ id: "b" });
	});

	it("rounds spans", () => {
		expect(roughSpan(45_000)).toBe("45 s");
		expect(roughSpan(5 * MIN)).toBe("5 min");
		expect(roughSpan(60 * MIN)).toBe("1 h");
		expect(roughSpan(95 * MIN)).toBe("1 h 35 min");
		expect(roughSpan(-5)).toBe("0 s");
	});
});

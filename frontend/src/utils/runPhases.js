import { reasonInfo, stepCode } from "./hypervisorText";

export const PHASE = {
	DONE: "done",
	CURRENT: "current",
	UPCOMING: "upcoming",
	FAILED: "failed",
	SKIPPED: "skipped",
	STOPPED: "stopped",
};

export const PHASE_SPOKEN = {
	done: "done",
	current: "in progress",
	upcoming: "not started",
	failed: "failed",
	skipped: "skipped",
	stopped: "stopped",
};

export const REBOOT_QUEUE_GRACE_MS = 2 * 60 * 1000;

const FAILURES = new Set(["failed", "timed_out", "agent_disconnected"]);
// The server sets used_without_approval on a dry run that a patch run used directly, so nobody approved it.
export const isUsedDryRun = (run) =>
	Boolean(run?.dry_run) &&
	run.status === "approved" &&
	run.used_without_approval === true;

export const USED_DRY_RUN = "Used for a patch run";

const PREVIEW_DONE = new Set(["validated", "dry_run_completed", "approved"]);
const ACTIVE_REBOOT = new Set(["queued", "sent", "rebooting"]);

const ts = (value) => {
	const t = Date.parse(value || "");
	return Number.isFinite(t) ? t : null;
};

const lastChange = (run) => {
	const times = [ts(run.completed_at), ts(run.updated_at)].filter(
		(t) => t != null,
	);
	return times.length ? Math.max(...times) : null;
};

const iso = (value) => (ts(value) == null ? null : value);

export const roughSpan = (ms) => {
	const s = Math.max(0, Math.round(ms / 1000));
	if (s < 60) return `${s} s`;
	if (s < 3600) return `${Math.floor(s / 60)} min`;
	const h = Math.floor(s / 3600);
	const m = Math.floor((s % 3600) / 60);
	return m ? `${h} h ${m} min` : `${h} h`;
};

const viewerName = (viewer) =>
	typeof viewer === "string" ? viewer : viewer?.username || null;

const person = (username, viewer) => {
	if (!username) return null;
	const me = viewerName(viewer);
	return me && me.toLowerCase() === String(username).toLowerCase()
		? "you"
		: username;
};

const phase = (id, title, state, extra = {}) => ({
	id,
	title,
	state,
	time: null,
	detail: null,
	note: null,
	...extra,
});

const elapsed = (run, now) => {
	const start = ts(run.started_at);
	return start == null ? null : roughSpan(now - start);
};

export const credentialOf = (run) =>
	`API credential ${run.api_credential_name}${run.triggered_by_username ? ` of ${run.triggered_by_username}` : ""}`;

const askedPhase = (run, viewer) => {
	const by = run.api_credential_name
		? credentialOf(run)
		: person(run.triggered_by_username, viewer);
	return phase("asked", by ? `Asked for by ${by}` : "Asked for", PHASE.DONE, {
		time: iso(run.created_at),
	});
};

const rebootPhase = (reboot, now) => {
	const note = reboot.error_message ? String(reboot.error_message).trim() : "";
	switch (reboot.status) {
		case "queued": {
			const at = ts(reboot.scheduled_at);
			return at != null && at > now
				? phase("restart", "Reboot scheduled", PHASE.CURRENT, {
						time: reboot.scheduled_at,
					})
				: phase("restart", "Reboot queued", PHASE.CURRENT);
		}
		case "sent":
			return phase("restart", "Reboot sent to the host", PHASE.CURRENT);
		case "rebooting":
			return phase("restart", "Rebooting", PHASE.CURRENT);
		case "completed":
			return phase("restart", "Rebooted", PHASE.DONE, {
				time: iso(reboot.completed_at),
			});
		case "refused":
			return phase("restart", "Reboot refused", PHASE.FAILED, {
				note: note || null,
			});
		case "timed_out":
			return phase("restart", "Reboot timed out", PHASE.FAILED, {
				note: note || null,
			});
		case "cancelled":
			return phase("restart", "Reboot cancelled", PHASE.STOPPED);
		default:
			return phase("restart", "Reboot failed", PHASE.FAILED, {
				note: note || null,
			});
	}
};

const restartPhase = (run, { reboot, now }) => {
	const policy = run.reboot_policy || "never";
	if (policy === "never") {
		return phase("restart", "Reboot", PHASE.SKIPPED, {
			detail: "Not asked for",
		});
	}
	if (run.status !== "completed") {
		const terminal =
			FAILURES.has(run.status) ||
			run.status === "cancelled" ||
			run.status === "approved";
		return phase(
			"restart",
			"Reboot",
			terminal ? PHASE.SKIPPED : PHASE.UPCOMING,
			{
				detail: !terminal && policy === "if_required" ? "Only if needed" : null,
			},
		);
	}
	if (reboot) return rebootPhase(reboot, now);
	if (policy === "if_required" && run.reboot_required == null) {
		return phase("restart", "Reboot", PHASE.UPCOMING, {
			detail: "Only if needed",
		});
	}
	if (policy === "if_required" && run.reboot_required !== true) {
		return phase("restart", "Reboot", PHASE.SKIPPED, { detail: "Not needed" });
	}
	if (reboot === undefined) return phase("restart", "Reboot", PHASE.UPCOMING);
	const done = lastChange(run);
	if (done != null && now - done < REBOOT_QUEUE_GRACE_MS) {
		return phase("restart", "Reboot", PHASE.UPCOMING);
	}
	return phase("restart", "Reboot", PHASE.SKIPPED, { detail: "Not queued" });
};

const declinedPhase = (run, viewer) => {
	const by = person(run.declined_by_username, viewer);
	return phase(
		"approval",
		by ? `Declined by ${by}` : "Declined",
		PHASE.STOPPED,
		{
			time: iso(run.declined_at || run.completed_at),
			note: run.decline_reason ? String(run.decline_reason) : null,
		},
	);
};

const startFailureTitle = {
	failed: "Did not start",
	timed_out: "Did not start in time",
	agent_disconnected: "Host disconnected before starting",
};

const installFailureTitle = {
	failed: "Install failed",
	timed_out: "Install timed out",
	agent_disconnected: "Host disconnected",
};

const stepOf = (run, kind) => run.steps?.find((s) => s?.kind === kind);

const stepReason = (run, step) => {
	if (!step?.code) return step?.detail || null;
	const { text } = reasonInfo(
		stepCode(run, step),
		{
			host: run.hosts?.friendly_name || run.hosts?.hostname,
			node: run.guest_snapshot?.node_name,
			id: run.guest_snapshot?.external_id,
			...step.params,
		},
		step.detail,
	);
	return text;
};

export const isPreparing = (run) =>
	run?.status === "running" && run?.phase === "pre";

export const failedStep = (run) =>
	run?.steps?.find(
		(s) =>
			s?.status === "failed" &&
			(s.kind !== "health_check" || run.phase === "pre"),
	);

export const endedBeforePatching = (run) =>
	run?.phase === "pre" && Boolean(run.status) && run.status !== "running";

export const patchedWithoutSnapshot = (run) =>
	Boolean(
		run?.steps?.some(
			(s) => s?.kind !== "health_check" && s?.status === "warned",
		),
	);

const snapshotPhase = (run) => {
	const check = stepOf(run, "guest_check");
	const take = stepOf(run, "guest_snapshot");
	if (!check && !take) return null;
	const failed = failedStep(run);
	if (failed && failed.kind !== "health_check") {
		return phase("snapshot", "No snapshot, so not patched", PHASE.FAILED, {
			time: iso(failed.finished_at),
			note: stepReason(run, failed),
		});
	}
	const warned = [check, take].find((s) => s?.status === "warned");
	if (warned) {
		return phase("snapshot", "No snapshot taken", PHASE.SKIPPED, {
			note: stepReason(run, warned),
		});
	}
	if (take?.status === "succeeded") {
		return phase("snapshot", "Snapshot taken", PHASE.DONE, {
			time: iso(take.finished_at),
		});
	}
	if (run.status === "cancelled") {
		return phase("snapshot", "Snapshot", PHASE.STOPPED);
	}
	if (FAILURES.has(run.status) || take?.status === "skipped") {
		return phase("snapshot", "Snapshot", PHASE.SKIPPED);
	}
	if (take?.status === "running") {
		return phase("snapshot", "Taking a snapshot", PHASE.CURRENT);
	}
	if (check?.status === "running" || isPreparing(run)) {
		if (check?.status === "pending" && check.code) {
			return phase("snapshot", "Waiting for the hypervisor", PHASE.CURRENT, {
				note: `${stepReason(run, check)} PatchMon waits up to 2 minutes for it.`,
			});
		}
		return phase("snapshot", "Getting ready for a snapshot", PHASE.CURRENT);
	}
	return phase("snapshot", "Take a snapshot", PHASE.UPCOMING);
};

const healthPhase = (run) => {
	const step = stepOf(run, "health_check");
	if (!step) return null;
	if (
		endedBeforePatching(run) ||
		run.status === "cancelled" ||
		run.status === "failed"
	) {
		return phase("health", "Health check", PHASE.SKIPPED);
	}
	switch (step.status) {
		case "succeeded":
			return phase("health", "Host is healthy", PHASE.DONE, {
				time: iso(step.finished_at),
			});
		case "running":
			return phase("health", "Checking the host is healthy", PHASE.CURRENT);
		case "failed":
		case "warned":
			return phase("health", "Health check failed", PHASE.FAILED, {
				time: iso(step.finished_at),
				note: stepReason(run, step),
			});
		case "skipped":
			return phase("health", "Health check", PHASE.SKIPPED);
		default:
			return phase(
				"health",
				"Health check",
				FAILURES.has(run.status) || run.status === "cancelled"
					? PHASE.SKIPPED
					: PHASE.UPCOMING,
			);
	}
};

const executionPhases = (run, viewer, opts) => {
	const { now } = opts;
	const s = run.status;
	const phases = [askedPhase(run, viewer)];
	const approver = person(run.approved_by_username, viewer);

	if (s === "declined") {
		phases.push(declinedPhase(run, viewer));
		phases.push(phase("start", "Start on the host", PHASE.SKIPPED));
		phases.push(phase("install", "Install updates", PHASE.SKIPPED));
		phases.push(phase("check", "Check the result", PHASE.SKIPPED));
		phases.push(phase("restart", "Reboot", PHASE.SKIPPED));
		return phases;
	}

	if (s === "pending_approval") {
		phases.push(phase("approval", "Waiting for approval", PHASE.CURRENT));
	} else if (approver) {
		phases.push(phase("approval", `Approved by ${approver}`, PHASE.DONE));
	} else if (s === "approved") {
		phases.push(phase("approval", "Approved", PHASE.DONE));
	}

	if (s === "approved") {
		phases.push(phase("handoff", "Patch run created", PHASE.DONE));
		return phases;
	}

	const failed = FAILURES.has(s);
	const cancelled = s === "cancelled";
	const preparing = isPreparing(run);
	const stoppedEarly =
		(failed || cancelled) && (run.phase === "pre" || Boolean(failedStep(run)));
	const started =
		!preparing &&
		!stoppedEarly &&
		(s === "running" ||
			s === "completed" ||
			((failed || cancelled) && ts(run.started_at) != null));
	const snapshot = snapshotPhase(run);
	if (snapshot) phases.push(snapshot);
	const scheduledAt = ts(run.scheduled_at);
	const waitingForTime =
		s === "scheduled" ||
		(s === "queued" && scheduledAt != null && scheduledAt > now);

	if (started) {
		phases.push(
			phase("start", "Started on the host", PHASE.DONE, {
				time: snapshot ? null : iso(run.started_at),
			}),
		);
	} else if (preparing) {
		phases.push(phase("start", "Start on the host", PHASE.UPCOMING));
	} else if (failedStep(run)?.kind === "health_check") {
		phases.push(
			phase("start", "Not patched", PHASE.FAILED, {
				note: stepReason(run, failedStep(run)),
			}),
		);
	} else if (failedStep(run)) {
		phases.push(phase("start", "Start on the host", PHASE.SKIPPED));
	} else if (failed) {
		phases.push(phase("start", startFailureTitle[s], PHASE.FAILED));
	} else if (cancelled) {
		phases.push(phase("start", "Cancelled before starting", PHASE.STOPPED));
	} else if (waitingForTime) {
		phases.push(
			phase("start", "Waiting to start", PHASE.CURRENT, {
				time: iso(run.scheduled_at),
			}),
		);
	} else if (s === "queued") {
		phases.push(
			phase("start", "Waiting for the host to pick it up", PHASE.CURRENT),
		);
	} else {
		phases.push(phase("start", "Start on the host", PHASE.UPCOMING));
	}

	if (s === "running" && !preparing) {
		phases.push(
			phase("install", "Installing updates", PHASE.CURRENT, {
				detail: elapsed(run, now),
			}),
		);
	} else if (s === "completed") {
		phases.push(
			phase("install", "Updates installed", PHASE.DONE, {
				time: iso(run.completed_at),
			}),
		);
	} else if (started && failed) {
		phases.push(
			phase("install", installFailureTitle[s], PHASE.FAILED, {
				time: iso(run.completed_at),
			}),
		);
	} else if (started && cancelled) {
		phases.push(
			phase("install", "Stopped", PHASE.STOPPED, {
				time: iso(run.completed_at),
			}),
		);
	} else {
		phases.push(
			phase(
				"install",
				"Install updates",
				failed || cancelled ? PHASE.SKIPPED : PHASE.UPCOMING,
			),
		);
	}

	if (s === "completed") {
		const awaiting = run.hosts?.awaiting_post_patch_report_run_id === run.id;
		if (awaiting) {
			phases.push(phase("check", "Checking the result", PHASE.CURRENT));
		} else {
			const report = ts(run.hosts?.last_update);
			const done = ts(run.completed_at);
			phases.push(
				phase("check", "Result checked", PHASE.DONE, {
					time:
						report != null && done != null && report >= done
							? run.hosts.last_update
							: null,
				}),
			);
		}
	} else {
		phases.push(
			phase(
				"check",
				"Check the result",
				failed || cancelled ? PHASE.SKIPPED : PHASE.UPCOMING,
			),
		);
	}

	phases.push(restartPhase(run, opts));
	const health = healthPhase(run);
	if (health) phases.push(health);
	return phases;
};

const previewFailureTitle = {
	failed: "Preview failed",
	timed_out: "Preview timed out",
	agent_disconnected: "Host disconnected",
};

const dryRunPhases = (run, viewer, { now }) => {
	const s = run.status;
	const phases = [askedPhase(run, viewer)];
	const failed = FAILURES.has(s);
	const cancelled = s === "cancelled";
	const ended = failed || cancelled;

	if (s === "pending_validation" || s === "queued") {
		phases.push(
			phase("preview", "Waiting for the host to answer", PHASE.CURRENT),
		);
	} else if (s === "running") {
		phases.push(
			phase("preview", "Checking what would change", PHASE.CURRENT, {
				detail: elapsed(run, now),
			}),
		);
	} else if (s === "approved" && ts(run.completed_at) == null) {
		phases.push(phase("preview", "Preview skipped", PHASE.SKIPPED));
	} else if (PREVIEW_DONE.has(s)) {
		phases.push(
			phase("preview", "Preview finished", PHASE.DONE, {
				time: iso(run.completed_at),
			}),
		);
	} else if (failed) {
		phases.push(
			phase("preview", previewFailureTitle[s], PHASE.FAILED, {
				time: iso(run.completed_at),
			}),
		);
	} else if (cancelled) {
		phases.push(phase("preview", "Preview cancelled", PHASE.STOPPED));
	} else if (s === "declined") {
		phases.push(
			ts(run.started_at) != null
				? phase("preview", "Preview finished", PHASE.DONE)
				: phase("preview", "Preview skipped", PHASE.SKIPPED),
		);
	} else {
		phases.push(phase("preview", "Preview on the host", PHASE.UPCOMING));
	}

	if (isUsedDryRun(run)) {
		phases.push(phase("handoff", USED_DRY_RUN, PHASE.DONE));
		return phases;
	}

	const approver = person(run.approved_by_username, viewer);
	if (s === "declined") {
		phases.push(declinedPhase(run, viewer));
	} else if (s === "validated" || s === "dry_run_completed") {
		phases.push(phase("approval", "Waiting for approval", PHASE.CURRENT));
	} else if (s === "approved") {
		phases.push(
			phase(
				"approval",
				approver ? `Approved by ${approver}` : "Approved",
				PHASE.DONE,
			),
		);
	} else {
		phases.push(
			phase("approval", "Approval", ended ? PHASE.SKIPPED : PHASE.UPCOMING),
		);
	}

	if (s === "approved") {
		phases.push(phase("handoff", "Patch run created", PHASE.DONE));
	} else if (s === "declined") {
		phases.push(phase("handoff", "Install updates", PHASE.SKIPPED));
	} else {
		phases.push(
			phase(
				"handoff",
				"Install updates",
				ended ? PHASE.SKIPPED : PHASE.UPCOMING,
			),
		);
	}
	return phases;
};

export const runPhases = (run, viewer, options = {}) => {
	if (!run?.status) return [];
	const opts = { now: Date.now(), ...options };
	const list = run.dry_run
		? dryRunPhases(run, viewer, opts)
		: executionPhases(run, viewer, opts);
	return list.map((p, i) => ({ ...p, step: i + 1 }));
};

export const RUN_REBOOT_LOOKUP_LIMIT = 50;

export const runRebootFor = (
	reboots,
	runId,
	limit = RUN_REBOOT_LOOKUP_LIMIT,
) => {
	if (!Array.isArray(reboots)) return undefined;
	const found = reboots.find((r) => r?.patch_run_id === runId);
	if (found) return found;
	return reboots.length >= limit ? undefined : null;
};

export const restartNeedsLookup = (run) =>
	Boolean(
		run &&
			!run.dry_run &&
			run.status === "completed" &&
			(run.reboot_policy === "always" ||
				(run.reboot_policy === "if_required" && run.reboot_required === true)),
	);

export const restartStillMoving = (run, reboot, now = Date.now()) => {
	if (!restartNeedsLookup(run)) return false;
	if (reboot) return ACTIVE_REBOOT.has(reboot.status);
	const done = lastChange(run);
	return done != null && now - done < REBOOT_QUEUE_GRACE_MS;
};

export const RESTART_VERDICT_WAIT_MS = 15 * 60 * 1000;

export const restartVerdictPending = (run, now = Date.now()) => {
	if (
		!run ||
		run.dry_run ||
		run.status !== "completed" ||
		run.reboot_policy !== "if_required" ||
		run.reboot_required != null
	) {
		return false;
	}
	const done = ts(run.completed_at);
	return done != null && now - done < RESTART_VERDICT_WAIT_MS;
};

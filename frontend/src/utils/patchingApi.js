import { normaliseMacOSScope } from "../ee/macos/macosPatching";
import api from "./api";
import { skippedItemsSummary } from "./patchRun";

const DRY_RUN_POLL_INTERVAL_MS = 2000;
const DRY_RUN_MAX_POLL_INTERVAL_MS = 10000;
const DRY_RUN_TIMEOUT_MS = 30000;
// Covers the agent's Windows Update search (15 min) and winget list (5 min) limits.
const DRY_RUN_RUNNING_CAP_MS = 25 * 60 * 1000;
const DRY_RUN_MAX_FETCH_ERRORS = 3;

export const FOUR_EYES_APPROVAL_REQUIRED = "approval_required";

export const FOUR_EYES_WAITING_LABEL = "Waiting for approval by another user";

export const awaitsSecondApprover = (response) =>
	response?.four_eyes === FOUR_EYES_APPROVAL_REQUIRED;

const offlineRunsToast = (queuedRuns, waiting) => {
	const offline = queuedRuns.filter((r) => r.agentOffline).length;
	const startNow = queuedRuns.filter(
		(r) => !r.agentOffline && r.immediate,
	).length;
	const scheduled = queuedRuns.length - offline - startNow;
	let message;
	if (queuedRuns.length === 1) {
		message =
			queuedRuns[0].immediate === false
				? "Patch queued and scheduled by policy. The host is offline, so the run starts once its scheduled time has passed and the host has reconnected."
				: "Patch queued. The host is offline, so the run starts when it reconnects.";
	} else {
		const parts = [];
		if (startNow > 0) parts.push(`${startNow} starting now`);
		if (scheduled > 0) parts.push(`${scheduled} scheduled by policy`);
		parts.push(
			`${offline} waiting for ${offline === 1 ? "its host" : "their hosts"} to reconnect`,
		);
		message = `Patch queued on ${queuedRuns.length} hosts: ${parts.join(", ")}.`;
	}
	if (waiting > 0) {
		message += ` ${waiting} ${waiting === 1 ? "run is" : "runs are"} ${FOUR_EYES_WAITING_LABEL.toLowerCase()}.`;
	}
	return { type: "warning", message };
};

const selfApprovedNote = (runs) => {
	const n = runs.filter((r) => r.selfApproved).length;
	if (n === 0) return "";
	return n === 1
		? " No one else can approve this run, so it was approved in your name."
		: ` No one else can approve these ${n} runs, so they were approved in your name.`;
};

export const patchRunsToast = (runs = []) => {
	const t = patchRunsToastBase(runs);
	return { ...t, message: `${t.message}${selfApprovedNote(runs)}` };
};

const patchRunsToastBase = (runs = []) => {
	const waiting = runs.filter((r) => r.awaitingApproval).length;
	const queued = runs.length - waiting;
	const queuedRuns = runs.filter((r) => !r.awaitingApproval);
	if (queuedRuns.some((r) => r.agentOffline)) {
		return offlineRunsToast(queuedRuns, waiting);
	}
	if (waiting === 0) {
		return {
			type: "success",
			message:
				runs.length > 0
					? `Patch queued${runs.length > 1 ? ` on ${runs.length} hosts` : ""}. View progress in Patching.`
					: "Patch queued",
		};
	}
	if (queued === 0) {
		return {
			type: "info",
			message: `${FOUR_EYES_WAITING_LABEL}: ${waiting === 1 ? "this host's policy needs" : `the policies of ${waiting} hosts need`} a second person to approve the run.`,
		};
	}
	return {
		type: "info",
		message: `Patch queued on ${queued} ${queued === 1 ? "host" : "hosts"}. ${waiting} ${waiting === 1 ? "run is" : "runs are"} ${FOUR_EYES_WAITING_LABEL.toLowerCase()}.`,
	};
};

export const STILL_RUNNING_MESSAGE =
	"Validation is still running on the host. Check Runs & History for the result.";

/**
 * Build the absolute WebSocket URL for the live patch-run output stream.
 * The browser auto-attaches the auth cookie on same-origin upgrades, so no
 * ticket is required — the backend uses the shared JWT middleware.
 */
export function buildRunStreamURL(runId) {
	const protocol = window.location.protocol === "https:" ? "wss:" : "ws:";
	const host = window.location.host;
	return `${protocol}//${host}/api/v1/patching/runs/${encodeURIComponent(
		runId,
	)}/stream`;
}

const DRY_RUN_FAILED_STATUSES = ["failed", "cancelled", "timed_out"];
// The server lets a reconnecting agent move agent_disconnected back to running.
const DRY_RUN_ACTIVE_STATUSES = ["running", "agent_disconnected"];

const sleep = (ms, signal, wake) =>
	new Promise((resolve) => {
		const timer = setTimeout(done, ms);
		function done() {
			clearTimeout(timer);
			signal?.removeEventListener("abort", done);
			wake?.removeEventListener("wake", done);
			resolve();
		}
		signal?.addEventListener("abort", done);
		wake?.addEventListener("wake", done);
	});

/**
 * Poll a patch run until it reaches a terminal state or timeout.
 * The 30s offline timeout only applies until the server has dispatched the run
 * to the agent: a Windows Update search can take minutes.
 * onStatus receives each raw run status, and the run, while it is still in progress.
 * A "wake" event on the wake EventTarget ends the current wait early, or skips
 * the next one when it arrives during a request.
 * Returns { status, packages_affected, error }, or null once signal aborts.
 */
export async function pollDryRunUntilDone(
	runId,
	{ signal, onStatus, wake } = {},
) {
	const start = Date.now();
	let interval = DRY_RUN_POLL_INTERVAL_MS;
	let fetchErrors = 0;
	let woken = false;
	wake?.addEventListener("wake", () => {
		woken = true;
	});
	for (;;) {
		if (signal?.aborted) return null;
		let run;
		try {
			run = await api.get(`/patching/runs/${runId}`).then((r) => r.data);
			fetchErrors = 0;
		} catch (err) {
			if (signal?.aborted) return null;
			fetchErrors += 1;
			if (fetchErrors >= DRY_RUN_MAX_FETCH_ERRORS) throw err;
			await sleep(DRY_RUN_POLL_INTERVAL_MS * 2 ** fetchErrors, signal);
			continue;
		}
		if (signal?.aborted) return null;
		const status = run?.status;
		if (
			status === "validated" ||
			status === "completed" ||
			status === "dry_run_completed"
		) {
			return {
				status: "validated",
				packages_affected: run.packages_affected || [],
				packages_removed: run.packages_removed || [],
				packages_removed_truncated: run.packages_removed_truncated === true,
				shell_output: run.shell_output || "",
				skip_note: skippedItemsSummary(run),
				error: null,
			};
		}
		if (status === "declined") {
			const by = run.declined_by_username
				? `Declined by ${run.declined_by_username}`
				: "Declined";
			return {
				status: "failed",
				declined: true,
				packages_affected: [],
				shell_output: run.shell_output || "",
				error: run.decline_reason ? `${by}: ${run.decline_reason}` : by,
			};
		}
		if (DRY_RUN_FAILED_STATUSES.includes(status)) {
			return {
				status: "failed",
				packages_affected: [],
				shell_output: run.shell_output || "",
				error:
					run.error_message ||
					(status === "cancelled"
						? "The dry run was cancelled"
						: "Dry run failed"),
			};
		}
		const active = DRY_RUN_ACTIVE_STATUSES.includes(status);
		const elapsed = Date.now() - start;
		if (active && elapsed >= DRY_RUN_RUNNING_CAP_MS) {
			if (status === "agent_disconnected") {
				return {
					status: "failed",
					packages_affected: [],
					shell_output: run.shell_output || "",
					error: run.error_message || "Agent disconnected during validation",
				};
			}
			return {
				status: "still_running",
				packages_affected: [],
				shell_output: run.shell_output || "",
				error: STILL_RUNNING_MESSAGE,
			};
		}
		if (!active && elapsed >= DRY_RUN_TIMEOUT_MS) {
			return {
				status: "timeout",
				packages_affected: [],
				shell_output: "",
				error: "Validation skipped (host offline)",
			};
		}
		onStatus?.(status, run);
		if (active) {
			interval = Math.min(
				interval + DRY_RUN_POLL_INTERVAL_MS,
				DRY_RUN_MAX_POLL_INTERVAL_MS,
			);
		}
		if (!woken) await sleep(interval, signal, wake);
		woken = false;
	}
}

const rebootPolicyBody = (rebootPolicy) =>
	rebootPolicy && rebootPolicy !== "never"
		? { reboot_policy: rebootPolicy }
		: {};

export function buildTriggerBody(
	patch_type,
	package_name = null,
	package_names = null,
	opts = {},
) {
	return {
		patch_type,
		...(package_name ? { package_name } : {}),
		...(Array.isArray(package_names) && package_names.length > 0
			? { package_names }
			: {}),
		...(opts.dry_run ? { dry_run: true } : {}),
		...(opts.pending_approval ? { pending_approval: true } : {}),
		...(opts.schedule_override
			? { schedule_override: opts.schedule_override }
			: {}),
		...(opts.windows_scope
			? {
					windows_scope: {
						updates: !!opts.windows_scope.updates,
						apps: !!opts.windows_scope.apps,
					},
				}
			: {}),
		...(opts.macos_scope
			? { macos_scope: normaliseMacOSScope(opts.macos_scope) }
			: {}),
		...rebootPolicyBody(opts.reboot_policy),
	};
}

export const patchingAPI = {
	getDashboard: () => api.get("/patching/dashboard").then((res) => res.data),
	getRuns: (params = {}) =>
		api.get("/patching/runs", { params }).then((res) => res.data),
	getActiveRuns: () => api.get("/patching/runs/active").then((res) => res.data),
	getRunsNeedingYou: () =>
		api.get("/patching/runs/needs-you").then((res) => res.data),
	getRunById: (id) => api.get(`/patching/runs/${id}`).then((res) => res.data),
	trigger: (
		host_id,
		patch_type,
		package_name = null,
		package_names = null,
		opts = {},
	) =>
		api
			.post("/patching/trigger", {
				host_id,
				...buildTriggerBody(patch_type, package_name, package_names, opts),
			})
			.then((res) => res.data),
	triggerBulk: (host_ids, patch_type, package_names = null, opts = {}) =>
		api
			.post("/patching/trigger/bulk", {
				host_ids,
				...buildTriggerBody(patch_type, null, package_names, opts),
				...(opts.max_concurrent ? { max_concurrent: opts.max_concurrent } : {}),
				...(opts.stagger_seconds
					? { stagger_seconds: opts.stagger_seconds }
					: {}),
				...(opts.batch_id ? { batch_id: opts.batch_id } : {}),
			})
			.then((res) => ({
				batch_id: res.data?.batch_id,
				batch: res.data?.batch || null,
				created: res.data?.created || [],
				skipped: res.data?.skipped || [],
			})),
	approveRun: (id, opts = {}) =>
		api
			.post(`/patching/runs/${id}/approve`, {
				...(opts.schedule_override
					? { schedule_override: opts.schedule_override }
					: {}),
				...(opts.reboot_policy ? { reboot_policy: opts.reboot_policy } : {}),
			})
			.then((res) => res.data),
	retryValidation: (id) =>
		api.post(`/patching/runs/${id}/retry-validation`).then((res) => res.data),
	stopRun: (id) =>
		api.post(`/patching/runs/${id}/stop`).then((res) => res.data),
	retryRun: (id, opts) =>
		(opts?.schedule_override
			? api.post(`/patching/runs/${id}/retry`, {
					schedule_override: opts.schedule_override,
				})
			: api.post(`/patching/runs/${id}/retry`)
		).then((res) => res.data),
	declineRun: (id, reason) =>
		api
			.post(`/patching/runs/${id}/decline`, { reason })
			.then((res) => res.data),
	getPreflight: (host_id) =>
		api
			.get("/patching/preflight", { params: { host_id } })
			.then((res) => res.data),
	deleteRun: (id) => api.delete(`/patching/runs/${id}`),
	getPreviewRun: (host_id, run_id) =>
		api
			.get("/patching/preview-run", {
				params: run_id ? { host_id, run_id } : { host_id },
			})
			.then((res) => res.data),

	// Policies
	getPolicies: () => api.get("/patching/policies").then((res) => res.data),
	getPolicyById: (id) =>
		api.get(`/patching/policies/${id}`).then((res) => res.data),
	createPolicy: (data) =>
		api.post("/patching/policies", data).then((res) => res.data),
	updatePolicy: (id, data) =>
		api.put(`/patching/policies/${id}`, data).then((res) => res.data),
	deletePolicy: (id) => api.delete(`/patching/policies/${id}`),
	getPolicyAssignments: (id) =>
		api.get(`/patching/policies/${id}/assignments`).then((res) => res.data),
	addPolicyAssignment: (id, target_type, target_id) =>
		api
			.post(`/patching/policies/${id}/assignments`, {
				target_type,
				target_id,
			})
			.then((res) => res.data),
	removePolicyAssignment: (id, assignmentId) =>
		api.delete(`/patching/policies/${id}/assignments/${assignmentId}`),
	addPolicyExclusion: (id, host_id) =>
		api
			.post(`/patching/policies/${id}/exclusions`, { host_id })
			.then((res) => res.data),
	removePolicyExclusion: (id, hostId) =>
		api.delete(`/patching/policies/${id}/exclusions/${hostId}`),
};

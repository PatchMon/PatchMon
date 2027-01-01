import { isGuestStuck, stepCode } from "./hypervisorText";
import { isProxmox } from "./proxmox";
import {
	failedStep,
	isPreparing,
	isUsedDryRun,
	patchedWithoutSnapshot,
	roughSpan,
	USED_DRY_RUN,
} from "./runPhases";

const ts = (value) => {
	const t = Date.parse(value || "");
	return Number.isFinite(t) ? t : null;
};

const plural = (n, one, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;

export const runHostName = (run) =>
	run?.hosts?.friendly_name || run?.hosts?.hostname || run?.host_id || "";

const viewerName = (viewer) =>
	typeof viewer === "string" ? viewer : viewer?.username || null;

const isViewer = (username, viewer) => {
	const me = viewerName(viewer);
	return Boolean(
		me && username && me.toLowerCase() === String(username).toLowerCase(),
	);
};

const requestedNames = (run) => {
	if (Array.isArray(run?.package_names) && run.package_names.length > 0) {
		return run.package_names;
	}
	return run?.package_name ? [run.package_name] : [];
};

const itemCounts = (run) => {
	const items = Array.isArray(run?.items) ? run.items : [];
	if (items.length === 0) return null;
	const by = (...statuses) =>
		items.filter((i) => statuses.includes(i?.status)).length;
	return {
		total: items.length,
		installed: by(
			"installed",
			"installed_pending_reboot",
			"installed_with_errors",
			"confirmed",
		),
		failed: by("failed", "aborted"),
		skipped: by("skipped", "not_applicable", "already_installed"),
	};
};

export const installedCount = (run) => {
	const items = itemCounts(run);
	if (items) return items.installed;
	if (run?.packages_affected_count > 0) return run.packages_affected_count;
	if (Array.isArray(run?.packages_affected))
		return run.packages_affected.length;
	return null;
};

export const FAILURE_CAUSES = {
	dpkg_interrupted: {
		title: "An earlier package install on the host was interrupted",
		nextStep:
			"Run sudo dpkg --configure -a on the host to finish it, then retry.",
	},
	package_manager_locked: {
		title: "Another update was already running on the host",
		nextStep:
			"Wait for it to finish, then retry. If nothing is running, look for a stuck package manager process.",
	},
	network_unreachable: {
		title: "The host could not reach its package repositories",
		nextStep: "Check the host's network, DNS and proxy settings, then retry.",
	},
	disk_full: {
		title: "The host ran out of disk space",
		nextStep:
			"Free some space on the host, for example by clearing the package cache, then retry.",
	},
	held_packages: {
		title: "Some packages are held back or conflict with each other",
		nextStep:
			"Review the held or conflicting packages on the host, then retry.",
	},
	repo_auth: {
		title: "A package repository could not be verified",
		nextStep:
			"Check the repository's signing key or credentials on the host, then retry.",
	},
	package_not_found: {
		title:
			"A package was not found in the host's repositories, or there is no update for it",
		nextStep:
			"Click Fetch report on the host's page to refresh its package list, and check that its repositories are enabled and offer the package. Then try again.",
	},
	install_script_failed: {
		title: "A package's install script failed",
		nextStep:
			"Read that package's error in the log, fix it on the host, then retry.",
	},
	agent_disconnected: {
		title: "The agent disconnected during the run",
		nextStep:
			"Check that the host is up and the agent is running. The result is not known until the host reports again.",
	},
	interrupted: {
		title: "The agent or the host stopped during the run",
		nextStep: "Check the packages on the host, then retry.",
	},
	timed_out: {
		title: "The host stopped reporting and the run timed out",
		nextStep: "Check that the host is reachable, then retry.",
	},
	window_closed: {
		title: "The maintenance window closed before the run started",
		nextStep: "Start a new run when the next window opens.",
	},
	cancelled: {
		title: "The run was stopped",
		nextStep: "Retry when you are ready.",
	},
	no_snapshot: {
		title: "No snapshot could be taken first, so nothing was installed",
		nextStep: "Open the run to see why.",
	},
	went_offline: {
		title: "The host went offline before patching could start",
		nextStep: "Check that it is running and its agent is connected.",
	},
	unknown: {
		title: "The host gave no reason PatchMon recognises",
		nextStep: "The log below has the details.",
	},
};

const SCRIPT_PACKAGE_PATTERNS = [
	/error processing package\s+['"]?([a-z0-9][\w.+:-]*)/i,
	/installed\s+([a-z0-9][\w.+:-]*)\s+package\s+(?:pre|post)-/i,
	/([a-z0-9][\w.+:-]*)\s+(?:pre|post)-(?:installation|removal)\s+script/i,
	/scriptlet failed.*?\(([a-z0-9][\w.+:-]*)\)/i,
];

const scriptPackage = (line) => {
	for (const re of SCRIPT_PACKAGE_PATTERNS) {
		const m = line.match(re);
		if (m && !/^(package|installed|subprocess)$/i.test(m[1])) return m[1];
	}
	return null;
};

const MISSING_PACKAGE_PATTERNS = [
	/no match for argument: (\S+)/i,
	/no package (\S+) available/i,
	/unable to locate package (\S+)/i,
	/package '([^']+)' has no installation candidate/i,
	/version '[^']+' for '([^']+)' was not found/i,
	/no provider of '([^']+)' found/i,
	/package '([^']+)' not found/i,
	/(\S+) \(no such package\)/i,
	/target not found: (\S+)/i,
	/no packages available to \S+ matching '([^']+)'/i,
	/PATCHMON: skipped (.+): not found in the current inventory/i,
	/no available formula with the name "([^"]+)"/i,
	/cask '([^']+)' is unavailable: no cask with this name exists/i,
];

const missingPackages = (run, evidence) => {
	const several = evidence?.match(/unable to find a match: (.+)/i);
	if (several) return several[1].trim().split(/\s+/);
	for (const re of MISSING_PACKAGE_PATTERNS) {
		const m = evidence?.match(re);
		if (m) return [m[1]];
	}
	const requested = requestedNames(run);
	return requested.length === 1 ? requested : [];
};

export const failureExplanation = (run) => {
	const cause = run?.failure?.cause;
	if (!cause || failedStep(run)) return null;
	const entry = FAILURE_CAUSES[cause] || FAILURE_CAUSES.unknown;
	const evidence = run.failure.evidence
		? String(run.failure.evidence).trim()
		: null;
	let title = entry.title;
	if (cause === "install_script_failed" && evidence) {
		const pkg = scriptPackage(evidence);
		if (pkg) title = `The install script for ${pkg} failed`;
	}
	if (cause === "package_not_found") {
		const names = missingPackages(run, evidence);
		if (names.length === 1) {
			title = `Package ${names[0]} was not found in the host's repositories, or there is no update for it`;
		} else if (names.length > 1) {
			title = `Packages ${names.join(", ")} were not found in the host's repositories, or there are no updates for them`;
		}
	}
	return { cause, title, nextStep: entry.nextStep, evidence };
};

const restartSentence = (policy) => {
	switch (policy) {
		case "always":
			return "The host reboots afterwards.";
		case "if_required":
			return "The host reboots afterwards if the updates need it.";
		default:
			return "The host is not rebooted afterwards.";
	}
};

export const RETRYABLE_STATUSES = new Set([
	"failed",
	"timed_out",
	"agent_disconnected",
	"cancelled",
]);

export const canRetryRun = (run) =>
	Boolean(run) &&
	!run.dry_run &&
	!run.stopping &&
	!run.retried_as_run_id &&
	run.policy_snapshot?.source !== "policy" &&
	RETRYABLE_STATUSES.has(run.status);

const completedOutcome = (run, host) => {
	const items = itemCounts(run);
	const awaiting =
		Boolean(run.id) && run.hosts?.awaiting_post_patch_report_run_id === run.id;
	const restartLine =
		run.reboot_required === true
			? `${host} needs a reboot to finish.`
			: awaiting
				? "Waiting for the host to send its new package list."
				: null;
	if (items && (items.failed > 0 || items.skipped > 0)) {
		const parts = [];
		if (items.failed > 0) parts.push(`${items.failed} failed`);
		if (items.skipped > 0)
			parts.push(
				`${items.skipped} ${items.skipped === 1 ? "was" : "were"} skipped`,
			);
		return {
			tone: items.failed > 0 ? "warning" : "success",
			headline: `${items.installed} of ${plural(items.total, "update")} installed on ${host}.`,
			detail: [`${parts.join(" and ")}.`, restartLine]
				.filter(Boolean)
				.join(" "),
		};
	}
	const n = installedCount(run);
	if (n === 0) {
		return {
			tone: "info",
			headline: `Patch finished on ${host}. Nothing is recorded as changed.`,
			detail:
				restartLine ||
				"The host may already have been up to date. The log has the package manager's own summary.",
		};
	}
	if (n == null) {
		return {
			tone: "success",
			headline: `Updates installed on ${host}.`,
			detail:
				restartLine ||
				"The log has the package manager's summary of what changed.",
		};
	}
	return {
		tone: "success",
		headline: `${plural(n, "update")} installed on ${host}.`,
		detail: restartLine,
	};
};

const causeSentence = (failure) => {
	if (!failure) return null;
	return failure.cause === "unknown"
		? `${failure.title}.`
		: `Likely cause: ${lowerFirst(failure.title)}.`;
};

const NOTHING_INSTALLED = "Nothing was installed.";

const previewOutcome = (run, host, failure) => {
	switch (run.status) {
		case "failed":
			return {
				tone: "danger",
				headline: `The preview for ${host} failed. ${NOTHING_INSTALLED}`,
				detail: causeSentence(failure),
			};
		case "timed_out":
			return {
				tone: "danger",
				headline: `The preview for ${host} timed out. ${NOTHING_INSTALLED}`,
				detail: failure?.cause === "timed_out" ? null : causeSentence(failure),
			};
		case "agent_disconnected":
			return {
				tone: "danger",
				headline: `${host} went offline during the preview. ${NOTHING_INSTALLED}`,
				detail: "Try again once the host is back.",
			};
		case "cancelled":
			return {
				tone: "neutral",
				headline: `The preview for ${host} was stopped. ${NOTHING_INSTALLED}`,
				detail: null,
			};
		default:
			return null;
	}
};

const notPatchedDetail = (code) => {
	if (code === "task_hanging") {
		return "A snapshot task on its hypervisor does not end, so nothing was installed. Someone has to look at it there.";
	}
	if (code === "guest_frozen") {
		return "Its file systems may still be frozen after a snapshot, so nothing was installed. Someone has to check the guest.";
	}
	if (isGuestStuck(code)) {
		return "An interrupted snapshot left its guest locked or paused, so nothing was installed. Someone has to recover the guest.";
	}
	return code === "guest_offline"
		? "It went offline before patching could start, so nothing was installed."
		: "PatchMon could not take a snapshot first, so nothing was installed.";
};

export const runOutcome = (run, viewer, now = Date.now()) => {
	if (!run?.status) return null;
	const host = runHostName(run);
	const started = ts(run.started_at) != null && run.phase !== "pre";
	const failure = failureExplanation(run);
	if (run.stopping) {
		return {
			tone: "neutral",
			headline: `The patch on ${host} is stopping.`,
			detail:
				"Once packages are being changed, the package manager runs to its end. PatchMon does not reboot the host before that. The output says what it waits for.",
		};
	}
	const preview = run.dry_run ? previewOutcome(run, host, failure) : null;
	if (preview) return preview;
	switch (run.status) {
		case "completed": {
			const outcome = completedOutcome(run, host);
			if (!patchedWithoutSnapshot(run)) return outcome;
			return {
				...outcome,
				tone: outcome.tone === "danger" ? "danger" : "warning",
				detail: ["Patched without a snapshot.", outcome.detail]
					.filter(Boolean)
					.join(" "),
			};
		}
		case "failed":
			if (failedStep(run)) {
				return {
					tone: "danger",
					headline: `${host} was not patched.`,
					detail: notPatchedDetail(stepCode(run, failedStep(run))),
				};
			}
			return {
				tone: "danger",
				headline: started
					? `Patching ${host} failed.`
					: `The patch on ${host} did not start.`,
				detail: causeSentence(failure),
			};
		case "timed_out":
			if (
				failure?.cause === "window_closed" ||
				failedStep(run)?.code === "window_closed"
			) {
				return {
					tone: "danger",
					headline: `The patch on ${host} did not start before its window closed.`,
					detail: "Nothing was installed.",
				};
			}
			return {
				tone: "danger",
				headline: started
					? `The patch on ${host} stopped reporting and timed out.`
					: `The patch on ${host} did not start in time.`,
				detail: started
					? "Some updates may have been installed. Check the host before retrying."
					: "Nothing was installed.",
			};
		case "agent_disconnected":
			return {
				tone: "danger",
				headline: `${host} went offline during the patch.`,
				detail:
					"The result is not known. Check the host, then retry once it is back.",
			};
		case "cancelled":
			return {
				tone: "neutral",
				headline: started
					? `The patch on ${host} was stopped.`
					: `The patch on ${host} was cancelled before it started.`,
				detail: started
					? "Updates installed before it stopped stay installed."
					: null,
			};
		case "declined": {
			const by = run.declined_by_username
				? isViewer(run.declined_by_username, viewer)
					? "You"
					: run.declined_by_username
				: "Someone";
			return {
				tone: "neutral",
				headline: `${by} declined patching ${host}.`,
				detail: run.decline_reason ? `Reason: ${run.decline_reason}` : null,
			};
		}
		case "running":
			if (isPreparing(run)) {
				return {
					tone: "info",
					headline: `Getting ready to patch ${host}.`,
					detail:
						"PatchMon takes a snapshot first. Nothing has been installed yet.",
				};
			}
			return {
				tone: "info",
				headline: run.dry_run
					? `Checking what would change on ${host}.`
					: `Installing updates on ${host}.`,
				detail: started
					? `${roughSpan(now - ts(run.started_at))} so far.`
					: null,
			};
		case "queued":
			return {
				tone: "info",
				headline: `Waiting for ${host} to pick up the patch.`,
				detail: null,
			};
		case "scheduled":
			return {
				tone: "info",
				headline: `The patch on ${host} is scheduled.`,
				detail: null,
			};
		case "pending_validation":
			return {
				tone: "warning",
				headline: `Checking what would change on ${host}.`,
				detail: "The host has not answered yet. It may be offline.",
			};
		case "pending_approval":
			return {
				tone: "warning",
				headline: `Waiting for approval to patch ${host}.`,
				detail: null,
			};
		case "validated":
		case "dry_run_completed":
			return {
				tone: "warning",
				headline: `Check finished on ${host}. Waiting for approval.`,
				detail: null,
			};
		case "approved":
			if (isUsedDryRun(run)) {
				return {
					tone: "success",
					headline: `${USED_DRY_RUN} on ${host}.`,
					detail: null,
				};
			}
			return {
				tone: "success",
				headline: `Approved. The patch on ${host} runs as its own run.`,
				detail: null,
			};
		default:
			return null;
	}
};

const lowerFirst = (s) => (s ? s.charAt(0).toLowerCase() + s.slice(1) : s);

export const QUIET_WARNING_MS = 5 * 60 * 1000;
export const QUIET_OUTPUT_MS = 2 * 60 * 1000;

export const runQuietness = (run, { lastOutputAt, now = Date.now() } = {}) => {
	if (run?.status !== "running" || isPreparing(run)) return null;
	const contact = ts(run.last_activity_at || run.updated_at);
	const output = lastOutputAt ?? null;
	const lastHeard = Math.max(contact ?? 0, output ?? 0) || null;
	if (lastHeard == null) return null;
	const silent = now - lastHeard;
	if (silent >= QUIET_WARNING_MS) {
		return {
			tone: "warning",
			text: `Nothing from the host for ${roughSpan(silent)}. It may be busy, or the agent may have stopped.`,
		};
	}
	if (output != null && now - output >= QUIET_OUTPUT_MS) {
		return {
			tone: "info",
			text: `No new output for ${roughSpan(now - output)}. The agent checked in ${roughSpan(silent)} ago, so the run is still going.`,
		};
	}
	if (silent < 15 * 1000) {
		return { tone: "info", text: "Output from the host is arriving now." };
	}
	return {
		tone: "info",
		text: `The host was last heard from ${roughSpan(silent)} ago.`,
	};
};

export const APPROVAL_BLOCK_REASONS = {
	approver_is_requester:
		"You asked for this run, and this host's policy needs a second person to approve it. Ask another administrator to approve it.",
	no_permission: "Your role cannot approve patch runs.",
	window_closed:
		"The maintenance window for this run has closed, so it can no longer be approved.",
	unknown:
		"PatchMon could not check this host's approval policy just now. Try again in a moment.",
};

export const approvalBlockReason = (approval) => {
	if (approval?.can_approve !== false) return null;
	return (
		APPROVAL_BLOCK_REASONS[approval.reason] || "You cannot approve this run."
	);
};

const relativeAgo = (value, now) => {
	const t = ts(value);
	if (t == null) return null;
	const ms = now - t;
	if (ms < 60 * 1000) return "just now";
	return `${roughSpan(ms)} ago`;
};

export const startedByCredential = (run) =>
	`Started by API credential ${run.api_credential_name}${run.triggered_by_username ? ` of ${run.triggered_by_username}` : ""}`;

export const approvalReview = (run, viewer, now = Date.now()) => {
	if (!run) return [];
	const host = runHostName(run);
	const lines = [];
	const who = run.triggered_by_username
		? isViewer(run.triggered_by_username, viewer)
			? "You"
			: run.triggered_by_username
		: "The schedule";
	const ago = relativeAgo(run.created_at, now);
	lines.push(`${who} asked to patch ${host}${ago ? ` ${ago}` : ""}.`);
	if (run.api_credential_name) lines.push(`${startedByCredential(run)}.`);
	const names = requestedNames(run);
	const checked =
		run.status === "validated" || run.status === "dry_run_completed";
	if (run.patch_type === "patch_all") {
		lines.push("All pending updates will be installed.");
	} else if (names.length > 0) {
		lines.push(`${plural(names.length, "package")} will be installed.`);
	}
	if (checked) {
		const requested = new Set(names.map((n) => String(n).toLowerCase()));
		const extra = (run.packages_affected || []).filter(
			(p) => p && !requested.has(String(p).toLowerCase()),
		);
		lines.push(
			extra.length > 0 && run.patch_type !== "patch_all"
				? `Checked first: it will also install ${plural(extra.length, "other package")}.`
				: "Checked first: the host confirmed what would change.",
		);
	} else {
		lines.push(
			"Not checked first. The list is what the host has pending now, so it can change before the patch starts.",
		);
	}
	if (run.packages_removed?.length > 0) {
		lines.push(
			run.packages_removed_truncated
				? `It will remove more than ${plural(run.packages_removed.length, "package")}. See the shell output.`
				: `It will remove ${plural(run.packages_removed.length, "package")}: ${run.packages_removed.join(", ")}.`,
		);
	} else if (run.packages_removed_truncated) {
		lines.push("Some removals could not be listed. See the shell output.");
	} else if (
		!checked &&
		run.patch_type === "patch_all" &&
		isProxmox(run.hosts?.os_type)
	) {
		lines.push(
			"This is a Proxmox host, so the full upgrade can also remove packages. Which ones is not known until the run starts.",
		);
	}
	const delay = run.policy_snapshot?.patch_delay_type;
	lines.push(
		delay && delay !== "immediate"
			? "After approval it starts at the time the host's policy sets for manual patch runs."
			: "Starts as soon as it is approved.",
	);
	lines.push(restartSentence(run.reboot_policy));
	return lines;
};

const STATUS_WORDS = {
	completed: "Completed",
	failed: "Failed",
	timed_out: "Timed out",
	agent_disconnected: "Agent disconnected",
	cancelled: "Cancelled",
	declined: "Declined",
	running: "Running",
	queued: "Queued",
	scheduled: "Scheduled",
	pending_validation: "Pending validation",
	pending_approval: "Pending approval",
	validated: "Validated",
	approved: "Approved",
};

const RESTART_WORDS = {
	never: "Never",
	if_required: "Only if the updates need it",
	always: "Always",
};

export const runSummaryText = (run, viewer, { url, now = Date.now() } = {}) => {
	if (!run) return "";
	const outcome = runOutcome(run, viewer, now);
	const failure = failureExplanation(run);
	const names = requestedNames(run);
	const what =
		run.patch_type === "patch_all"
			? "All pending updates"
			: names.length > 0
				? `${plural(names.length, "package")}: ${names.join(", ")}`
				: "Selected packages";
	const rows = [
		["Host", runHostName(run)],
		[
			"Status",
			isUsedDryRun(run) ? USED_DRY_RUN : STATUS_WORDS[run.status] || run.status,
		],
		["What", what],
		["Asked for by", run.triggered_by_username],
		["Approved by", run.approved_by_username],
		["Declined by", run.declined_by_username],
		["Started", run.started_at],
		["Finished", run.completed_at],
		["Reboot", RESTART_WORDS[run.reboot_policy || "never"]],
		["Likely cause", failure?.title],
		["Next step", failure?.nextStep],
		["Run", url],
	].filter(([, v]) => v != null && v !== "");
	return [
		outcome?.headline,
		outcome?.detail,
		"",
		...rows.map(([k, v]) => `${k}: ${v}`),
	]
		.filter((line, i) => line != null && (line !== "" || i > 0))
		.join("\n")
		.trim();
};

export const RUN_GROUPS = [
	{ id: "approval", label: "Awaiting approval" },
	{ id: "failed", label: "Failed" },
	{ id: "running", label: "In progress" },
	{ id: "scheduled", label: "Scheduled" },
	{ id: "done", label: "Done" },
];

export const groupStatusValue = (group) => `group:${group.id}`;

export const groupForStatusValue = (value) =>
	RUN_GROUPS.find((g) => groupStatusValue(g) === value) || null;

export const groupCount = (group, counts) => Number(counts?.[group.id]) || 0;

export const runListSentence = (run, now = Date.now()) => {
	const failure = failureExplanation(run);
	switch (run?.status) {
		case "pending_approval":
		case "validated":
		case "pending_validation":
			if (run.approval?.can_approve === false) {
				return run.approval.reason === "approver_is_requester"
					? "Waiting for another person to approve."
					: approvalBlockReason(run.approval);
			}
			if (run.approval?.can_approve === true) return "Needs your approval.";
			return "Waiting for approval.";
		case "failed":
		case "timed_out":
		case "agent_disconnected":
			return (
				[
					run.dry_run ? `Preview only. ${NOTHING_INSTALLED}` : null,
					causeSentence(failure),
				]
					.filter(Boolean)
					.join(" ") || null
			);
		case "running": {
			if (isPreparing(run)) return "Taking a snapshot first.";
			const start = ts(run.started_at);
			return start == null
				? "Installing updates."
				: `Installing updates, ${roughSpan(now - start)} so far.`;
		}
		case "declined":
			return run.decline_reason
				? `Declined: ${run.decline_reason}`
				: "Declined.";
		default:
			return null;
	}
};

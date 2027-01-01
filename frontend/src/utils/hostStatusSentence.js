import {
	deriveReportingState,
	hasNeverReported,
	hasRejectedReport,
	isReadOnlyHost,
} from "./hostStatus";
import { onlyLeftOut, patchAllHint } from "./patchAllLeftOut";
import { latestRebootNotice } from "./rebootApi";

const plural = (n, word) => `${n} ${word}${n === 1 ? "" : "s"}`;

export const formatOfflineDuration = (seconds) => {
	if (seconds < 60) return "less than a minute";
	if (seconds < 3600) return plural(Math.floor(seconds / 60), "minute");
	if (seconds < 86400) return plural(Math.floor(seconds / 3600), "hour");
	return plural(Math.floor(seconds / 86400), "day");
};

const joinFacts = (facts) => {
	if (facts.length <= 1) return facts.join("");
	return `${facts.slice(0, -1).join(", ")} and ${facts[facts.length - 1]}`;
};

export const hostDownSeconds = (host, globalSeconds) =>
	host?.host_down_threshold_seconds ?? globalSeconds;

export const connectionState = (wsStatus, thresholdSeconds = 30) => {
	if (!wsStatus) return "unknown";
	if (wsStatus.connected) return "online";
	const seconds = wsStatus.disconnected_seconds_ago;
	if (typeof seconds === "number" && seconds <= thresholdSeconds) {
		return "reconnecting";
	}
	return "offline";
};

const updatesPhrase = (security, total, past, when) => {
	if (!past) {
		if (security > 0) {
			const waiting = `${plural(security, "security update")} ${security === 1 ? "is" : "are"} waiting`;
			return total > security ? `${waiting} (${total} in total)` : waiting;
		}
		if (total > 0) {
			return `${plural(total, "non-security update")} ${total === 1 ? "is" : "are"} waiting`;
		}
		return null;
	}
	if (security > 0) {
		const waiting = `${when} ${plural(security, "security update")} ${security === 1 ? "was" : "were"} waiting`;
		return total > security ? `${waiting} (${total} in total)` : waiting;
	}
	if (total > 0) {
		return `${when} ${plural(total, "non-security update")} ${total === 1 ? "was" : "were"} waiting`;
	}
	return `it was up to date ${when}`;
};

const FAILED_REBOOT_FACT = {
	failed: "the last reboot failed",
	refused: "the agent refused the last reboot",
	timed_out: "the last reboot timed out",
};

export const hostStatusSentence = ({
	host,
	wsStatus,
	hostDownThresholdSeconds = 30,
	updateIntervalMinutes = 60,
	latestReboot,
	patchRunActive = false,
	now = Date.now(),
}) => {
	if (!host) return "";
	const name = host.friendly_name || host.hostname || "This host";

	if (isReadOnlyHost(host)) {
		return `${name} is read-only because your plan's host limit is exceeded; its data is from its last accepted report.`;
	}

	if (hasNeverReported(host)) {
		return `${name} is waiting for its first report; the agent has not sent any data yet.`;
	}

	const connection = connectionState(
		wsStatus,
		hostDownSeconds(host, hostDownThresholdSeconds),
	);
	const reporting = deriveReportingState(
		host,
		connection !== "offline",
		updateIntervalMinutes,
		now,
	);
	const rebootNotice = latestRebootNotice(latestReboot, now);
	const rebootSent = latestReboot?.status === "sent";
	const rebooting = rebootSent || latestReboot?.status === "rebooting";
	const rejected = hasRejectedReport(host);
	const awaitingReport = Boolean(host.awaiting_post_patch_report_run_id);

	let lead;
	let plainLead = false;
	let past = false;
	let when = "at its last report";
	let showUpdates = true;

	if (rebooting) {
		lead = rebootSent
			? `A reboot has been sent to ${name}`
			: `${name} is rebooting`;
	} else if (connection === "offline") {
		const seconds = wsStatus?.disconnected_seconds_ago;
		lead =
			typeof seconds === "number"
				? `${name} has been offline for ${formatOfflineDuration(seconds)}`
				: `${name} is offline`;
		past = true;
	} else if (patchRunActive) {
		lead = `${name} is being patched`;
		showUpdates = false;
	} else if (awaitingReport) {
		lead = `${name} has been patched and PatchMon is waiting for its next report`;
		showUpdates = false;
	} else if (connection === "reconnecting") {
		lead = `${name} lost its connection a moment ago and may be reconnecting`;
	} else if (rejected) {
		lead =
			connection === "online"
				? `${name} is online but the server is refusing its package reports`
				: `The server is refusing ${name}'s package reports`;
		past = true;
		when = "at its last accepted report";
	} else if (reporting === "overdue" || reporting === "stale") {
		lead =
			connection === "online"
				? `${name} is online but its latest report is overdue`
				: `${name}'s latest report is overdue`;
	} else if (connection === "online") {
		lead = `${name} is online`;
		plainLead = true;
	} else {
		lead = `${name} is reporting`;
		plainLead = true;
	}

	const security = host.securityUpdatesCount || 0;
	const total = Math.max(host.updatesCount || 0, security);
	const left = past || security > 0 ? null : onlyLeftOut(host.patch_all);
	if (left && plainLead) lead += " and up to date with Patch all";
	const securityHint =
		showUpdates && !past && security > 0
			? patchAllHint(host.patch_all, security)
			: null;
	const updates =
		!showUpdates || securityHint
			? null
			: left
				? `${left.text} ${left.count === 1 ? "is" : "are"} left${plainLead ? "" : ", which Patch all does not install"}`
				: updatesPhrase(security, total, past, when);

	const facts = [];
	if (updates) facts.push(updates);
	if (host.needs_reboot && !rebooting) facts.push("it needs a reboot");
	if (rebootNotice?.kind === "failed") {
		facts.push(FAILED_REBOOT_FACT[latestReboot.status]);
	} else if (rebootNotice?.kind === "active" && !rebooting) {
		facts.push(
			rebootNotice.label === "Reboot scheduled"
				? "a reboot is scheduled"
				: "a reboot is queued",
		);
	}

	if (securityHint) {
		const status =
			facts.length === 0 ? `${lead}.` : `${lead}; ${joinFacts(facts)}.`;
		return `${status} ${securityHint}`;
	}
	if (plainLead && !updates) {
		return facts.length === 0
			? `${lead} and up to date.`
			: `${lead} and up to date, but ${joinFacts(facts)}.`;
	}
	return facts.length === 0 ? `${lead}.` : `${lead}; ${joinFacts(facts)}.`;
};

import { formatRelativeTime } from "./api";

const plural = (n, one, many = `${one}s`) =>
	`${n.toLocaleString()} ${n === 1 ? one : many}`;

const failedRunText = (status, dryRun) => {
	const run = dryRun ? "Dry run" : "Patch run";
	if (status === "timed_out") return `${run} timed out`;
	if (status === "agent_disconnected")
		return `The agent disconnected during the ${run.toLowerCase()}`;
	return `${run} failed`;
};

const withAgo = (text, at) => (at ? `${text} ${formatRelativeTime(at)}` : text);

export const reasonText = (reason) => {
	switch (reason?.code) {
		case "offline":
			return reason.at
				? `Offline. Last report ${formatRelativeTime(reason.at)}`
				: "Offline";
		case "host_down_alert":
			return "Host agent down alert not acknowledged";
		case "failed_run":
			return withAgo(failedRunText(reason.status, reason.dry_run), reason.at);
		case "approval_yours":
			return reason.by
				? `Patch run needs your approval. Requested by ${reason.by}`
				: "Patch run needs your approval";
		case "approval_waiting":
			return reason.by
				? `Patch run is waiting for someone else to approve it. Requested by ${reason.by}`
				: "Patch run is waiting for someone else to approve it";
		case "security_updates":
			return `${plural(reason.count ?? 0, "security update")} waiting`;
		case "reboot_needed":
			return reason.detail
				? `Reboot needed: ${reason.detail}`
				: "Reboot needed";
		case "critical_alert":
			return withAgo("Critical alert, not acknowledged yet. Raised", reason.at);
		case "error_alert":
			return withAgo("Error alert, not acknowledged yet. Raised", reason.at);
		default:
			return "";
	}
};

export const itemDetail = (item) =>
	(item?.reasons || []).map(reasonText).filter(Boolean).join(". ");

export const itemPhrase = (item) => {
	const reason = item?.reasons?.[0];
	const name = item?.title || "a host";
	switch (reason?.code) {
		case "offline":
			return `${name} is offline`;
		case "failed_run":
			if (reason.dry_run) return `a dry run on ${name} failed`;
			if (reason.status === "timed_out") return `${name} timed out patching`;
			if (reason.status === "agent_disconnected")
				return `${name} lost its agent while patching`;
			return `${name} failed to patch`;
		case "approval_yours":
			return `a patch run on ${name} needs your approval`;
		case "approval_waiting":
			return `a patch run on ${name} is waiting for approval`;
		case "security_updates":
			return `${name} has ${plural(reason.count ?? 0, "security update")}`;
		case "reboot_needed":
			return `${name} needs a reboot`;
		case "critical_alert":
			return "a critical alert is not acknowledged";
		case "error_alert":
			return "an error alert is not acknowledged";
		default:
			return name;
	}
};

export const itemActionLabel = (item) => {
	const code = item?.reasons?.[0]?.code;
	if (code === "approval_yours") return "Review";
	if (item?.kind === "alert") return "View alerts";
	if (item?.run_id && item?.link?.startsWith("/patching/runs/"))
		return "View run";
	return "View host";
};

export const attentionSentence = (data) => {
	if (!data) return "";
	const items = data.items || [];
	const total = data.total ?? items.length;
	const summary = data.summary || {};

	if (total === 0 || items.length === 0) {
		const hosts = summary.total_hosts;
		if (hosts == null) return "Nothing needs you right now.";
		if (hosts === 0) return "No hosts are reporting yet.";
		const waiting = summary.hosts_needing_updates ?? 0;
		const unknown = summary.hosts_awaiting_data ?? 0;
		if (unknown > 0 && waiting === 0) {
			return `Nothing needs you right now. ${plural(unknown, "host")} ${unknown === 1 ? "has" : "have"} not sent a package list yet.`;
		}
		if (waiting === 0) {
			return hosts === 1
				? "Your host is up to date."
				: `All ${hosts.toLocaleString()} hosts are up to date.`;
		}
		return `Nothing needs you right now. ${waiting.toLocaleString()} of ${plural(hosts, "host")} ${waiting === 1 ? "has" : "have"} updates waiting.`;
	}

	const alertRows =
		(summary.unacknowledged_critical_alerts ?? 0) +
		(summary.unacknowledged_error_alerts ?? 0);
	const allHosts =
		items.every((item) => item.host_id) &&
		(alertRows === 0 || (!data.truncated && total === items.length));
	const count = data.truncated
		? Math.max(
				total,
				summary.offline_hosts ?? 0,
				allHosts ? 0 : (summary.failed_runs ?? 0),
				allHosts ? 0 : (summary.awaiting_approval ?? 0),
				summary.hosts_with_security_updates ?? 0,
				summary.hosts_needing_reboot ?? 0,
				alertRows,
			)
		: total;
	const noun = allHosts ? plural(count, "host") : plural(count, "thing");
	const subject = data.truncated
		? `At least ${noun} need you`
		: `${noun} ${count === 1 ? "needs" : "need"} you`;
	const shown = items.slice(0, 2).map(itemPhrase);
	const rest = count - shown.length;
	const list =
		rest > 0
			? `${shown.join(", ")}, and ${data.truncated ? "at least " : ""}${rest.toLocaleString()} more`
			: shown.join(", ");
	return `${subject}: ${list}.`;
};

const URGENT_REASONS = new Set([
	"offline",
	"host_down_alert",
	"failed_run",
	"critical_alert",
]);

export const itemTone = (item) => {
	const reasons = item?.reasons || [];
	if (reasons.length === 0)
		return item?.severity === "critical" ? "danger" : "warning";
	return reasons.some((reason) => URGENT_REASONS.has(reason.code))
		? "danger"
		: "warning";
};

const URGENT_COUNTS = [
	"offline_hosts",
	"failed_runs",
	"unacknowledged_critical_alerts",
];

export const attentionTone = (data) => {
	const items = data?.items || [];
	if (items.length === 0) return "ok";
	if (items.some((item) => itemTone(item) === "danger")) return "danger";
	const partial = data.truncated || (data.total ?? 0) > items.length;
	return partial && URGENT_COUNTS.some((key) => data.summary?.[key] > 0)
		? "danger"
		: "warning";
};

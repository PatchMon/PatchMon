import { isMacOSHost } from "./macosAgent";
import { hostOsType, isWindowsOs } from "./windowsPatching";

const plural = (n, one, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;

export const singleHostReviewApplies = ({
	mode = "trigger",
	lockHosts,
	presetHosts,
	patchType = "patch_package",
	packageNames,
}) => {
	if (mode !== "trigger" || !lockHosts) return false;
	if (!Array.isArray(presetHosts) || presetHosts.length !== 1) return false;
	const host = presetHosts[0];
	const os = hostOsType(host);
	if (isWindowsOs(os) || isMacOSHost({ ...host, os_type: os })) return false;
	if (patchType === "patch_all") return true;
	return Array.isArray(packageNames) && packageNames.length > 0;
};

export const reviewUnsupportedOs = (osType) =>
	isWindowsOs(osType) || isMacOSHost({ os_type: osType });

export const reviewUpdateCount = ({ patchType, packageNames, preflight }) => {
	if (patchType === "patch_all") {
		const n = Number(preflight?.pending_updates);
		return Number.isFinite(n) && n > 0 ? n : null;
	}
	return packageNames?.length || 0;
};

export const RESTART_CHOICES = [
	{
		value: "never",
		label: "Do not restart",
		sentence: "The host is not restarted afterwards.",
	},
	{
		value: "if_required",
		label: "Restart if the updates need it",
		sentence: "The host restarts afterwards if the updates need it.",
	},
	{
		value: "always",
		label: "Always restart",
		sentence: "The host restarts afterwards.",
	},
];

export const restartLock = (preflight) => {
	if (preflight?.reboot?.can_reboot === false)
		return "Your role cannot restart hosts, so this patch will not restart it.";
	if (preflight?.reboot?.host_allows === false)
		return "This host does not allow PatchMon to restart it.";
	return null;
};

export const defaultRestart = (preflight) => {
	if (restartLock(preflight)) return "never";
	const p = preflight?.reboot?.default_policy;
	return RESTART_CHOICES.some((c) => c.value === p) ? p : "never";
};

export const scheduleDelayed = (preflight) =>
	Boolean(preflight?.schedule?.delayed);

export const reviewSentences = ({
	hostName,
	patchType,
	packageNames,
	preflight,
	when,
	restart,
	askApproval,
	formatTime = (iso) => iso,
}) => {
	const lines = [];
	const n = reviewUpdateCount({ patchType, packageNames, preflight });
	if (patchType === "patch_all") {
		lines.push(
			n == null
				? `All pending updates will be installed on ${hostName}.`
				: `${plural(n, "update")} will be installed on ${hostName}.`,
		);
		const sec = Number(preflight?.security_updates) || 0;
		if (n != null && sec > 0) {
			lines.push(
				sec === n
					? `${sec === 1 ? "It is a security update" : "All of them are security updates"}.`
					: `${sec} ${sec === 1 ? "is a security update" : "are security updates"}.`,
			);
		}
	} else {
		lines.push(`${plural(n, "update")} will be installed on ${hostName}.`);
	}
	const needsApproval = Boolean(preflight?.approval?.required) || askApproval;
	if (needsApproval) {
		lines.push(
			preflight?.approval?.required
				? "Someone else must approve this before it runs."
				: "It waits for another person to approve it before it runs.",
		);
	} else if (scheduleDelayed(preflight) && when !== "now") {
		lines.push(
			`Starts ${formatTime(preflight.schedule.run_at)} in this host's patch window.`,
		);
	} else if (preflight?.agent_connected === false) {
		lines.push(
			"The host is offline, so the patch starts when its agent reconnects.",
		);
	} else {
		lines.push("Starts now.");
	}
	const r = RESTART_CHOICES.find((c) => c.value === restart);
	lines.push(r ? r.sentence : RESTART_CHOICES[0].sentence);
	return lines;
};

export const submitLabel = ({
	patchType,
	packageNames,
	preflight,
	askApproval,
}) => {
	const n = reviewUpdateCount({ patchType, packageNames, preflight });
	const what = n == null ? "all updates" : plural(n, "update");
	if (preflight?.approval?.required || askApproval) {
		return `Request approval for ${what}`;
	}
	return n == null ? "Patch all updates" : `Patch ${what}`;
};

export const reviewResult = ({ response, hostName, preflight, formatTime }) => {
	if (response?.pending_approval) {
		return `Sent for approval. ${hostName} is patched once someone else approves it.`;
	}
	const runAt = Date.parse(response?.run_at || "");
	const later = Number.isFinite(runAt) && runAt - Date.now() > 60 * 1000;
	if (later) {
		return `Patch run scheduled for ${hostName}. It starts ${formatTime(response.run_at)}.`;
	}
	if (preflight?.agent_connected === false) {
		return `Patch run queued for ${hostName}. It starts when the host reconnects.`;
	}
	return `Patch run queued for ${hostName}. It starts now.`;
};

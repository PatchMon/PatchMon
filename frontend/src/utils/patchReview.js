import { isMacOSHost } from "./hostPlatform";
import { FOUR_EYES_APPROVAL_REQUIRED } from "./patchingApi";
import { isProxmox, PROXMOX_PARTIAL_UPGRADE } from "./proxmox";
import { hasTimingError, startSetBy } from "./startTiming";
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
		label: "Do not reboot",
		sentence: "The host is not rebooted afterwards.",
	},
	{
		value: "if_required",
		label: "Reboot if the updates need it",
		sentence: "The host reboots afterwards if the updates need it.",
	},
	{
		value: "always",
		label: "Always reboot",
		sentence: "The host reboots afterwards.",
	},
];

export const restartLock = (preflight) => {
	if (preflight?.reboot?.can_reboot === false)
		return "Your role cannot reboot hosts, so this patch will not reboot it.";
	if (preflight?.reboot?.host_allows === false)
		return "This host does not allow PatchMon to reboot it.";
	return null;
};

export const defaultRestart = (preflight) => {
	if (restartLock(preflight)) return "never";
	const p = preflight?.reboot?.default_policy;
	return RESTART_CHOICES.some((c) => c.value === p) ? p : "never";
};

export const scheduleDelayed = (preflight) =>
	Boolean(preflight?.schedule?.delayed);

export const timingProblem = (preflight) =>
	hasTimingError(preflight?.schedule) ? preflight.schedule.timing_error : null;

export const othersCanApprove = (preflight, restart) => {
	const approval = preflight?.approval;
	const others =
		restart && restart !== "never"
			? approval?.others_can_approve_reboot
			: approval?.others_can_approve;
	return others !== false;
};

export const onlyApprover = (preflight, restart) =>
	!preflight?.approval?.required && !othersCanApprove(preflight, restart);

export const ONLY_APPROVER_NOTE =
	"No one else can approve this run, so it starts without waiting for approval.";

export const waitsForApproval = ({ preflight, askApproval, restart }) =>
	Boolean(preflight?.approval?.required) ||
	(Boolean(askApproval) && othersCanApprove(preflight, restart));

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
		if (isProxmox(preflight?.os_type)) lines.push(PROXMOX_PARTIAL_UPGRADE);
	}
	if (waitsForApproval({ preflight, askApproval, restart })) {
		lines.push(
			preflight?.approval?.required
				? "Someone else must approve this before it runs."
				: "It waits for approval before it runs.",
		);
	} else if (timingProblem(preflight) && when !== "now") {
		lines.push(`No start time is set. ${timingProblem(preflight)}.`);
	} else if (scheduleDelayed(preflight) && when !== "now") {
		const setBy = startSetBy(preflight.schedule);
		lines.push(
			`Starts ${formatTime(preflight.schedule.run_at)}${setBy ? `, a time set ${setBy}` : ""}.`,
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
	restart,
}) => {
	const n = reviewUpdateCount({ patchType, packageNames, preflight });
	const what = n == null ? "all updates" : plural(n, "update");
	if (waitsForApproval({ preflight, askApproval, restart })) {
		return `Request approval for ${what}`;
	}
	return n == null ? "Patch all updates" : `Patch ${what}`;
};

const queuedResult = ({ response, hostName, preflight, formatTime }) => {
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

export const reviewResult = ({ response, hostName, preflight, formatTime }) => {
	if (response?.pending_approval) {
		return response.four_eyes === FOUR_EYES_APPROVAL_REQUIRED
			? `Sent for approval. ${hostName} is patched once someone else approves it.`
			: `Sent for approval. ${hostName} is patched once the run is approved.`;
	}
	const queued = queuedResult({ response, hostName, preflight, formatTime });
	return response?.self_approved
		? `No one else can approve this run, so it was approved in your name. ${queued}`
		: queued;
};

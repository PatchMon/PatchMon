import { hasNeverReported } from "./hostStatus";
import {
	ACTIVE_REBOOT_STATUSES,
	rebootHoldText,
	rebootSourceLabel,
	rebootStatusMeta,
} from "./rebootApi";

const KERNEL_REASON =
	"A newer kernel is installed than the one running, so it only takes effect after a reboot.";

export const rebootNeed = (host) => {
	if (!host || hasNeverReported(host)) {
		return { state: "unknown", reason: null };
	}
	if (!host.needs_reboot) return { state: "no", reason: null };
	const reason = String(host.reboot_reason || "").trim();
	if (reason) return { state: "yes", reason };
	if (kernelMismatch(host)) return { state: "yes", reason: KERNEL_REASON };
	return { state: "yes", reason: null };
};

export const kernelMismatch = (host) => {
	const running = String(host?.kernel_version || "").trim();
	const installed = String(host?.installed_kernel_version || "").trim();
	if (!running || !installed || running === installed) return null;
	return { running, installed };
};

export const lastRebootSummary = (reboot, now = Date.now()) => {
	if (!reboot) return null;
	const meta = rebootStatusMeta(reboot.status);
	const scheduled = Date.parse(reboot.scheduled_at || "");
	const upcoming =
		reboot.status === "queued" && Number.isFinite(scheduled) && scheduled > now;
	return {
		label:
			reboot.cancel_requested && ["sent", "rebooting"].includes(reboot.status)
				? "Cancel requested"
				: upcoming
					? "Scheduled"
					: meta.label,
		badge: meta.badge,
		at: upcoming
			? reboot.scheduled_at
			: reboot.completed_at || reboot.sent_at || reboot.created_at || null,
		upcoming,
		source: rebootSourceLabel(reboot.source),
		reason: String(reboot.reason || "").trim() || null,
		error: String(reboot.error_message || "").trim() || null,
		held: upcoming ? null : rebootHoldText(reboot.held_by),
		heldRunId: (!upcoming && reboot.held_by?.patch_run_id) || null,
	};
};

export const rebootAction = (rebootState, canReboot, latestReboot) => {
	if (!canReboot) return { show: false, enabled: false, note: null };
	if (ACTIVE_REBOOT_STATUSES.includes(latestReboot?.status)) {
		return {
			show: true,
			enabled: false,
			note: "A reboot is already queued or in progress for this host. Cancel it from the reboot history to request another.",
		};
	}
	if (rebootState?.available) return { show: true, enabled: true, note: null };
	const note = [rebootState?.message, rebootState?.fix]
		.filter(Boolean)
		.join(" ");
	return {
		show: true,
		enabled: Boolean(rebootState?.schedulable),
		note: note || null,
	};
};

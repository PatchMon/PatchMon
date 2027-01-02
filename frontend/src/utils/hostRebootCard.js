import { hasNeverReported } from "./hostStatus";
import {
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

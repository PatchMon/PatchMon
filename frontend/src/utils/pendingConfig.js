import api from "./api";

export const APPLY_DELIVERY = {
	SENT: "sent",
	SENDING: "sending",
	QUEUED: "queued_for_next_check_in",
	NOTHING: "nothing_pending",
	FAILED: "failed",
	DEFERRED: "deferred",
};

export const MAX_BULK_APPLY_HOSTS = 1000;

export const CONNECTED_AGENTS_NOTE =
	"Connected agents get the changes now. Offline agents get them the next time they check in, and hosts that are being patched or rebooted once that has finished.";

export const applyDeliveryToast = (data) => {
	if (data?.compliance_scan_interval === APPLY_DELIVERY.FAILED) {
		return { type: "warning", message: data.message };
	}
	if (data?.delivery === APPLY_DELIVERY.SENDING) {
		return { type: "info", message: data.message };
	}
	if (data?.delivery === APPLY_DELIVERY.QUEUED) {
		if (data.queued_reason === "patch_run") {
			return {
				type: "info",
				message:
					"A patch run is queued or active on this host. The changes will be applied when it has finished.",
			};
		}
		if (data.queued_reason === "reboot") {
			return {
				type: "info",
				message:
					"This host is about to reboot. The changes will be applied when its agent is back.",
			};
		}
		return {
			type: "info",
			message:
				"The agent is offline. The changes are queued and will be applied when it next checks in.",
		};
	}
	if (data?.scannerInstallQueued) {
		return {
			type: "success",
			message:
				"Changes sent. OpenSCAP will be installed once the agent has restarted.",
		};
	}
	return {
		type: "success",
		message: "Changes sent. The agent will update config.yml and restart.",
	};
};

export const pendingApplyState = (integrations) => {
	if (!integrations) return { pending: false, queued: false, reapply: false };
	return {
		pending: Boolean(integrations.pending_config_exists),
		queued: Boolean(integrations.queued_for_next_check_in),
		queuedAt: integrations.apply_requested_at || null,
		reapply: Boolean(integrations.needs_reapply),
		reapplySince: integrations.reapply_needed_since || null,
	};
};

const plural = (n, one, many) => `${n} ${n === 1 ? one : many}`;

export const bulkApplySummary = (res = {}) => {
	const sent = res.sent || 0;
	const queued = res.queued_for_next_check_in || 0;
	const nothing = res.nothing_pending || 0;
	const failed = res.failed || 0;
	const deferred = res.deferred || 0;
	const parts = [];
	if (sent) parts.push(`sent to ${plural(sent, "host", "hosts")}`);
	if (queued) {
		parts.push(
			`queued for ${plural(queued, "host that is", "hosts that are")} offline, being patched or rebooting`,
		);
	}
	if (nothing) {
		parts.push(`${plural(nothing, "host", "hosts")} had nothing pending`);
	}
	if (deferred) {
		parts.push(
			`${plural(deferred, "host is", "hosts are")} applying in the background`,
		);
	}
	if (failed) parts.push(`${plural(failed, "host", "hosts")} failed`);
	const text = parts.length
		? `${parts[0].charAt(0).toUpperCase()}${parts[0].slice(1)}${parts.length > 1 ? `, ${parts.slice(1).join(", ")}` : ""}.`
		: "Nothing to apply.";
	let type = "success";
	if (failed > 0) type = sent + queued + deferred > 0 ? "warning" : "error";
	else if (sent + queued + deferred === 0) type = "info";
	return { type, message: text, sent, queued, nothing, failed, deferred };
};

export const pendingConfigAPI = {
	applyHost: (hostId) =>
		api
			.post(
				`/hosts/${encodeURIComponent(hostId)}/integrations/apply-pending-config`,
			)
			.then((res) => res.data),
	resendScanInterval: (hostId) =>
		api
			.post(
				`/hosts/${encodeURIComponent(hostId)}/integrations/apply-pending-config?resend_scan_interval=true`,
			)
			.then((res) => res.data),
	applyHosts: (hostIds) =>
		api
			.post("/hosts/apply-pending", {
				host_ids: hostIds.slice(0, MAX_BULK_APPLY_HOSTS),
			})
			.then((res) => res.data),
};

const PENDING_ORDER = [
	"docker_enabled",
	"compliance_enabled",
	"compliance_mode",
	"compliance_on_demand_only",
	"compliance_openscap_enabled",
	"compliance_docker_bench_enabled",
];

const PENDING_LABELS = {
	docker_enabled: "Docker monitoring",
	compliance_enabled: "Compliance scanning",
	compliance_mode: "Compliance mode",
	compliance_on_demand_only: "Compliance schedule",
	compliance_openscap_enabled: "OpenSCAP",
	compliance_docker_bench_enabled: "Docker Bench",
};

const COMPLIANCE_MODE_LABELS = {
	disabled: "Disabled",
	"on-demand": "On-demand",
	enabled: "Scheduled",
};

export const pendingChangeRows = (pending = {}) => {
	const hasMode = "compliance_mode" in pending;
	return PENDING_ORDER.filter(
		(key) =>
			key in pending &&
			!(
				hasMode &&
				(key === "compliance_enabled" || key === "compliance_on_demand_only")
			),
	).map((key) => {
		const val = pending[key];
		let value;
		if (key === "compliance_mode")
			value = COMPLIANCE_MODE_LABELS[val] || String(val);
		else if (key === "compliance_on_demand_only")
			value = val ? "On-demand only" : "Scheduled";
		else if (typeof val === "boolean") value = val ? "Enabled" : "Disabled";
		else value = String(val);
		return { key, label: PENDING_LABELS[key], value };
	});
};

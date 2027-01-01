import api from "./api";

const enc = encodeURIComponent;

export const policyKeys = {
	all: ["policies"],
	list: ["policies", "list"],
	detail: (id) => ["policies", "detail", id],
	assignments: (id) => ["policies", "assignments", id],
	rings: (id) => ["policies", "rings", id],
	rollouts: (id) => ["policies", "rollouts", id],
	rollout: (id) => ["policies", "rollout", id],
	upgradeNotes: ["policies", "upgrade-notes"],
	override: (hostId) => ["policies", "override", hostId],
	effective: (hostId) => ["policies", "effective", hostId],
	coordination: ["coordination-rules"],
	hosts: (id, offset) => ["policies", "hosts", id, offset],
	overrides: (offset) => ["policies", "overrides", offset],
};

export const policiesAPI = {
	list: () => api.get("/policies").then((res) => res.data?.policies ?? []),
	newHost: (groupIds) =>
		api
			.get("/policies/new-host", { params: { group_ids: groupIds.join(",") } })
			.then((res) => res.data),
	get: (id) => api.get(`/policies/${enc(id)}`).then((res) => res.data),
	create: (body) => api.post("/policies", body).then((res) => res.data),
	update: (id, body) =>
		api.put(`/policies/${enc(id)}`, body).then((res) => res.data),
	delete: (id) => api.delete(`/policies/${enc(id)}`),
	reorder: (policyIds) =>
		api
			.post("/policies/reorder", { policy_ids: policyIds })
			.then((res) => res.data?.policies ?? []),
	listAssignments: (id) =>
		api
			.get(`/policies/${enc(id)}/assignments`)
			.then((res) => res.data?.assignments ?? []),
	addAssignment: (id, targetType, targetId, extra) =>
		api
			.post(`/policies/${enc(id)}/assignments`, {
				target_type: targetType,
				target_id: targetId,
				...extra,
			})
			.then((res) => res.data),
	removeAssignment: (id, assignmentId) =>
		api.delete(`/policies/${enc(id)}/assignments/${enc(assignmentId)}`),
	getRings: (id) =>
		api.get(`/policies/${enc(id)}/rings`).then((res) => res.data?.rings ?? []),
	putRings: (id, rings) =>
		api
			.put(`/policies/${enc(id)}/rings`, { rings })
			.then((res) => res.data?.rings ?? []),
	listRollouts: (id) =>
		api
			.get(`/policies/${enc(id)}/rollouts`)
			.then((res) => res.data?.rollouts ?? []),
	governedHosts: (id, { limit = 50, offset = 0 } = {}) =>
		api
			.get(`/policies/${enc(id)}/hosts`, { params: { limit, offset } })
			.then((res) => res.data),
	applyPending: (id) =>
		api.post(`/policies/${enc(id)}/apply-pending`).then((res) => ({
			status: res.status,
			...res.data,
		})),
	upgradeNotes: () =>
		api.get("/policies/upgrade-notes").then((res) => ({
			notes: res.data?.notes ?? [],
			counts: res.data?.counts ?? {},
		})),
	upgradeNoteGroups: (params) =>
		api
			.get("/policies/upgrade-notes/groups", { params })
			.then((res) => res.data),
	upgradeNoteHosts: (params) =>
		api
			.get("/policies/upgrade-notes/hosts", { params })
			.then((res) => res.data),
	upgradeNotesCSV: (kind) =>
		api.get("/policies/upgrade-notes.csv", {
			params: { kind },
			responseType: "blob",
		}),
	acknowledgeUpgradeNotesOfKind: (kind) =>
		api
			.post("/policies/upgrade-notes/acknowledge", { kind })
			.then((res) => res.data),
};

export const rolloutsAPI = {
	get: (id) => api.get(`/rollouts/${enc(id)}`).then((res) => res.data),
	resume: (id, fromRing) =>
		api
			.post(`/rollouts/${enc(id)}/resume`, { from_ring: fromRing })
			.then((res) => res.data),
	skipHost: (id, fromRing, hostId) =>
		api
			.post(`/rollouts/${enc(id)}/skip-host`, {
				from_ring: fromRing,
				host_id: hostId,
			})
			.then((res) => res.data),
	override: (id, fromRing) =>
		api
			.post(`/rollouts/${enc(id)}/override`, { from_ring: fromRing })
			.then((res) => res.data),
	cancel: (id, fromRing) =>
		api
			.post(`/rollouts/${enc(id)}/cancel`, { from_ring: fromRing })
			.then((res) => res.data),
};

export const policyOverridesAPI = {
	get: (hostId) =>
		api.get(`/hosts/${enc(hostId)}/policy-override`).then((res) => res.data),
	put: (hostId, settings, extra) =>
		api
			.put(`/hosts/${enc(hostId)}/policy-override`, { settings, ...extra })
			.then((res) => res.data),
	delete: (hostId) => api.delete(`/hosts/${enc(hostId)}/policy-override`),
	effective: (hostId) =>
		api.get(`/hosts/${enc(hostId)}/effective-policy`).then((res) => res.data),
	list: ({ limit = 50, offset = 0 } = {}) =>
		api
			.get("/policy-overrides", { params: { limit, offset } })
			.then((res) => res.data),
	applyPending: (hostId) =>
		api
			.post(`/hosts/${enc(hostId)}/integrations/apply-pending-config`)
			.then((res) => res.data),
};

export const coordinationAPI = {
	list: () =>
		api.get("/coordination-rules").then((res) => res.data?.rules ?? []),
	create: (body) =>
		api.post("/coordination-rules", body).then((res) => res.data),
	update: (id, body) =>
		api.put(`/coordination-rules/${enc(id)}`, body).then((res) => res.data),
	delete: (id) => api.delete(`/coordination-rules/${enc(id)}`),
};

export const apiErrorCode = (error) => error?.response?.data?.code ?? null;

const RECURRENCE_NAMES = [
	["monthly_nth_weekday", '"Monthly, by weekday"'],
	["patch_tuesday", "Patch Tuesday"],
];

export const humaniseFieldMessage = (message) => {
	let out = String(message);
	for (const [id, name] of RECURRENCE_NAMES) {
		out = out.replaceAll(`recurrence ${id}`, `the ${name} schedule`);
		out = out.replaceAll(id, name);
	}
	return out.replace("; a weekly schedule lists its days in weekdays", "");
};

export const fieldErrors = (error) => {
	const fields = error?.response?.data?.fields;
	if (!Array.isArray(fields)) return {};
	const out = {};
	for (const f of fields) {
		const key =
			String(f?.field ?? "").replace(/^settings\.?/, "") || "settings";
		if (!out[key]) out[key] = humaniseFieldMessage(f?.message ?? "is invalid");
	}
	return out;
};

const REFUSALS = {
	approval_rules_permission_required:
		'Removing four-eyes approval from hosts needs the "Manage Approval Rules" permission. Ask someone who has it to make this change.',
	override_cannot_loosen_approval:
		"A host override can require a second approver, but it cannot turn that off where the host's policy requires one.",
	coordination_cycle:
		"These after rules would make hosts wait on each other in a loop. Change the predecessors so the chain has an end.",
	coordination_graph_too_large:
		"The after rules cover too many host links to check for loops. Narrow the groups they use.",
	coordination_rule_limit:
		"This organisation already has the maximum number of coordination rules. Delete one before adding another.",
	coordination_check_busy:
		"Too many loop checks are running at the moment. Try again in a minute.",
	integrations_permission_required:
		'Changing integration settings needs the "Manage Hosts" permission.',
	reporting_permission_required:
		'Changing host agent down alerts needs the "Manage Hosts" permission.',
	reboot_permission_required:
		'Rebooting hosts after patching needs the "Reboot Hosts" permission.',
	legacy_patch_policies_read_only:
		"The old patch policies are read-only. Change patch schedules in Host Policies.",
	patching_permission_required:
		'Starting patch runs automatically, or changing how a host with automatic runs is patched, needs the "Manage Patching" permission.',
};

export const refusalMessage = (error, fallback = "Something went wrong") => {
	const code = apiErrorCode(error);
	if (code && REFUSALS[code]) {
		const { group_name: group, group_deleted: deleted } =
			error.response?.data || {};
		if (group && deleted)
			return `${REFUSALS[code]} New hosts from the enrolment tokens of the group "${group}" would be affected.`;
		return group
			? `${REFUSALS[code]} Hosts that join the group "${group}" later would be affected.`
			: REFUSALS[code];
	}
	if (!error?.response) return "Could not reach the server. Try again.";
	return error.response.data?.error || fallback;
};

export const refusedHostIds = (error) => {
	const ids = error?.response?.data?.host_ids;
	return Array.isArray(ids) ? ids : [];
};

export const cyclePath = (error) => {
	const cycle = error?.response?.data?.cycle;
	return Array.isArray(cycle) ? cycle : [];
};

const hostCount = (n) => `${n} ${n === 1 ? "host" : "hosts"}`;

const alreadyNote = (n) =>
	n > 0 ? ` ${n} ${n === 1 ? "was" : "were"} already being applied.` : "";

export const applyResultMessage = (result) => {
	const hosts = result?.hosts ?? 0;
	const already = result?.hosts_already_queued ?? 0;
	if (result?.status === 207) {
		return {
			kind: "warning",
			text: `Only part of the apply could be queued: ${result.hosts_enqueued ?? 0} of ${hostCount(hosts)}.${alreadyNote(already)} Apply again to retry the rest.`,
		};
	}
	if (hosts === 0) {
		return {
			kind: "info",
			text: "No hosts of this policy have changes waiting.",
		};
	}
	if (already >= hosts) {
		return {
			kind: "info",
			text: `All ${hostCount(hosts)} were already being applied.`,
		};
	}
	return {
		kind: "success",
		text: `Applying to ${hostCount(hosts - already)}. Connected agents get the change now, offline agents at their next check-in, and hosts that are being patched or rebooted once that has finished.${alreadyNote(already)}`,
	};
};

export const pendingSummary = (p) => {
	const pending = p?.pending_hosts ?? 0;
	const requested = p?.pending_requested ?? 0;
	const hosts = `${pending} ${pending === 1 ? "host has" : "hosts have"} integration changes waiting`;
	if (requested === 0) return `${hosts}.`;
	if (requested >= pending)
		return `${hosts}. All are already applied and go to their agents at next check-in.`;
	return `${hosts}. ${requested} of them ${requested === 1 ? "is" : "are"} already applied and ${requested === 1 ? "goes" : "go"} to the agent at next check-in.`;
};

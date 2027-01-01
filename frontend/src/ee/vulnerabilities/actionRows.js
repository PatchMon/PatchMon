import {
	actionHosts,
	actionPackageNames,
	canPatchAction,
	sortActions,
} from "./vulnUtils";

export const PRIORITY_SEVERITY = {
	1: "critical",
	2: "high",
	3: "medium",
	4: "low",
};

const KINDS = {
	upgrade_package: { type: "Patch", view: "patch", fix: "fixable" },
	update_application: {
		type: "Application",
		view: "patch",
		fix: "fixable",
		button: "See how",
	},
	reboot: {
		type: "Restart",
		view: "restart",
		fix: "reboot_required",
		button: "See why",
	},
	update_agent: {
		type: "Agent",
		view: "patch",
		fix: "fixable",
		button: "See how",
	},
	mitigate_not_offered: {
		type: "Repository",
		view: "not_offered",
		fix: "not_offered",
		button: "See why",
	},
	mitigate_fix_unknown: {
		type: "Wait",
		view: "fix_unknown",
		fix: "unknown",
		button: "See why",
	},
	mitigate_no_fix: {
		type: "Wait",
		view: "no_fix",
		fix: "no_fix",
		button: "Reduce risk",
	},
	close_port: { type: "Port", view: "network", button: "See how" },
	enable_firewall: { type: "Firewall", view: "network", button: "See how" },
	lock_user: { type: "Account", view: "accounts", button: "See how" },
	renew_cert: { type: "Certificate", view: "accounts", button: "See how" },
	investigate_unmanaged: { type: "Software", view: "software", button: "Look" },
};

const OTHER_KIND = { type: "Other", view: "other", button: "See how" };

export const ACTION_VIEWS = [
	{ id: "patch", label: "Patch now" },
	{ id: "restart", label: "Restart needed" },
	{ id: "not_offered", label: "Fix not in your repos" },
	{ id: "fix_unknown", label: "Not known yet", optional: true },
	{ id: "no_fix", label: "No fix yet" },
	{ id: "network", label: "Ports and firewall" },
	{ id: "software", label: "Software to check" },
	{ id: "accounts", label: "Accounts and certificates", optional: true },
	{ id: "other", label: "Other", optional: true },
];

export const viewOfKind = (kind) =>
	ACTION_VIEWS.some((v) => v.id === kind) ? kind : (KINDS[kind]?.view ?? "all");

const afterColon = (id) => {
	const at = String(id || "").indexOf(":");
	return at < 0 ? "" : id.slice(at + 1);
};

const shortTitle = (action, kind, name) => {
	switch (kind) {
		case "upgrade_package":
			if (String(action.id).startsWith("upgrade_kernel:"))
				return "Update kernel, then restart";
			return name ? `Update ${name}` : action.title;
		case "update_application":
			return name ? `Update ${name}` : action.title;
		case "reboot":
			return "Restart to use installed updates";
		case "update_agent":
			return "Update the PatchMon agent";
		case "mitigate_not_offered":
			return name ? `${name}: fix not in your repos` : action.title;
		case "mitigate_fix_unknown":
			return name ? `${name}: not known yet if a fix is offered` : action.title;
		case "mitigate_no_fix":
			return name ? `${name}: nobody has published a fix` : action.title;
		case "enable_firewall":
			return afterColon(action.id) === "default_allow"
				? "Block inbound traffic by default"
				: action.id?.includes(":")
					? "Turn on the firewall"
					: action.title;
		case "close_port": {
			const port = String(action.title || "").match(/^Port (\d+ \([^)]*\))/);
			return port ? `Close port ${port[1]}` : action.title;
		}
		case "investigate_unmanaged":
			return name ? `Check ${name}` : action.title;
		default:
			return action.title;
	}
};

export const hostsLabel = (hosts) =>
	hosts.length === 1
		? hosts[0].hostname || hosts[0].id
		: `${hosts.length.toLocaleString("en-GB")} hosts`;

export const actionRow = (action, rank) => {
	const kind = action.kind;
	const meta = KINDS[kind] ?? OTHER_KIND;
	const all = actionHosts(action);
	const hosts = [...new Map(all.map((h) => [h.id, h])).values()];
	const name = afterColon(action.id);
	const impact = action.impact || {};
	return {
		id: action.id || `${action.kind}-${rank}`,
		action,
		rank,
		kind,
		name,
		isKernel: String(action.id).startsWith("upgrade_kernel:"),
		title: shortTitle(action, kind, name),
		severity: PRIORITY_SEVERITY[Number(action.priority)] ?? "low",
		type: meta.type,
		view: meta.view,
		fix: meta.fix ?? null,
		button: meta.button ?? "See how",
		cves: meta.fix ? Number(impact.cves) || 0 : null,
		critical: meta.fix ? Number(impact.critical) || 0 : null,
		kev: Number(impact.kev) || 0,
		cveIds: [
			...new Set(
				(action.cves || []).map((c) => (typeof c === "string" ? c : c?.id)),
			),
		].filter(Boolean),
		packages: actionPackageNames(action),
		hosts,
		hostCount: hosts.length,
		canPatch: canPatchAction(action),
	};
};

export const actionRows = (actions) =>
	sortActions(actions).map((a, i) => actionRow(a, i + 1));

export const matchesSearch = (row, q) =>
	!q ||
	[
		row.title,
		row.action.title,
		row.action.why,
		...row.packages,
		...row.hosts.map((h) => h.hostname),
		...row.cveIds,
	]
		.filter(Boolean)
		.join(" ")
		.toLowerCase()
		.includes(q);

const SEVERITY_ORDER = { critical: 4, high: 3, medium: 2, low: 1 };

export const ACTION_SORTS = {
	severity: (r) => SEVERITY_ORDER[r.severity],
	action: (r) => r.title,
	type: (r) => r.type,
	cves: (r) => r.cves,
	critical: (r) => r.critical,
	kev: (r) => r.kev,
	hosts: (r) => r.hostCount,
	fix: (r) => r.fix,
};

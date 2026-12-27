const params = {
	node: "pve1",
	label: "VMID",
	id: "104",
	n: null,
	m: null,
};

const entry = (reason, extra = {}) => ({
	host_id: "h1",
	host_name: "db-01",
	reason,
	message: `server text for ${reason}`,
	waits: false,
	outcome: "not_patched",
	fix: { kind: "link", host_id: "h1" },
	params,
	...extra,
});

const NODE_FIX = { kind: "node_policy", host_id: "node-1" };

export const REASON_ENTRIES = {
	not_linked: entry("not_linked"),
	link_ambiguous: entry("link_ambiguous"),
	link_not_verified: entry("link_not_verified"),
	link_changed: entry("link_changed"),
	link_mismatch: entry("link_mismatch"),
	guest_gone: entry("guest_gone"),
	node_offline: entry("node_offline", { waits: true, fix: NODE_FIX }),
	inventory_stale: entry("inventory_stale", { waits: true, fix: NODE_FIX }),
	node_agent_too_old: entry("node_agent_too_old", { fix: NODE_FIX }),
	host_agent_too_old: entry("host_agent_too_old"),
	inventory_not_allowed: entry("inventory_not_allowed", { fix: NODE_FIX }),
	snapshots_not_allowed: entry("snapshots_not_allowed", { fix: NODE_FIX }),
	hypervisor_too_old: entry("hypervisor_too_old", {
		fix: { kind: "node", host_id: "node-1" },
	}),
	snapshots_not_supported: entry("snapshots_not_supported", { fix: null }),
	storage_unsupported: entry("storage_unsupported", { fix: null }),
	storage_too_full: entry("storage_too_full", {
		waits: true,
		fix: NODE_FIX,
		params: { ...params, n: 91, m: 85 },
	}),
	guest_protected: entry("guest_protected", { fix: null }),
	guest_locked: entry("guest_locked", { waits: true, fix: NODE_FIX }),
};

export const REPORT = {
	error: "2 hosts are not ready for a snapshot before patching",
	code: "hosts_not_ready",
	check: "9f3c",
	total: 2,
	hosts: [
		REASON_ENTRIES.not_linked,
		{
			...REASON_ENTRIES.snapshots_not_allowed,
			host_id: "h2",
			host_name: "web-02",
		},
	],
};

export const refused = (report = REPORT) =>
	Object.assign(new Error("409"), { response: { status: 409, data: report } });

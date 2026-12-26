export const NODE = {
	host_id: "node-1",
	name: "pve1",
	platform: "proxmox",
	platform_name: "Proxmox VE",
	cluster_name: "office",
};

export const GUEST = {
	id: "guest-104",
	external_id: "104",
	id_label: "VMID",
	kind: "vm",
	name: "db-01",
	state: "running",
};

const BASE = {
	node: null,
	guest: null,
	method: null,
	trust: null,
	verified_by: null,
	verified_at: null,
	problem: null,
	candidates: [],
	candidates_total: 0,
	can_verify: false,
	can_confirm: false,
};

export const NONE = { ...BASE, state: "none" };

export const UNLINKED = { ...BASE, state: "unlinked" };

export const linkedTo = (changes = {}) => ({
	...BASE,
	state: "linked",
	node: { ...NODE, online: true, reported_at: new Date().toISOString() },
	guest: GUEST,
	method: "uuid",
	trust: "linked",
	...changes,
});

export const CANDIDATES = [
	{ ...GUEST, node: NODE },
	{
		id: "guest-131",
		external_id: "131",
		id_label: "VMID",
		kind: "container",
		name: "db-copy",
		state: "stopped",
		node: { ...NODE, host_id: "node-2", name: "pve2" },
	},
];

export const AMBIGUOUS = {
	...BASE,
	state: "ambiguous",
	problem: "ambiguous",
	candidates: CANDIDATES,
	candidates_total: CANDIDATES.length,
};

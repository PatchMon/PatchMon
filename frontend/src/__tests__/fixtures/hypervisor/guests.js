import { GUEST } from "./link";

export const GUEST_ROWS = [
	{
		...GUEST,
		host: { id: "h1", name: "db-01" },
		method: "uuid",
		trust: "linked",
	},
	{
		id: "guest-112",
		external_id: "112",
		id_label: "VMID",
		kind: "container",
		name: "web-02",
		state: "running",
		host: { id: "h2", name: "web-02" },
		method: "mac",
		trust: "linked",
	},
	{
		id: "guest-131",
		external_id: "131",
		id_label: "VMID",
		kind: "vm",
		name: "test-7",
		state: "stopped",
		host: null,
		method: null,
		trust: null,
	},
];

export const guestList = (changes = {}) => ({
	total: 37,
	with_host: 29,
	matching: GUEST_ROWS.length,
	reported_at: new Date().toISOString(),
	not_stored_at: null,
	inventory_allowed: true,
	snapshots_allowed: false,
	guests: GUEST_ROWS,
	...changes,
});

export const NOT_A_HYPERVISOR = {
	total: 0,
	with_host: 0,
	matching: 0,
	reported_at: null,
	inventory_allowed: false,
	snapshots_allowed: false,
	guests: [],
};

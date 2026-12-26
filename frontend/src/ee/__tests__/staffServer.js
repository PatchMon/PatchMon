import { createMspServer } from "./mspServer";

export const STAFF = {
	id: "u-staff",
	username: "morgan",
	email: "morgan@provider.example",
	role: "admin",
	is_active: true,
	accepted_release_notes_versions: [],
};
export const ALL = {
	can_view_hosts: true,
	can_manage_hosts: true,
	can_view_users: true,
	can_manage_users: true,
};
export const USERS = [
	STAFF,
	{
		id: "u-sam",
		username: "sam",
		email: "sam@coastline.example",
		role: "patchmon_msp_client",
		is_active: true,
	},
	{
		id: "u-kit",
		username: "kit",
		email: "kit@provider.example",
		role: "readonly",
		is_active: true,
	},
];
export const ROLES = [
	{ role: "superadmin", can_view_hosts: true },
	{ role: "admin", can_view_hosts: true },
	{
		role: "host_manager",
		can_view_dashboard: true,
		can_view_hosts: true,
		can_manage_hosts: true,
		can_manage_patching: true,
	},
	{ role: "auditor", can_view_reports: true },
];

const client = (id, name, user_count) => ({
	id,
	name,
	host_groups: [],
	host_count: 1,
	user_count,
});
export const clientsAnswer = (over = {}) => ({
	clients: [
		client("c1", "Coastline Cars", 1),
		client("c2", "Brightwell School", 0),
	],
	conflicts: [],
	logins: { state: "ready", message: "" },
	...over,
});

export const SAM_ENTRY = {
	user_id: "u-sam",
	client_id: "c1",
	client_name: "Coastline Cars",
	role: "host_manager",
};
export const unassigned = (id) => ({
	user_id: id,
	client_id: null,
	client_name: null,
	role: null,
});
export const stranger = (id, over = {}) => ({
	id: `u-${id}`,
	username: id,
	email: `${id}@elsewhere.example`,
	role: "patchmon_msp_client",
	is_active: true,
	...over,
});

export const createStaffServer = ({
	permissions = ALL,
	modules = { msp: "active" },
	clients = clientsAnswer(),
	clientUsers = [SAM_ENTRY],
	users = USERS,
	writes = {},
	more = {},
} = {}) => {
	const sent = [];
	const reads = {
		"GET /version/current": { version: "2.2.0" },
		"GET /release-notes/2.2.0": { exists: false },
		"GET /community/links": { links: [] },
		"GET /ws/status/summary": { connected: 1 },
		"GET /settings": {},
		"GET /mcp/status": { configured: false },
		"GET /license/entitlements": { modules },
		"GET /permissions/roles": ROLES,
		"GET /auth/admin/users": { data: users },
		"GET /host-groups": [],
		"GET /msp/clients": clients,
		"GET /msp/client-users": { users: clientUsers },
		...more,
	};
	const server = createMspServer({
		user: STAFF,
		permissions,
		answer: (route, body) => {
			if (route in writes) {
				sent.push([route, body]);
				return writes[route];
			}
			if (/^(POST|PUT|DELETE) \/(msp|auth\/admin\/users)(\/|$)/.test(route)) {
				sent.push([route, body]);
				return { status: 200, data: {} };
			}
			return (
				route in reads && { status: 200, data: structuredClone(reads[route]) }
			);
		},
	});
	return { server, sent };
};

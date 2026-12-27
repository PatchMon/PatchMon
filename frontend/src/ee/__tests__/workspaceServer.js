import { createMspServer } from "./mspServer";

export const STEPS = [
	"role",
	"database",
	"migrations",
	"settings",
	"administrator",
	"open",
];

export const workspace = (over = {}) => ({
	id: "w1",
	name: "Acme Ltd",
	address: "acme.example.com",
	state: "active",
	served: true,
	creation: null,
	administrator: {
		username: "ana",
		email: "ana@acme.example",
		signed_in: false,
	},
	hosts: 12,
	counts: {
		total: 12,
		active_30d: 10,
		outdated: 3,
		security: 1,
		counted_at: "2026-12-26T03:00:00Z",
	},
	connections: { used: 3, limit: 5 },
	size_bytes: 25165824,
	problem: null,
	last_error: null,
	created_at: "2026-12-25T10:00:00Z",
	active_at: "2026-12-25T10:01:00Z",
	suspended_at: null,
	deleted_at: null,
	...over,
});

export const creating = (done, over = {}, creation = {}) =>
	workspace({
		state: "creating",
		served: false,
		hosts: null,
		counts: null,
		active_at: null,
		administrator: {
			username: "ana",
			email: "ana@acme.example",
			signed_in: null,
		},
		creation: {
			steps: STEPS,
			done: STEPS.slice(0, done),
			running: true,
			error: null,
			...creation,
		},
		...over,
	});

export const READY = {
	state: "ready",
	message: "",
	room: 9,
	connections: { needed: 35, allowed: 100 },
};

export const STAFF = {
	id: "u-staff",
	username: "morgan",
	email: "morgan@provider.example",
	role: "superadmin",
	accepted_release_notes_versions: [],
};

const reads = (state) => ({
	"GET /version/current": { version: "2.2.0" },
	"GET /release-notes/2.2.0": { exists: false },
	"GET /community/links": { links: [] },
	"GET /ws/status/summary": { connected: 1 },
	"GET /settings": {},
	"GET /mcp/status": { configured: false },
	"GET /license/entitlements": {
		modules: state.modules,
		...state.entitlements,
	},
	"GET /permissions/roles": [],
	"GET /auth/admin/users": { data: [{ ...STAFF, is_active: true }] },
	"GET /host-groups": [],
	"GET /msp/clients": {
		clients: state.clients,
		conflicts: [],
		logins: { state: state.logins, message: "" },
	},
	"GET /msp/client-users": { users: [] },
});

export const createWorkspaceServer = ({
	workspaces = [workspace()],
	server = READY,
	canManage = true,
	modules = { msp: "active" },
	entitlements = {},
	logins = "ready",
	permissions = {
		can_view_hosts: true,
		can_manage_hosts: true,
		can_view_users: true,
		can_manage_users: true,
	},
	clients = [],
	writes = {},
} = {}) => {
	const sent = [];
	const state = {
		workspaces,
		server,
		canManage,
		modules,
		entitlements: { own_workspaces: workspaces !== null, ...entitlements },
		logins,
		clients,
		writes,
	};
	const ok = (data, status = 200) => ({ status, data });
	const change = (id, over) => {
		state.workspaces = state.workspaces.map((entry) =>
			entry.id === id ? { ...entry, ...over } : entry,
		);
		return ok({ workspace: state.workspaces.find((entry) => entry.id === id) });
	};
	const ACTIONS = {
		suspend: (id) => change(id, { state: "suspended", served: false }),
		resume: (id) => change(id, { state: "active", served: true }),
		release: (id) => change(id, { state: "released" }),
		continue: (id) => ({
			status: 202,
			data: { ...change(id, creating(2)).data, password: "Second-Pass-2" },
		}),
		"first-password": () => ok({ password: "Renewed-Pass-3" }),
	};
	const mock = createMspServer({
		user: STAFF,
		permissions,
		answer: (route, body) => {
			const [method, path] = route.split(" ");
			if (method !== "GET" && path.startsWith("/msp/")) {
				sent.push([route, body]);
			}
			if (route in state.writes) return state.writes[route];
			if (route === "GET /msp/workspaces") {
				return state.workspaces === null
					? { status: 404, data: { code: "not_found", error: "Not found" } }
					: ok({
							server: state.server,
							can_manage: state.canManage,
							workspaces: state.workspaces,
						});
			}
			const [, id, action] =
				path.match(/^\/msp\/workspaces\/([^/]+)(?:\/(.+))?$/) ?? [];
			if (id && method === "GET" && !action) {
				const found = state.workspaces?.find((entry) => entry.id === id);
				return found
					? ok({ workspace: found })
					: {
							status: 404,
							data: {
								code: "workspace_not_found",
								error: "Workspace not found",
							},
						};
			}
			if (id && method === "DELETE") {
				return change(id, { state: "deleted", served: false });
			}
			if (id && method === "POST" && ACTIONS[action])
				return ACTIONS[action](id);
			const known = reads(state);
			return route in known && ok(known[route]);
		},
	});
	return { mock, state, sent };
};

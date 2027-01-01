import api from "./api";

const enc = encodeURIComponent;

export const mcpAPI = {
	getStatus: () => api.get("/mcp/status"),
	listConnections: () => api.get("/mcp/connections"),
	revokeConnection: (id) => api.delete(`/mcp/connections/${enc(id)}`),
	getSettings: () => api.get("/mcp/settings"),
	updateSettings: (body) => api.put("/mcp/settings", body),
	listClients: () => api.get("/mcp/clients"),
	createClient: (body) => api.post("/mcp/clients", body),
	setClientEnabled: (id, enabled) =>
		api.patch(`/mcp/clients/${enc(id)}`, { enabled }),
	getActivity: () => api.get("/mcp/activity"),
	listUserConnections: (userId) =>
		api.get(`/mcp/users/${enc(userId)}/connections`),
	revokeUserConnection: (userId, id) =>
		api.delete(`/mcp/users/${enc(userId)}/connections/${enc(id)}`),
	revokeAllUserConnections: (userId) =>
		api.delete(`/mcp/users/${enc(userId)}/connections`),
};

export const mcpKeys = {
	all: ["mcp"],
	status: ["mcp", "status"],
	connections: ["mcp", "connections"],
	settings: ["mcp", "settings"],
	clients: ["mcp", "clients"],
	activity: ["mcp", "activity"],
	userConnections: (userId) => ["mcp", "users", userId, "connections"],
};

export const MCP_NOT_CONFIGURED = {
	configured: false,
	licensed: false,
	enabled: false,
	patching_write_enabled: false,
	mcp_url: "",
};

export const fetchMcpStatus = () =>
	mcpAPI
		.getStatus()
		.then((res) => res.data)
		.catch((err) => {
			if (err?.response?.status === 404) return MCP_NOT_CONFIGURED;
			throw err;
		});

const SCOPE_LABELS = {
	"hosts:read": "View hosts",
	"packages:read": "View packages",
	"repositories:read": "View repositories",
	"patching:read": "View patching",
	"patching:write": "Run patches",
	offline_access: "Stay connected",
};

export const describeScope = (scope) => SCOPE_LABELS[scope] ?? scope;

const AUDIT_LABELS = {
	grant_created: "Connection approved",
	grant_refreshed: "Connection refreshed",
	grant_revoked: "Connection revoked",
	grant_replay_revoked: "Connection revoked after token reuse",
	client_created: "Client registered",
	client_disabled: "Client disabled",
	client_enabled: "Client enabled",
	settings_changed: "Settings changed",
	user_connections_revoked: "User's connections revoked",
	client_metadata_invalid: "Client metadata became invalid",
	client_metadata_rejected: "Client metadata rejected",
	client_metadata_unreachable: "Client metadata could not be fetched",
	tool_failed: "Tool failed",
};

export const describeAuditEvent = (event) => AUDIT_LABELS[event] ?? event;

const DAY_MS = 24 * 60 * 60 * 1000;

export const recentUnreachableClient = (audit, now = Date.now()) => {
	const approvedSince = new Set();
	for (const row of audit ?? []) {
		if (now - new Date(row.at).getTime() > DAY_MS) return null;
		if (row.event === "client_created") return null;
		if (row.event === "grant_created") approvedSince.add(row.client_id);
		if (
			row.event === "client_metadata_unreachable" &&
			!approvedSince.has(row.client_id)
		) {
			return row;
		}
	}
	return null;
};

const SOURCE_LABELS = {
	environment: "Environment",
	database: "Registered",
	metadata_document: "Metadata document",
};

export const describeClientSource = (source) => SOURCE_LABELS[source] ?? source;

export const apiErrorMessage = (err, fallback) =>
	err?.response?.data?.error || fallback;

export const WORKSPACES_PATH = "/fleet/workspaces";
export const workspacePath = (id) =>
	`${WORKSPACES_PATH}/${encodeURIComponent(id)}`;

export const STEP_LABELS = {
	role: "Create the database user",
	database: "Create the database",
	migrations: "Create the tables",
	settings: "Store the settings",
	administrator: "Create the administrator",
	open: "Open the address",
};

const STATES = {
	running: { label: "Being created", tone: "badge-primary" },
	stopped: { label: "Creation stopped", tone: "badge-warning" },
	active: { label: "Active", tone: "badge-success" },
	upgrading: { label: "Upgrading", tone: "badge-primary" },
	unreachable: { label: "Not reachable", tone: "badge-danger" },
	suspended: { label: "Suspended", tone: "badge-secondary" },
	still_open: { label: "Still open", tone: "badge-danger" },
	deleting: { label: "Not fully deleted", tone: "badge-warning" },
	deleted: { label: "Deleted", tone: "badge-secondary" },
	released: { label: "Deleted, address free", tone: "badge-secondary" },
};

export const conditionOf = ({ state, served, creation, problem }) => {
	if (state === "creating") return creation?.running ? "running" : "stopped";
	if (state === "active" && !served) {
		return problem === "upgrading" ? "upgrading" : "unreachable";
	}
	if (state === "suspended") return served ? "still_open" : "suspended";
	return state;
};

export const stateOf = (workspace) =>
	STATES[conditionOf(workspace)] ?? {
		label: workspace.state,
		tone: "badge-secondary",
	};

const ATTENTION = ["stopped", "unreachable", "still_open", "deleting"];
export const needsAttention = (workspace) =>
	ATTENTION.includes(conditionOf(workspace));

export const isGone = ({ state }) => ["deleted", "released"].includes(state);

const NOTICES = {
	stopped:
		"The creation stopped before the workspace was ready. Nobody can sign in to it. Continue where it stopped, or delete it.",
	unreachable:
		"This workspace should be open, but its address does not answer from it.",
	still_open:
		"This workspace is suspended, but its address still answers. Suspend it again.",
	deleting:
		"The deletion stopped half-way. Delete the workspace again to finish it.",
	deleted:
		"The database is gone. The address stays reserved, because agents of this workspace may still call it.",
};

export const noticeOf = (workspace) => {
	const condition = conditionOf(workspace);
	if (condition === "unreachable" && workspace.last_error) return null;
	return NOTICES[condition] ?? null;
};

// Resuming does not open an address that is listed in CORS_ORIGIN, or a broken database.
export const canResume = (workspace) => {
	const condition = conditionOf(workspace);
	return (
		(condition === "suspended" &&
			workspace.problem !== "address_in_cors_origin") ||
		(condition === "unreachable" && workspace.problem === "not_served")
	);
};

export const connectionsWarning = (server) => {
	const { needed, allowed } = server?.connections ?? {};
	if (!(needed > allowed)) return null;
	return server.state === "full"
		? server.message
		: `This server and its workspaces may open ${needed} database connections, but PostgreSQL allows ${allowed}. Pages can fail when many people work at the same time. Raise max_connections in PostgreSQL.`;
};

const UNITS = ["bytes", "KB", "MB", "GB", "TB"];

export const sizeText = (bytes) => {
	if (bytes == null) return null;
	const step = Math.min(
		UNITS.length - 1,
		bytes > 0 ? Math.floor(Math.log(bytes) / Math.log(1024)) : 0,
	);
	const value = bytes / 1024 ** step;
	return `${value.toFixed(step > 1 && value < 100 ? 1 : 0)} ${UNITS[step]}`;
};

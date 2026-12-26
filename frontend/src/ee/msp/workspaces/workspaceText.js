export const WORKSPACES_PATH = "/settings/clients/workspaces";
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
	unreachable: { label: "Not reachable", tone: "badge-danger" },
	suspended: { label: "Suspended", tone: "badge-secondary" },
	still_open: { label: "Still open", tone: "badge-danger" },
	deleting: { label: "Not fully deleted", tone: "badge-warning" },
	deleted: { label: "Deleted", tone: "badge-secondary" },
	released: { label: "Deleted, address free", tone: "badge-secondary" },
};

export const conditionOf = ({ state, served, creation }) => {
	if (state === "creating") return creation?.running ? "running" : "stopped";
	if (state === "active") return served ? "active" : "unreachable";
	if (state === "suspended") return served ? "still_open" : "suspended";
	return state;
};

export const stateOf = (workspace) =>
	STATES[conditionOf(workspace)] ?? {
		label: workspace.state,
		tone: "badge-secondary",
	};

export const isGone = ({ state }) => ["deleted", "released"].includes(state);

const NOTICES = {
	stopped:
		"The creation stopped before the workspace was ready. Nobody can sign in to it. Continue where it stopped, or delete it.",
	unreachable:
		"This workspace should be open, but its address does not answer from it. Open it again. If that does not help, look in the server log.",
	still_open:
		"This workspace is suspended, but its address still answers. Suspend it again.",
	deleting:
		"The deletion stopped half-way. Delete the workspace again to finish it.",
	deleted:
		"The database is gone. The address stays reserved, because agents of this workspace may still call it.",
};

export const noticeOf = (workspace) => NOTICES[conditionOf(workspace)] ?? null;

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

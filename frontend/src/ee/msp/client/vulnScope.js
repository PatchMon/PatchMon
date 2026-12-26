export const hideHostLimits = (rows) =>
	rows.map((row) => ({ ...row, limit_reason: null, limit_value: null }));

export const hideHostLimit = (view) =>
	view && { ...view, host: hideHostLimits([view.host ?? {}])[0] };

// The server hides accounts on the host from client users, so an empty list would read as "none found".
export const isClientFinding = (kind) => kind.id !== "user";

export const isClientInventory = (section) =>
	!["users", "unmanaged"].includes(section.id);

export const hasFailedChecks = (view) =>
	view?.collector_errors === true || view?.collector_errors?.length > 0;

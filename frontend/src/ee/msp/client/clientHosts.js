const CLOSED_COLUMNS = new Set([
	"select",
	"notes",
	"integrations",
	"ssg_version",
	"config_version",
	"auto_update",
]);

export const isClientHostColumn = (column) => !CLOSED_COLUMNS.has(column.id);

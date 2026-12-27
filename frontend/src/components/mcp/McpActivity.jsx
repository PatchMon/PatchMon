import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, History, RefreshCw } from "lucide-react";
import { Link } from "react-router-dom";
import { mcpActivityQuery } from "../../queries/pageQueries";
import { formatDate } from "../../utils/api";
import { describeAuditEvent } from "../../utils/mcpApi";
import McpDataTable from "./McpDataTable";

const MUTED = "text-secondary-500 dark:text-secondary-400";
const LINK =
	"text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 hover:underline";

const userName = (row) => {
	if (row.username) return row.username;
	return (
		<span className={MUTED}>{row.user_id ? "Unknown user" : "System"}</span>
	);
};

const clientName = (row) =>
	row.client_name || row.client_id || <span className={MUTED}>-</span>;

const humanise = (value) =>
	value ? (
		value.charAt(0).toUpperCase() + value.slice(1).replace(/_/g, " ")
	) : (
		<span className={MUTED}>-</span>
	);

const PACKAGE_PREVIEW = 3;

const packageList = (packages) => {
	if (!packages?.length) return <span className={MUTED}>-</span>;
	const shown = packages.slice(0, PACKAGE_PREVIEW).join(", ");
	const extra = packages.length - PACKAGE_PREVIEW;
	return (
		<span title={packages.join(", ")} className="font-mono text-xs">
			{shown}
			{extra > 0 && ` and ${extra} more`}
		</span>
	);
};

const at = {
	key: "at",
	label: "Time",
	nowrap: true,
	render: (r) => formatDate(r.at),
};
const user = { key: "user", label: "User", render: userName };
const client = { key: "client", label: "Client", render: clientName };

const EVENT_COLUMNS = [
	at,
	user,
	client,
	{
		key: "tool",
		label: "Tool",
		render: (r) => <span className="font-mono text-xs">{r.tool}</span>,
	},
	{
		key: "allowed",
		label: "Result",
		nowrap: true,
		render: (r) =>
			r.allowed ? (
				<span className="badge-success">Allowed</span>
			) : (
				<span className="badge-danger">Refused</span>
			),
	},
];

const PATCH_COLUMNS = [
	at,
	user,
	client,
	{
		key: "host",
		label: "Host",
		render: (r) =>
			r.host_id ? (
				<Link to={`/hosts/${encodeURIComponent(r.host_id)}`} className={LINK}>
					{r.host_name || "Unknown host"}
				</Link>
			) : (
				<span className={MUTED}>-</span>
			),
	},
	{
		key: "packages",
		label: "Packages",
		wide: true,
		render: (r) => packageList(r.packages),
	},
	{ key: "state", label: "Submission", render: (r) => humanise(r.state) },
	{
		key: "run",
		label: "Run",
		render: (r) =>
			r.run_id ? (
				<Link
					to={`/patching/runs/${encodeURIComponent(r.run_id)}`}
					className={LINK}
				>
					{r.run_status ? humanise(r.run_status) : "View run"}
				</Link>
			) : (
				humanise(r.run_status)
			),
	},
];

const AUDIT_COLUMNS = [
	at,
	user,
	client,
	{
		key: "event",
		label: "Event",
		render: (r) => describeAuditEvent(r.event),
	},
	{
		key: "detail",
		label: "Detail",
		wide: true,
		render: (r) => r.detail || <span className={MUTED}>-</span>,
	},
];

const rowKey = (prefix) => (row, index) => `${prefix}-${row.at}-${index}`;

const Section = ({ title, description, columns, rows, keyPrefix, empty }) => (
	<section className="flex flex-col gap-3">
		<div>
			<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
				{title}
			</h3>
			<p className={`text-sm ${MUTED}`}>{description}</p>
		</div>
		{rows?.length ? (
			<McpDataTable
				columns={columns}
				rows={rows}
				rowKey={rowKey(keyPrefix)}
				label={title}
			/>
		) : (
			<div className="text-center py-8">
				<History className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
				<p className="text-secondary-500 dark:text-white">{empty}</p>
			</div>
		)}
	</section>
);

const McpActivity = () => {
	const { data, isLoading, isError, refetch } = useQuery(mcpActivityQuery);

	if (isLoading) {
		return (
			<div className="flex items-center justify-center h-64">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	}

	if (isError && !data) {
		return (
			<div className="bg-danger-50 dark:bg-danger-900/30 border border-danger-200 dark:border-danger-700 rounded-md p-4 flex">
				<AlertTriangle className="h-5 w-5 text-danger-400 flex-shrink-0" />
				<div className="ml-3">
					<p className="text-sm font-medium text-danger-800 dark:text-danger-200">
						Unable to load activity
					</p>
					<button
						type="button"
						onClick={() => refetch()}
						className="mt-2 btn-danger text-xs min-h-[44px] md:min-h-0"
					>
						Try again
					</button>
				</div>
			</div>
		);
	}

	return (
		<div className="flex flex-col gap-8">
			<Section
				title="Tool calls"
				description="The latest 200 permission checks. Allowed means the check passed, not that the tool succeeded. Arguments and results are not recorded."
				columns={EVENT_COLUMNS}
				rows={data?.events}
				keyPrefix="event"
				empty="No tool calls yet"
			/>
			<Section
				title="Patch requests"
				description="The latest 200 patch previews and submissions. Submission shows whether the request was sent; the run shows what the agent did."
				columns={PATCH_COLUMNS}
				rows={data?.patch_requests}
				keyPrefix="patch"
				empty="No patch requests yet"
			/>
			<Section
				title="Audit log"
				description="The latest 200 changes to connections, clients and settings."
				columns={AUDIT_COLUMNS}
				rows={data?.audit}
				keyPrefix="audit"
				empty="No audit entries yet"
			/>
		</div>
	);
};

export default McpActivity;

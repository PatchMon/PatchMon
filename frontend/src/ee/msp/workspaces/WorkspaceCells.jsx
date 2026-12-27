import { Link } from "react-router-dom";
import { formatDate, formatRelativeTime } from "../../../utils/api";
import { OUTLINE } from "../fleet/ClientActions";
import { Count, MUTED } from "../fleet/fleetCells";
import PlaceBadge from "../fleet/PlaceBadge";
import StateBadge from "./StateBadge";
import { sizeText, workspacePath } from "./workspaceText";

export const WorkspaceName = ({ client }) => (
	<div className="flex min-w-0 flex-col gap-1">
		<Link
			to={workspacePath(client.id)}
			className="inline-flex min-h-[44px] min-w-0 items-center font-medium text-secondary-900 [overflow-wrap:anywhere] hover:text-primary-600 dark:text-white dark:hover:text-primary-400 md:min-h-0"
		>
			{client.name}
		</Link>
		<p className={`${MUTED} [overflow-wrap:anywhere]`}>{client.address}</p>
		<PlaceBadge place="own_workspace" />
	</div>
);

export const WorkspaceStatus = ({ client }) => (
	<div className="flex flex-col items-start gap-1">
		<StateBadge workspace={client} />
		{client.administrator.signed_in === false && (
			<p className={MUTED}>Nobody has signed in yet</p>
		)}
	</div>
);

export const WorkspaceHosts = ({ client: { counts } }) => (
	<>
		<Count value={counts?.total} />
		{counts?.active_30d != null && (
			<span className={`${MUTED} block whitespace-nowrap`}>
				{counts.active_30d} in 30 days
			</span>
		)}
	</>
);

export const WorkspaceCounted = ({ client }) => {
	const at = client.counts?.counted_at;
	const size = sizeText(client.size_bytes);
	return (
		<>
			{at ? (
				<span title={formatDate(at)}>Counted {formatRelativeTime(at)}</span>
			) : (
				"Not counted yet"
			)}
			{size && <p className={MUTED}>Database: {size}</p>}
		</>
	);
};

export const WorkspaceActions = ({ client }) => (
	<Link
		to={workspacePath(client.id)}
		aria-label={`Manage ${client.name}`}
		className={`${OUTLINE} w-fit`}
	>
		Manage
	</Link>
);

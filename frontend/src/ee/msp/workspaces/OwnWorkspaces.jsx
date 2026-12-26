import { AlertTriangle, ChevronDown } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router-dom";
import ErrorPanel from "../../../components/ErrorPanel";
import TableShell from "../../../components/ui/TableShell";
import {
	TABLE_CLASS,
	TBODY_CLASS,
	TD_CLASS,
	TH_CLASS,
	THEAD_CLASS,
} from "../vulnParts";
import StateBadge from "./StateBadge";
import { useWorkspaces } from "./useWorkspaces";
import {
	connectionsWarning,
	isGone,
	sizeText,
	workspacePath,
} from "./workspaceText";

const NameLink = ({ workspace }) => (
	<Link
		to={workspacePath(workspace.id)}
		className="inline-flex min-h-[44px] items-center font-medium text-primary-600 hover:underline dark:text-primary-400 md:min-h-0"
	>
		{workspace.name}
	</Link>
);

const Rows = ({ workspaces }) => (
	<>
		<TableShell className="hidden md:block">
			<table className={TABLE_CLASS}>
				<thead className={THEAD_CLASS}>
					<tr>
						<th className={TH_CLASS}>Client</th>
						<th className={TH_CLASS}>Address</th>
						<th className={TH_CLASS}>State</th>
						<th className={TH_CLASS}>Hosts</th>
						<th className={TH_CLASS}>Database</th>
					</tr>
				</thead>
				<tbody className={TBODY_CLASS}>
					{workspaces.map((workspace) => (
						<tr key={workspace.id} className="row-hover">
							<td className={TD_CLASS}>
								<NameLink workspace={workspace} />
							</td>
							<td className={`${TD_CLASS} [overflow-wrap:anywhere]`}>
								{workspace.address}
							</td>
							<td className={TD_CLASS}>
								<StateBadge workspace={workspace} />
							</td>
							<td className={`${TD_CLASS} tabular-nums`}>
								{workspace.hosts ?? "-"}
							</td>
							<td className={`${TD_CLASS} whitespace-nowrap tabular-nums`}>
								{sizeText(workspace.size_bytes) ?? "-"}
							</td>
						</tr>
					))}
				</tbody>
			</table>
		</TableShell>
		<ul className="space-y-3 md:hidden" data-glass-table>
			{workspaces.map((workspace) => (
				<li key={workspace.id} className="card space-y-1 p-4">
					<div className="flex items-center justify-between gap-2">
						<NameLink workspace={workspace} />
						<StateBadge workspace={workspace} />
					</div>
					<p className="text-sm text-secondary-600 [overflow-wrap:anywhere] dark:text-secondary-300">
						{workspace.address}
					</p>
					{workspace.hosts != null && (
						<p className="text-xs text-secondary-500 dark:text-secondary-400">
							{workspace.hosts} {workspace.hosts === 1 ? "host" : "hosts"}
						</p>
					)}
				</li>
			))}
		</ul>
	</>
);

const Warning = ({ children }) => (
	<p className="flex items-start gap-2 text-sm text-warning-700 dark:text-warning-300">
		<AlertTriangle
			className="mt-0.5 h-4 w-4 flex-shrink-0"
			aria-hidden="true"
		/>
		<span>{children}</span>
	</p>
);

const OwnWorkspaces = () => {
	const { available, canManage, server, workspaces, error, refetch } =
		useWorkspaces();
	const overloaded = connectionsWarning(server);
	const [showGone, setShowGone] = useState(false);

	if (error && !available) {
		return (
			<ErrorPanel
				title="Could not load the own workspaces"
				error={error}
				onRetry={refetch}
			/>
		);
	}
	if (workspaces.length === 0) return null;
	const current = workspaces.filter((workspace) => !isGone(workspace));
	const gone = workspaces.filter(isGone);

	return (
		<section
			aria-labelledby="own-workspaces"
			className="card flex flex-col gap-4 p-4 sm:p-6"
		>
			<div>
				<h2
					id="own-workspaces"
					className="text-base font-medium text-secondary-900 dark:text-white"
				>
					Own workspaces
				</h2>
				<p className="mt-1 text-sm text-secondary-600 dark:text-secondary-300">
					Each of these clients has its own address, database, users and
					settings on this server.
				</p>
			</div>
			{canManage && overloaded && <Warning>{overloaded}</Warning>}
			{canManage && current.length > 0 && (
				<Warning>
					Check your backup: it has to cover every database on this database
					server, not only PatchMon's own, and the .env file. Without them a
					workspace cannot be restored.
				</Warning>
			)}
			{current.length > 0 && <Rows workspaces={current} />}
			{gone.length > 0 && (
				<div className="flex flex-col gap-3">
					<button
						type="button"
						onClick={() => setShowGone((shown) => !shown)}
						aria-expanded={showGone}
						className="inline-flex min-h-[44px] items-center gap-2 self-start text-sm text-secondary-600 hover:text-secondary-900 dark:text-secondary-300 dark:hover:text-white md:min-h-0"
					>
						<ChevronDown
							className={`h-4 w-4 transition-transform motion-reduce:transition-none ${showGone ? "" : "-rotate-90"}`}
							aria-hidden="true"
						/>
						Deleted workspaces ({gone.length})
					</button>
					{showGone && <Rows workspaces={gone} />}
				</div>
			)}
		</section>
	);
};

export default OwnWorkspaces;

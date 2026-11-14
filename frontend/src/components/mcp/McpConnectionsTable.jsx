import { Unlink } from "lucide-react";
import { formatDate, formatRelativeTime } from "../../utils/api";
import { describeScope } from "../../utils/mcpApi";
import TableShell from "../ui/TableShell";

const TH =
	"px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap";
const TD = "px-3 sm:px-4 py-2 text-sm text-secondary-900 dark:text-white";
const MUTED = "text-secondary-500 dark:text-secondary-400";

export const ScopeList = ({ scopes }) => {
	if (!scopes?.length) return <span className={MUTED}>No permissions</span>;
	return (
		<ul className="flex flex-wrap gap-1">
			{scopes.map((scope) => (
				<li key={scope}>
					<span
						className={
							scope.endsWith(":write") ? "badge-warning" : "badge-secondary"
						}
						title={scope}
					>
						{describeScope(scope)}
					</span>
				</li>
			))}
		</ul>
	);
};

const lastUsed = (value) =>
	value ? (
		<span title={formatDate(value)}>{formatRelativeTime(value)}</span>
	) : (
		<span className={MUTED}>Never</span>
	);

const McpConnectionsTable = ({ connections, onRevoke, label }) => (
	<div className="flex flex-col gap-3">
		<div className="md:hidden flex flex-col gap-3">
			{connections.map((c) => (
				<div
					key={c.id}
					className="border border-secondary-200 dark:border-secondary-600 rounded-lg p-3 flex flex-col gap-2"
				>
					<p className="text-sm font-medium text-secondary-900 dark:text-white [overflow-wrap:anywhere]">
						{c.client_name || c.client_id}
					</p>
					<ScopeList scopes={c.scopes} />
					<dl className="grid grid-cols-2 gap-2 text-sm">
						<div>
							<dt className={MUTED}>Connected</dt>
							<dd className="text-secondary-900 dark:text-white">
								{formatDate(c.created_at)}
							</dd>
						</div>
						<div>
							<dt className={MUTED}>Last used</dt>
							<dd className="text-secondary-900 dark:text-white">
								{lastUsed(c.last_used_at)}
							</dd>
						</div>
						<div className="col-span-2">
							<dt className={MUTED}>Expires</dt>
							<dd className="text-secondary-900 dark:text-white">
								{formatDate(c.expires_at)}
							</dd>
						</div>
					</dl>
					<button
						type="button"
						onClick={() => onRevoke(c)}
						aria-label={`Revoke ${c.client_name || c.client_id}`}
						className="btn-outline min-h-[44px] flex items-center justify-center gap-2 text-danger-600 dark:text-danger-400"
					>
						<Unlink className="h-4 w-4" />
						Revoke
					</button>
				</div>
			))}
		</div>
		<TableShell className="hidden md:block">
			<table
				className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600"
				aria-label={label}
			>
				<thead className="bg-secondary-50 dark:bg-secondary-700">
					<tr>
						<th scope="col" className={TH}>
							Application
						</th>
						<th scope="col" className={TH}>
							Permissions
						</th>
						<th scope="col" className={TH}>
							Connected
						</th>
						<th scope="col" className={TH}>
							Last used
						</th>
						<th scope="col" className={TH}>
							Expires
						</th>
						<th scope="col" className={TH}>
							<span className="sr-only">Actions</span>
						</th>
					</tr>
				</thead>
				<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
					{connections.map((c) => (
						<tr
							key={c.id}
							className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors"
						>
							<td className={`${TD} font-medium`}>
								{c.client_name || c.client_id}
							</td>
							<td className={TD}>
								<ScopeList scopes={c.scopes} />
							</td>
							<td className={`${TD} xl:whitespace-nowrap`}>
								{formatDate(c.created_at)}
							</td>
							<td className={`${TD} whitespace-nowrap`}>
								{lastUsed(c.last_used_at)}
							</td>
							<td className={`${TD} xl:whitespace-nowrap`}>
								{formatDate(c.expires_at)}
							</td>
							<td className={`${TD} text-right`}>
								<button
									type="button"
									onClick={() => onRevoke(c)}
									aria-label={`Revoke ${c.client_name || c.client_id}`}
									className="inline-flex items-center gap-1.5 px-2 py-1 rounded-md text-sm font-medium text-danger-600 hover:text-danger-700 hover:bg-danger-50 dark:text-danger-400 dark:hover:text-danger-300 dark:hover:bg-danger-900/30"
								>
									<Unlink className="h-4 w-4" />
									Revoke
								</button>
							</td>
						</tr>
					))}
				</tbody>
			</table>
		</TableShell>
	</div>
);

export default McpConnectionsTable;

import { ChevronDown } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router-dom";
import FleetNotice from "../fleet/FleetNotice";
import StateBadge from "./StateBadge";
import { connectionsWarning, workspacePath } from "./workspaceText";

export const WorkspaceWarnings = ({ own }) => {
	const overloaded = connectionsWarning(own.server);
	if (!own.canManage || own.current.length === 0) return null;
	return (
		<>
			{overloaded && <FleetNotice>{overloaded}</FleetNotice>}
			<FleetNotice tone="info">
				Own workspaces: your backup has to cover every database on this database
				server, not only PatchMon's own, and the .env file. Without them a
				workspace cannot be restored.
			</FleetNotice>
		</>
	);
};

export const DeletedWorkspaces = ({ workspaces }) => {
	const [open, setOpen] = useState(false);
	if (workspaces.length === 0) return null;
	return (
		<section className="flex flex-col gap-3">
			<button
				type="button"
				onClick={() => setOpen((shown) => !shown)}
				aria-expanded={open}
				className="inline-flex min-h-[44px] items-center gap-2 self-start text-sm text-secondary-600 hover:text-secondary-900 dark:text-secondary-300 dark:hover:text-white md:min-h-0"
			>
				<ChevronDown
					className={`h-4 w-4 transition-transform motion-reduce:transition-none ${open ? "" : "-rotate-90"}`}
					aria-hidden="true"
				/>
				Deleted workspaces ({workspaces.length})
			</button>
			{open && (
				<ul className="card divide-y divide-secondary-200 px-4 dark:divide-secondary-600">
					{workspaces.map((workspace) => (
						<li
							key={workspace.id}
							className="flex flex-wrap items-center gap-x-4 gap-y-1 py-2 text-sm"
						>
							<Link
								to={workspacePath(workspace.id)}
								className="inline-flex min-h-[44px] items-center font-medium text-primary-600 hover:underline dark:text-primary-400 md:min-h-0"
							>
								{workspace.name}
							</Link>
							<span className="text-secondary-600 [overflow-wrap:anywhere] dark:text-secondary-300">
								{workspace.address}
							</span>
							<StateBadge workspace={workspace} />
						</li>
					))}
				</ul>
			)}
		</section>
	);
};

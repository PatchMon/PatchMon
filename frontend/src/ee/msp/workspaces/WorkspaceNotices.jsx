import { ChevronDown } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router-dom";
import { useAuth } from "../../../contexts/AuthContext";
import FleetNotice from "../fleet/FleetNotice";
import StateBadge from "./StateBadge";
import { connectionsWarning, workspacePath } from "./workspaceText";

export const WorkspaceWarnings = ({ own }) => {
	const overloaded = connectionsWarning(own.server);
	if (!own.canManage || own.current.length === 0) return null;
	return overloaded && <FleetNotice>{overloaded}</FleetNotice>;
};

const Command = ({ children }) => (
	<code className="font-mono [overflow-wrap:anywhere]">{children}</code>
);

const NEEDS = {
	restart: (
		<>
			<p className="font-medium">
				Restart this server once to use own workspaces.
			</p>
			<p>
				Your licence includes them, but they switch on only when PatchMon
				starts. Run this where PatchMon is installed:{" "}
				<Command>docker compose restart server</Command>
			</p>
		</>
	),
	licence_ended: (
		<>
			<p className="font-medium">
				Own workspaces are off because your licence has ended.
			</p>
			<p>
				Once it is active again, run this where PatchMon is installed:{" "}
				<Command>docker compose restart server</Command>
			</p>
		</>
	),
	clock: (
		<>
			<p className="font-medium">
				Own workspaces are off because the clock of this server is wrong.
			</p>
			<p>
				Correct the clock, then run this where PatchMon is installed:{" "}
				<Command>docker compose restart server</Command>
			</p>
		</>
	),
	cors_origin: (
		<>
			<p className="font-medium">
				Own workspaces stay off because CORS_ORIGIN is *.
			</p>
			<p>
				Your licence includes them, but with * every unknown address would open
				this PatchMon. Set CORS_ORIGIN to every address you open this PatchMon
				at, for example https://patchmon.example.com. Then run{" "}
				<Command>docker compose up -d --force-recreate server</Command>
			</p>
		</>
	),
};

export const WorkspacesNeed = () => {
	const need = useAuth().entitlements?.own_workspaces_need;
	if (!Object.hasOwn(NEEDS, need ?? "")) return null;
	return (
		<FleetNotice tone="info">
			{NEEDS[need]}
			<p className="mt-1">
				If you don't want own workspaces, set{" "}
				<Command>MSP_WORKSPACES_ENABLED=false</Command> in .env and run{" "}
				<Command>docker compose up -d</Command>
			</p>
		</FleetNotice>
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

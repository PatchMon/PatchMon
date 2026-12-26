import { ChevronDown } from "lucide-react";
import Tooltip from "../../../components/ui/Tooltip";
import { DANGER, OFF, OUTLINE } from "./ClientActions";
import { Count, MUTED } from "./fleetCells";
import PlaceBadge from "./PlaceBadge";

const plural = (n, one) => `${n} ${one}${n === 1 ? "" : "s"}`;

export const SharedName = ({ client, open, onToggle }) => (
	<div className="flex min-w-0 flex-col gap-1">
		<button
			type="button"
			onClick={() => onToggle(client.id)}
			aria-expanded={open}
			className="inline-flex min-h-[44px] min-w-0 items-center gap-1 text-left font-medium text-secondary-900 hover:text-primary-600 dark:text-white dark:hover:text-primary-400 md:min-h-0"
		>
			<ChevronDown
				className={`h-4 w-4 flex-shrink-0 text-secondary-400 transition-transform motion-reduce:transition-none ${open ? "" : "-rotate-90"}`}
				aria-hidden="true"
			/>
			<span className="min-w-0 [overflow-wrap:anywhere]">{client.name}</span>
		</button>
		<PlaceBadge place="shared" />
	</div>
);

export const SharedStatus = ({ client }) => (
	<div className="flex flex-col items-start gap-1">
		<span>{plural(client.user_count, "user")}</span>
		{client.conflict_count > 0 && (
			<span className="text-xs text-warning-700 dark:text-warning-300">
				{plural(client.conflict_count, "host")} not shown, also in another
				client's groups
			</span>
		)}
	</div>
);

export const SharedHosts = ({ client }) => (
	<>
		<Count value={client.host_count} />
		{client.active_30d != null && (
			<span className={`${MUTED} block whitespace-nowrap`}>
				{client.active_30d} in 30 days
			</span>
		)}
	</>
);

export const SharedGroups = ({ client }) => {
	const names = client.host_groups.map(({ name }) => name);
	return (
		<span className="[overflow-wrap:anywhere]">
			{names.slice(0, 3).join(", ") || "No host groups"}
			{names.length > 3 && ` and ${names.length - 3} more`}
		</span>
	);
};

const deleteBlock = (users, canMove) =>
	canMove
		? `Move its ${plural(users, "user")} or make them internal first`
		: `Make its ${plural(users, "user")} internal first`;

export const SharedActions = ({ client, access, onEdit, onDelete }) => {
	if (!access.canDelete) return null;
	const blocked =
		client.user_count > 0
			? deleteBlock(client.user_count, access.canEdit)
			: null;
	const remove = (
		<button
			type="button"
			onClick={() => onDelete(client)}
			disabled={Boolean(blocked)}
			aria-label={
				blocked
					? `Delete ${client.name} (unavailable: ${blocked.toLowerCase()})`
					: `Delete ${client.name}`
			}
			className={`${DANGER} ${OFF}`}
		>
			Delete
		</button>
	);
	return (
		<div className="flex flex-wrap items-center gap-2">
			{access.canEdit && (
				<button
					type="button"
					onClick={() => onEdit(client)}
					aria-label={`Edit ${client.name}`}
					className={OUTLINE}
				>
					Edit
				</button>
			)}
			{blocked ? (
				<Tooltip content={blocked} variant="label">
					<span className="inline-flex">{remove}</span>
				</Tooltip>
			) : (
				remove
			)}
		</div>
	);
};

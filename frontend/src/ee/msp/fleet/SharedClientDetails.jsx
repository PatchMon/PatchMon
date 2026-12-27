import { useQuery } from "@tanstack/react-query";
import { UserPlus, Users } from "lucide-react";
import { Link } from "react-router-dom";
import LoadError from "../../../components/LoadError";
import { humaniseIdentifier } from "../../../utils/humanise";
import { failedUnknown } from "../../../utils/loadErrors";
import { MAY_ACT_LABEL } from "../manage/MayActField";
import { mspClientUsersQuery, usersQuery } from "../mspApi";
import { MUTED } from "./fleetCells";
import {
	addUserToClient,
	OUTSIDE_WINDOW_LABEL,
	usersOfClient,
} from "./sharedClients";

const LINK = "btn-outline min-h-[44px] w-fit gap-2 md:min-h-0";
const TITLE = "text-sm font-medium text-secondary-900 dark:text-white";

const ClientPeople = ({ client }) => {
	const peopleQuery = useQuery(mspClientUsersQuery);
	const { data: entries, isPending } = peopleQuery;
	const { data: accounts } = useQuery(usersQuery);
	const people = (entries ?? [])
		.filter((entry) => entry.client_id === client.id)
		.map((entry) => ({
			...entry,
			account: accounts?.find(({ id }) => id === entry.user_id),
		}));
	if (failedUnknown(peopleQuery)) {
		return <LoadError query={peopleQuery} what="the users" compact />;
	}
	if (people.length === 0) {
		return (
			<p className={MUTED}>
				{isPending ? "Loading users..." : "This client has no users yet."}
			</p>
		);
	}
	return (
		<ul className="max-h-72 divide-y divide-secondary-200 overflow-auto dark:divide-secondary-600">
			{people.map(({ user_id: id, account, role, may_act: mayAct }) => (
				<li
					key={id}
					className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 text-sm"
				>
					<div className="w-full min-w-0 sm:w-auto sm:flex-1">
						<p className="truncate text-secondary-900 dark:text-white">
							{account?.username ?? id}
						</p>
						<p className={`truncate ${MUTED}`}>{account?.email}</p>
					</div>
					{account?.is_active === false && (
						<span className="badge-secondary">Inactive</span>
					)}
					{mayAct && <span className="badge-secondary">{MAY_ACT_LABEL}</span>}
					<span className="badge-secondary">{humaniseIdentifier(role)}</span>
				</li>
			))}
		</ul>
	);
};

const HiddenHosts = ({ client, conflicts }) => {
	const mine = conflicts.filter(({ clients }) => clients.includes(client.name));
	if (mine.length === 0) return null;
	return (
		<div>
			<h3 className={TITLE}>Hosts this client cannot see</h3>
			<p className={MUTED}>
				They are in the groups of another client too, so neither sees them.
			</p>
			<ul className="mt-1 max-h-48 overflow-auto text-sm text-secondary-900 dark:text-white">
				{mine.map((host) => (
					<li key={host.host_id} className="[overflow-wrap:anywhere]">
						<Link to={`/hosts/${host.host_id}`} className="underline">
							{host.friendly_name}
						</Link>
						, also in{" "}
						{host.clients.filter((name) => name !== client.name).join(", ")}
					</li>
				))}
			</ul>
		</div>
	);
};

const SharedClientDetails = ({ client, conflicts, canAddUsers }) => (
	<div className="flex flex-col gap-4">
		<div>
			<h3 className={TITLE}>Host groups</h3>
			{client.host_groups.length === 0 ? (
				<p className={MUTED}>None, so its users see no hosts.</p>
			) : (
				<ul className="mt-1 flex flex-wrap gap-2">
					{client.host_groups.map(({ id, name }) => (
						<li
							key={id}
							className="badge-secondary max-w-full [overflow-wrap:anywhere]"
						>
							{name}
						</li>
					))}
				</ul>
			)}
		</div>
		<div>
			<h3 className={TITLE}>{OUTSIDE_WINDOW_LABEL}</h3>
			<p className={MUTED}>{client.act_outside_window ? "Yes" : "No"}</p>
		</div>
		<HiddenHosts client={client} conflicts={conflicts} />
		<div className="flex flex-col gap-2">
			<h3 className={TITLE}>Users</h3>
			<ClientPeople client={client} />
			<div className="flex flex-wrap gap-2">
				<Link to={usersOfClient(client.id)} className={LINK}>
					<Users className="h-4 w-4" aria-hidden="true" />
					Open in Users
				</Link>
				{canAddUsers && (
					<Link to={addUserToClient(client.id)} className={LINK}>
						<UserPlus className="h-4 w-4" aria-hidden="true" />
						Add user
					</Link>
				)}
			</div>
		</div>
	</div>
);

export default SharedClientDetails;

import { useQuery } from "@tanstack/react-query";
import { Edit, UserCog, UserPlus } from "lucide-react";
import { useNavigate } from "react-router-dom";
import { humaniseIdentifier } from "../../../utils/humanise";
import { mspClientUsersQuery, usersQuery } from "../mspApi";
import { MAY_ACT_LABEL, MAY_ACT_TEXT } from "./MayActField";
import MayActSwitch from "./MayActSwitch";

const ClientUsers = ({
	client,
	canAdd,
	canEdit,
	canRelease,
	onAdd,
	onEdit,
	onRelease,
}) => {
	const navigate = useNavigate();
	const { data: entries, isPending } = useQuery(mspClientUsersQuery);
	const { data: users } = useQuery(usersQuery);
	const rows = (entries ?? [])
		.filter((entry) => entry.client_id === client.id)
		.map((entry) => ({
			...(users?.find((user) => user.id === entry.user_id) ?? {
				username: entry.user_id,
			}),
			id: entry.user_id,
			clientRole: entry.role,
			mayAct: entry.may_act === true,
		}));
	const accountDetails = (user) =>
		navigate(`/settings/users?search=${encodeURIComponent(user.username)}`);

	return (
		<div className="flex flex-col gap-3">
			{rows.length === 0 ? (
				<p className="text-sm text-secondary-500 dark:text-secondary-400">
					{isPending ? "Loading users..." : "This client has no users yet."}
				</p>
			) : (
				<>
					<ul className="divide-y divide-secondary-200 dark:divide-secondary-600">
						{rows.map((user) => (
							<li
								key={user.id}
								className="flex flex-wrap items-center gap-x-4 gap-y-1 py-2 text-sm"
							>
								<div className="w-full min-w-0 sm:w-auto sm:flex-1">
									<p className="truncate font-medium text-secondary-900 dark:text-white">
										{user.username}
									</p>
									<p className="truncate text-xs text-secondary-500 dark:text-secondary-400">
										{user.email}
									</p>
								</div>
								{user.is_active === false && (
									<span className="badge-secondary">Inactive</span>
								)}
								<span className="badge-secondary">
									{humaniseIdentifier(user.clientRole)}
								</span>
								{canEdit ? (
									<MayActSwitch user={user} clientId={client.id} />
								) : (
									user.mayAct && (
										<span className="badge-secondary">{MAY_ACT_LABEL}</span>
									)
								)}
								{canEdit && (
									<button
										type="button"
										onClick={() => onEdit(user, accountDetails)}
										aria-label={`Edit ${user.username}`}
										className="inline-flex min-h-[44px] min-w-[44px] items-center justify-center rounded-md text-secondary-500 hover:bg-secondary-100 hover:text-secondary-900 dark:text-secondary-300 dark:hover:bg-secondary-700 dark:hover:text-white md:h-8 md:min-h-0 md:w-8 md:min-w-0"
									>
										<Edit className="h-4 w-4" />
									</button>
								)}
								{canRelease && !canEdit && (
									<button
										type="button"
										onClick={() => onRelease(user)}
										aria-label={`Make ${user.username} staff`}
										className="btn-outline min-h-[44px] gap-2 md:min-h-0"
									>
										<UserCog className="h-4 w-4" />
										Make staff
									</button>
								)}
							</li>
						))}
					</ul>
					<p className="text-xs text-secondary-500 dark:text-secondary-400">
						<span className="font-medium">{MAY_ACT_LABEL}:</span> {MAY_ACT_TEXT}
					</p>
				</>
			)}
			{canAdd && (
				<button
					type="button"
					onClick={() => onAdd(client)}
					className="btn-outline min-h-[44px] w-fit gap-2 md:min-h-0"
				>
					<UserPlus className="h-4 w-4" />
					Add user
				</button>
			)}
		</div>
	);
};

export default ClientUsers;

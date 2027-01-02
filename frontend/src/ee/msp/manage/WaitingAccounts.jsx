import { useQuery } from "@tanstack/react-query";
import { UserPlus } from "lucide-react";
import { useId, useState } from "react";
import { mspClientUsersQuery, usersQuery } from "../mspApi";
import { useClientsAccess } from "../useClientsAccess";
import EditClientUserModal from "./EditClientUserModal";
import MakeStaffModal from "./MakeStaffModal";
import { useHasClients } from "./useClientDirectory";

const WaitingAccounts = () => {
	const titleId = useId();
	const { canManage, canRelease, licensed } = useClientsAccess();
	const hasClients = useHasClients();
	const { data: entries } = useQuery(mspClientUsersQuery);
	const { data: users } = useQuery(usersQuery);
	const [modal, setModal] = useState(null);
	const close = () => setModal(null);

	const ids = new Set(
		entries?.filter((entry) => !entry.client_id).map((entry) => entry.user_id),
	);
	const waiting = (users ?? []).filter(
		(user) => ids.has(user.id) && user.is_active !== false,
	);

	return (
		<>
			{waiting.length > 0 && (
				<section
					aria-labelledby={titleId}
					className="rounded-md border border-warning-200 bg-warning-50 p-4 text-sm text-warning-800 dark:border-warning-700 dark:bg-warning-900/30 dark:text-warning-200"
				>
					<div className="flex items-start gap-3">
						<UserPlus className="h-5 w-5 flex-shrink-0" aria-hidden="true" />
						<div className="min-w-0 flex-1">
							<h2 id={titleId} className="font-medium">
								{waiting.length === 1
									? "1 account is waiting for access"
									: `${waiting.length} accounts are waiting for access`}
							</h2>
							<p className="mt-1">
								These people made an account themselves. They see nothing until
								you {licensed && "assign them to a client or "}make them
								internal.
							</p>
						</div>
					</div>
					<ul className="mt-3 max-h-80 divide-y divide-warning-200 overflow-auto dark:divide-warning-700 sm:ml-8">
						{waiting.map((user) => (
							<li
								key={user.id}
								className="flex flex-wrap items-center gap-x-4 gap-y-2 py-2"
							>
								<div className="w-full min-w-0 sm:w-auto sm:flex-1">
									<p className="truncate font-medium">{user.username}</p>
									<p className="truncate text-xs">{user.email}</p>
								</div>
								{canRelease && (
									<div className="flex flex-wrap gap-2">
										{canManage && hasClients && (
											<button
												type="button"
												onClick={() => setModal({ kind: "assign", user })}
												aria-label={`Assign ${user.username} to a client`}
												className="btn-outline min-h-[44px] md:min-h-0"
											>
												Assign to a client
											</button>
										)}
										<button
											type="button"
											onClick={() => setModal({ kind: "staff", user })}
											aria-label={`Make ${user.username} internal`}
											className="btn-outline min-h-[44px] md:min-h-0"
										>
											Make internal
										</button>
									</div>
								)}
							</li>
						))}
					</ul>
				</section>
			)}
			{modal?.kind === "assign" && (
				<EditClientUserModal user={modal.user} onClose={close} />
			)}
			{modal?.kind === "staff" && (
				<MakeStaffModal user={modal.user} onClose={close} />
			)}
		</>
	);
};

export default WaitingAccounts;

import { useQuery } from "@tanstack/react-query";
import { isClientUser } from "../clientUser";
import { mspClientsQuery, mspClientUsersQuery } from "../mspApi";
import { useClientsAccess } from "../useClientsAccess";

export const useGroupClients = () => {
	const { canView } = useClientsAccess();
	const { data } = useQuery({ ...mspClientsQuery, enabled: canView });
	return {
		shown: canView,
		nameOf: (groupId) =>
			data?.clients?.find((client) =>
				client.host_groups?.some((group) => group.id === groupId),
			)?.name,
	};
};

export const useUserClients = () => {
	const { canViewUsers, canManage } = useClientsAccess();
	const { data } = useQuery({ ...mspClientUsersQuery, enabled: canViewUsers });
	const entryOf = (user) => data?.find((entry) => entry.user_id === user.id);
	return {
		shown: canViewUsers,
		nameOf: (user) => entryOf(user)?.client_name,
		roleOf: (user) =>
			isClientUser(user) ? (entryOf(user)?.role ?? "client_user") : user.role,
		editable: (user) => canManage && isClientUser(user),
	};
};

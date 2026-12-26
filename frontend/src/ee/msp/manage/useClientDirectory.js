import { useQuery } from "@tanstack/react-query";
import { isClientUser } from "../clientUser";
import { mspClientsQuery, mspClientUsersQuery } from "../mspApi";
import { useClientsAccess } from "../useClientsAccess";

export const useGroupClients = () => {
	const { canView } = useClientsAccess();
	const { data } = useQuery({ ...mspClientsQuery, enabled: canView });
	const nameOf = (groupId) =>
		data?.clients?.find((client) =>
			client.host_groups?.some((group) => group.id === groupId),
		)?.name;
	return {
		shown: canView,
		nameOf,
		deleteWarning: (groupId) => {
			const name = nameOf(groupId);
			return (
				name &&
				`This group belongs to ${name}. Its hosts disappear for this client, and hosts that another client shares become visible to that client.`
			);
		},
	};
};

export const useHasClients = () => {
	const { canView } = useClientsAccess();
	const { data } = useQuery({ ...mspClientsQuery, enabled: canView });
	return canView && data?.clients?.length > 0;
};

export const useNewAccountsWait = () => {
	const { hadClients } = useClientsAccess();
	const hasClients = useHasClients();
	return hadClients || hasClients;
};

export const useUserClients = () => {
	const { canViewUsers, canManage } = useClientsAccess();
	const { data } = useQuery({ ...mspClientUsersQuery, enabled: canViewUsers });
	const entryOf = (user) => data?.find((entry) => entry.user_id === user.id);
	const notAssigned = (user) =>
		Boolean(data) && isClientUser(user) && !entryOf(user)?.client_id;
	return {
		shown: canViewUsers,
		someWait: canViewUsers && data?.some((entry) => !entry.client_id) === true,
		nameOf: (user) => {
			if (!isClientUser(user)) return undefined;
			return notAssigned(user) ? "Not assigned" : entryOf(user)?.client_name;
		},
		roleOf: (user) => {
			if (!isClientUser(user)) return user.role;
			return notAssigned(user)
				? "none"
				: (entryOf(user)?.role ?? "client_user");
		},
		editable: (user) => canManage && isClientUser(user),
	};
};

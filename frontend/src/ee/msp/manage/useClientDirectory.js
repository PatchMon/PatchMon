import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { useAuth } from "../../../contexts/AuthContext";
import { failedToLoad } from "../../../utils/loadErrors";
import { isClientUser } from "../clientUser";
import { mspClientsQuery, mspClientUsersQuery } from "../mspApi";
import { useClientsAccess } from "../useClientsAccess";
import { EXTERNAL, INTERNAL, loginsPossible, WAITING } from "./userAccess";

export const useGroupClients = () => {
	const { canView } = useClientsAccess();
	const query = useQuery({ ...mspClientsQuery, enabled: canView });
	const { data } = query;
	const failed = canView && failedToLoad(query);
	const nameOf = (groupId) =>
		data?.clients?.find((client) =>
			client.host_groups?.some((group) => group.id === groupId),
		)?.name;
	return {
		shown: canView,
		noName: failed ? "Not loaded" : "None",
		nameOf,
		deleteWarning: (groupId) => {
			const name = nameOf(groupId);
			if (failed)
				return "PatchMon could not check whether this group belongs to a client.";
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

export const useUserAccess = () => {
	const { user: me } = useAuth();
	const { canViewUsers, canView, canManage, canRelease } = useClientsAccess();
	const people = useQuery({ ...mspClientUsersQuery, enabled: canViewUsers });
	const directory = useQuery({ ...mspClientsQuery, enabled: canView });
	const entries = people.data;
	const byUser = useMemo(
		() => new Map(entries?.map((entry) => [entry.user_id, entry])),
		[entries],
	);
	const clients = useMemo(
		() =>
			directory.data?.clients ?? [
				...new Map(
					entries
						?.filter((entry) => entry.client_id)
						.map((entry) => [
							entry.client_id,
							{ id: entry.client_id, name: entry.client_name },
						]),
				).values(),
			],
		[directory.data, entries],
	);

	const of = (user) => {
		if (!isClientUser(user)) return { kind: INTERNAL, role: user.role };
		const entry = byUser.get(user.id);
		if (entries && !entry?.client_id) return { kind: WAITING, role: "none" };
		return {
			kind: EXTERNAL,
			role: entry?.role ?? EXTERNAL,
			clientId: entry?.client_id,
			clientName: entry?.client_name,
			mayAct: entry?.may_act === true,
		};
	};

	return {
		shown: canViewUsers,
		of,
		clients,
		loading:
			(canViewUsers && people.isPending) || (canView && directory.isPending),
		someWait:
			canViewUsers && entries?.some((entry) => !entry.client_id) === true,
		canManage,
		editable: (user) => canManage && isClientUser(user),
		canMakeExternal: (user) =>
			canManage &&
			!isClientUser(user) &&
			user.id !== me?.id &&
			directory.data?.clients?.length > 0 &&
			loginsPossible(directory.data.logins),
		canMakeInternal: (user) => canRelease && isClientUser(user),
	};
};

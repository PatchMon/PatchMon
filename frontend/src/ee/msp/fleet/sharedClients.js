import { useQuery } from "@tanstack/react-query";
import { mspClientsQuery } from "../mspApi";
import { useClientsAccess } from "../useClientsAccess";
import { needsAttention } from "../workspaces/workspaceText";

const REFRESH_MS = 30 * 1000;

export const usersOfClient = (id) =>
	`/settings/users?client=${encodeURIComponent(id)}`;
export const addUserToClient = (id) => `${usersOfClient(id)}&add=1`;

export const useSharedClients = () => {
	const { canView, canManage, canRelease } = useClientsAccess();
	const { data, error, isPending, isFetching, refetch } = useQuery({
		...mspClientsQuery,
		enabled: canView,
		refetchInterval: REFRESH_MS,
	});
	const state = data?.logins?.state;
	return {
		clients: data?.clients ?? [],
		conflicts: data?.conflicts ?? [],
		logins: data?.logins,
		error,
		loading: canView && isPending,
		isFetching,
		refetch,
		canAdd: canManage && Boolean(data) && state !== "unsupported",
		canAddUsers: canManage && !["unsupported", "unlicensed"].includes(state),
		canEdit: canManage,
		canDelete: canRelease,
	};
};

const sum = (clients, key) =>
	clients.reduce((total, client) => total + (client[key] ?? 0), 0);

export const fleetTotals = (servers, shared, workspaces = []) => {
	const counts = workspaces.map((workspace) => workspace.counts ?? {});
	const hidden = shared.filter(({ conflict_count: n }) => n > 0).length;
	return {
		clients: (servers?.clients ?? 0) + shared.length + workspaces.length,
		needs_attention:
			(servers?.needs_attention ?? 0) +
			hidden +
			workspaces.filter(needsAttention).length,
		not_answering: servers?.not_answering ?? null,
		hosts:
			(servers?.hosts ?? 0) + sum(shared, "host_count") + sum(counts, "total"),
		hosts_active_30d:
			(servers?.hosts_active_30d ?? 0) +
			sum(shared, "active_30d") +
			sum(counts, "active_30d"),
		outdated:
			(servers?.outdated ?? 0) +
			sum(shared, "outdated") +
			sum(counts, "outdated"),
		security:
			(servers?.security ?? 0) +
			sum(shared, "security") +
			sum(counts, "security"),
	};
};

export const OUTSIDE_WINDOW_LABEL =
	"May patch and reboot outside the maintenance window";

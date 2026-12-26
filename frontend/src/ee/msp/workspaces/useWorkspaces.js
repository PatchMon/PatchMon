import { useQuery } from "@tanstack/react-query";
import { useClientsAccess } from "../useClientsAccess";
import { workspacesQuery } from "./workspacesApi";

export const useWorkspaces = () => {
	const { canView } = useClientsAccess();
	const query = useQuery({ ...workspacesQuery, enabled: canView });
	const { data } = query;
	return {
		...query,
		available: Boolean(data),
		canManage: data?.can_manage === true,
		server: data?.server,
		workspaces: data?.workspaces ?? [],
	};
};

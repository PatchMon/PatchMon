import { useQuery } from "@tanstack/react-query";
import { useClientsAccess } from "../useClientsAccess";
import { workspacesQuery } from "./workspacesApi";

// onPage: a page of its own asks without a licence too, because suspending and deleting work without one.
export const useWorkspaces = ({ onPage = false } = {}) => {
	const { canOpenPage } = useClientsAccess();
	const query = useQuery({
		...workspacesQuery,
		enabled: onPage || canOpenPage,
	});
	const { data } = query;
	return {
		...query,
		available: Boolean(data),
		canManage: data?.can_manage === true,
		server: data?.server,
		workspaces: data?.workspaces ?? [],
	};
};

import { useQuery } from "@tanstack/react-query";
import { useClientsAccess } from "../useClientsAccess";
import { workspacesQuery } from "./workspacesApi";
import { isGone } from "./workspaceText";

// onPage: a page of its own asks without a licence too, because suspending and deleting work without one.
export const useWorkspaces = ({ onPage = false } = {}) => {
	const { canOpenPage, workspacesOn } = useClientsAccess();
	const query = useQuery({
		...workspacesQuery,
		enabled: workspacesOn && (onPage || canOpenPage),
	});
	const { data } = query;
	const canManage = data?.can_manage === true;
	const workspaces = data?.workspaces ?? [];
	return {
		...query,
		available: Boolean(data),
		canManage,
		canAdd: canManage && data.server.state === "ready",
		offered: canManage,
		server: data?.server,
		workspaces,
		current: workspaces.filter((entry) => !isGone(entry)),
		gone: workspaces.filter(isGone),
	};
};

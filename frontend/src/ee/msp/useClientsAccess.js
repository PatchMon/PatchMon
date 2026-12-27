import { useAuth } from "../../contexts/AuthContext";
import { clientsModuleState, clientsPageOpens } from "./clientsModule";
import { useInWorkspace } from "./workspaces/useInWorkspace";

export const useClientsAccess = () => {
	const auth = useAuth();
	const entitlements = useInWorkspace() ? undefined : auth.entitlements;
	const licensed = clientsModuleState(entitlements?.modules) === "active";
	const canViewUsers = clientsPageOpens(entitlements) && auth.canViewUsers();
	const canView = canViewUsers && auth.canViewHosts();
	const canRelease = canView && auth.canManageUsers() && auth.canManageHosts();
	return {
		licensed,
		workspacesOn: entitlements?.own_workspaces === true,
		hadClients: entitlements?.had_clients === true,
		canViewUsers,
		canView,
		canOpenPage:
			canView ||
			(entitlements?.has_workspaces === true &&
				auth.canViewUsers() &&
				auth.canViewHosts()),
		// Deleting a client and making a user staff work without a licence.
		canRelease,
		canManage: canRelease && licensed,
	};
};

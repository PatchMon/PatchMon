import { useAuth } from "../../contexts/AuthContext";
import { clientsModuleState } from "./clientsModule";
import { useInWorkspace } from "./workspaces/useInWorkspace";

export const useClientsAccess = () => {
	const auth = useAuth();
	const inWorkspace = useInWorkspace();
	const state = inWorkspace
		? undefined
		: clientsModuleState(auth.entitlements?.modules);
	const canViewUsers = Boolean(state) && auth.canViewUsers();
	const canView = canViewUsers && auth.canViewHosts();
	return {
		canViewUsers,
		canView,
		canManage:
			canView &&
			state === "active" &&
			auth.canManageUsers() &&
			auth.canManageHosts(),
	};
};

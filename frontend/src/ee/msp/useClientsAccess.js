import { useAuth } from "../../contexts/AuthContext";
import { clientsModuleState, clientsPageOpens } from "./clientsModule";

export const useClientsAccess = () => {
	const auth = useAuth();
	const licensed = clientsModuleState(auth.entitlements?.modules) === "active";
	const canViewUsers =
		clientsPageOpens(auth.entitlements) && auth.canViewUsers();
	const canView = canViewUsers && auth.canViewHosts();
	const canRelease = canView && auth.canManageUsers() && auth.canManageHosts();
	return {
		licensed,
		hadClients: auth.entitlements?.had_clients === true,
		canViewUsers,
		canView,
		// Deleting a client and making a user staff work without a licence.
		canRelease,
		canManage: canRelease && licensed,
	};
};

import { useAuth } from "../../../contexts/AuthContext";
import { moduleStatePresent } from "../../../utils/license";

export const useMspAccess = () => {
	const auth = useAuth();
	const state = auth.entitlements?.modules?.msp;
	const canViewUsers = moduleStatePresent(state) && auth.canViewUsers();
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

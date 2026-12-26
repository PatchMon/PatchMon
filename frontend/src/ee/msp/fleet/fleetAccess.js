import { useAuth } from "../../../contexts/AuthContext";
import { moduleStatePresent } from "../../../utils/license";
import { useInWorkspace } from "../workspaces/useInWorkspace";

export const FLEET_PERMISSIONS = ["can_view_fleet", "can_manage_fleet"];

export const useCanOpenFleet = () => {
	const { entitlements, hasPermission } = useAuth();
	const inWorkspace = useInWorkspace();
	return (
		!inWorkspace &&
		moduleStatePresent(entitlements?.modules?.msp) &&
		FLEET_PERMISSIONS.some((permission) => hasPermission(permission))
	);
};

export const useFleetAccess = () => {
	const { entitlements, hasPermission } = useAuth();
	return {
		canManage: hasPermission("can_manage_fleet"),
		ended: entitlements?.modules?.msp === "read_only",
	};
};

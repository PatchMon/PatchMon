import { useAuth } from "../../../contexts/AuthContext";
import { moduleStatePresent } from "../../../utils/license";

export const FLEET_PERMISSIONS = ["can_view_fleet", "can_manage_fleet"];

export const useCanOpenFleet = () => {
	const { entitlements, hasPermission } = useAuth();
	return (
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

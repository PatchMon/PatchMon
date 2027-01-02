import { useAuth } from "../../../contexts/AuthContext";
import { moduleStatePresent } from "../../../utils/license";
import { useClientsAccess } from "../useClientsAccess";
import { useInWorkspace } from "../workspaces/useInWorkspace";

export const FLEET_PERMISSIONS = ["can_view_fleet", "can_manage_fleet"];
export const FLEET_PAGE_PERMISSIONS = [...FLEET_PERMISSIONS, "can_view_users"];

// The clients on this server need no msp module, only the rights that GET /msp/clients asks for.
export const useFleetParts = () => {
	const { entitlements, hasPermission } = useAuth();
	const { canView, canOpenPage } = useClientsAccess();
	return {
		servers:
			moduleStatePresent(entitlements?.modules?.msp) &&
			FLEET_PERMISSIONS.some((permission) => hasPermission(permission)),
		shared: canView,
		workspaces: canOpenPage,
	};
};

export const useCanOpenFleet = () => {
	const inWorkspace = useInWorkspace();
	const { servers, shared, workspaces } = useFleetParts();
	return !inWorkspace && (servers || shared || workspaces);
};

export const useFleetAccess = () => {
	const { entitlements, hasPermission } = useAuth();
	return {
		canManage: hasPermission("can_manage_fleet"),
		ended: entitlements?.modules?.msp === "read_only",
	};
};

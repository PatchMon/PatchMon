import { PERMISSION_GROUPS } from "../../../constants/permissionGroups";
import { useInWorkspace } from "./useInWorkspace";

const PROVIDER_ONLY = new Set([
	"can_manage_license",
	"can_manage_billing",
	"can_use_support",
	"can_view_fleet",
	"can_manage_fleet",
]);

const WORKSPACE_GROUPS = PERMISSION_GROUPS.map((group) => ({
	...group,
	permissions: group.permissions.filter(({ key }) => !PROVIDER_ONLY.has(key)),
})).filter((group) => group.permissions.length > 0);

export const usePermissionGroups = () =>
	useInWorkspace() ? WORKSPACE_GROUPS : PERMISSION_GROUPS;

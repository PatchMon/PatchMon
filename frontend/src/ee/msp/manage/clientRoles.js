import { PERMISSION_GROUPS } from "../../../constants/permissionGroups";

const NOT_FOR_CLIENTS = ["admin", "superadmin"];
const WORKING = ["can_view_dashboard", "can_view_hosts", "can_view_packages"];

const PERMISSIONS = PERMISSION_GROUPS.flatMap((group) => group.permissions);

export const clientRoles = (roles) =>
	(roles ?? []).filter((role) => !NOT_FOR_CLIENTS.includes(role.role));

export const roleEffect = (role) => {
	const granted = PERMISSIONS.filter(({ key }) => role?.[key] === true);
	const labels = (works) =>
		granted
			.filter(({ key }) => WORKING.includes(key) === works)
			.map(({ label }) => label);
	return { works: labels(true), ignored: labels(false) };
};

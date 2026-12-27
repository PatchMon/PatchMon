import { PERMISSION_GROUPS } from "../../../constants/permissionGroups";

const NOT_FOR_CLIENTS = ["admin", "superadmin"];
const WORKING = ["can_view_dashboard", "can_view_hosts", "can_view_packages"];
const WORKING_IF_MAY_ACT = ["can_manage_patching", "can_reboot_hosts"];

const PERMISSIONS = PERMISSION_GROUPS.flatMap((group) => group.permissions);

export const clientRoles = (roles) =>
	(roles ?? []).filter((role) => !NOT_FOR_CLIENTS.includes(role.role));

const effectOf = (key, mayAct) => {
	if (WORKING.includes(key)) return "works";
	if (!WORKING_IF_MAY_ACT.includes(key)) return "ignored";
	return mayAct ? "works" : "switchedOff";
};

export const roleEffect = (role, mayAct) => {
	const effect = { works: [], switchedOff: [], ignored: [] };
	for (const { key, label } of PERMISSIONS) {
		if (role?.[key] === true) effect[effectOf(key, mayAct)].push(label);
	}
	return effect;
};

import { moduleStatePresent } from "../../utils/license";

export const FLEET_PATH = "/fleet";
export const OLD_CLIENTS_PATH = "/settings/clients";

const CLIENT_LOGIN_MODULES = ["msp", "msp_clients"];

// Client logins only. The Fleet page needs the msp module itself.
export const clientsModuleState = (modules) => {
	const states = CLIENT_LOGIN_MODULES.map((key) => modules?.[key]);
	return states.includes("active") ? "active" : states.find(moduleStatePresent);
};

// A server that ever had clients keeps the page: new accounts there wait for staff for good.
export const clientsPageOpens = (entitlements) =>
	Boolean(clientsModuleState(entitlements?.modules)) ||
	entitlements?.had_clients === true;

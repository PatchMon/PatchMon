import { portalBaseURL } from "./licenceSignup";

const SCREEN_PATHS = {
	addPacks: "/patchmon/go/add-packs",
	paymentMethods: "/patchmon/go/payment-methods",
	invoices: "/patchmon/go/invoices",
	supportPlans: "/patchmon/go/support-plans",
	raiseRequest: "/patchmon/go/raise-request",
};

export const isUnregistered = ({ cloud, state }) =>
	!cloud && state === "unlicensed";

const accountParam = (screen, account) => {
	const { cloud, state, workspaceHost, licenceId, installId } = account;
	if (cloud) return ["workspace", workspaceHost];
	if (state === "invalid") return [];
	if (licenceId) return ["licence", licenceId];
	if (isUnregistered(account)) {
		return ["install", screen === "supportPlans" ? installId : undefined];
	}
	return ["install", installId];
};

export const portalLink = (settings, screen, account = {}) => {
	const path = SCREEN_PATHS[screen];
	if (!path) throw new Error(`Unknown portal screen: ${screen}`);
	const url = `${portalBaseURL(settings)}${path}`;
	const [key, value] = accountParam(screen, account);
	return value ? `${url}?${new URLSearchParams({ [key]: value })}` : url;
};

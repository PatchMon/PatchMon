export const SIGNUP_STATE_KEY = "patchmon.licence.signup_state";
export const WIZARD_SIGNUP_KEY = "patchmon.licence.signup_from_wizard";
const DEFAULT_PORTAL = "https://portal.patchmon.net";
const MAX_USAGE_PARAM = 100000;

export const clientPortalURL = (settings) =>
	typeof settings?.client_portal_url === "string" &&
	settings.client_portal_url.startsWith("https://")
		? settings.client_portal_url
		: DEFAULT_PORTAL;

export const portalBaseURL = (settings) =>
	clientPortalURL(settings).replace(/\/+$/, "");

export const licenceManageURL = (portalBase, { licenceId, installId } = {}) => {
	if (licenceId) {
		return `${portalBase}/patchmon/self-hosted/setup?licence=${encodeURIComponent(licenceId)}`;
	}
	if (installId) {
		return `${portalBase}/patchmon/self-hosted/setup?install=${encodeURIComponent(installId)}`;
	}
	return `${portalBase}/patchmon/pricing`;
};

export const newSignupState = () => {
	const bytes = new Uint8Array(32);
	crypto.getRandomValues(bytes);
	return btoa(String.fromCharCode(...bytes))
		.replace(/\+/g, "-")
		.replace(/\//g, "_")
		.replace(/=+$/, "");
};

export const installUsage = (status) => ({
	hosts: status?.seats?.active_hosts_30d,
	macs: status?.seats?.macos_agents,
});

export const signupURL = (
	portalBase,
	installId,
	returnURL,
	state,
	usage,
	{ offline = false } = {},
) => {
	const params = new URLSearchParams({
		product: "patchmon",
		intent: "selfhosted",
		install: installId ?? "",
		return: returnURL ?? "",
		state,
	});
	for (const key of ["hosts", "macs"]) {
		const value = usage?.[key];
		if (Number.isInteger(value)) {
			params.set(key, String(Math.min(Math.max(value, 0), MAX_USAGE_PARAM)));
		}
	}
	if (offline) params.set("delivery", "offline");
	return `${portalBase}/customer-signup?${params.toString()}`;
};

export const clearSignup = () => {
	try {
		sessionStorage.removeItem(SIGNUP_STATE_KEY);
		sessionStorage.removeItem(WIZARD_SIGNUP_KEY);
	} catch {}
};

export const takeSignupFromWizard = () => {
	try {
		const from = sessionStorage.getItem(WIZARD_SIGNUP_KEY) === "1";
		sessionStorage.removeItem(WIZARD_SIGNUP_KEY);
		return from;
	} catch {
		return false;
	}
};

export const startSignup = (
	portalBase,
	installId,
	usage,
	{ fromWizard = false, offline = false } = {},
) => {
	const state = newSignupState();
	try {
		sessionStorage.setItem(SIGNUP_STATE_KEY, state);
		if (fromWizard) sessionStorage.setItem(WIZARD_SIGNUP_KEY, "1");
		else sessionStorage.removeItem(WIZARD_SIGNUP_KEY);
	} catch {}
	window.location.assign(
		signupURL(portalBase, installId, window.location.origin, state, usage, {
			offline,
		}),
	);
};

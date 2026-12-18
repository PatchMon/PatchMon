export const PORTAL_SIGNIN_PATH = "/login/portal";
export const PORTAL_LOGIN_URL = "/api/v1/auth/portal/login";
export const PORTAL_CONFIG_URL = "/api/v1/auth/portal/config";
export const PORTAL_BUTTON_TEXT = "Continue with your PatchMon account";

let captured = null;

export const isPortalSignInPath = (pathname) =>
	typeof pathname === "string" &&
	pathname.replace(/\/+$/, "") === PORTAL_SIGNIN_PATH;

// The assertion is a bearer credential: take it out of the address bar and history before anything else runs.
export const capturePortalAssertion = () => {
	if (!isPortalSignInPath(window.location.pathname)) return;
	const { hash } = window.location;
	if (!hash || hash.length < 2) return;
	const assertion = new URLSearchParams(hash.slice(1)).get("assertion");
	if (assertion) captured = assertion;
	window.history.replaceState(
		window.history.state,
		"",
		`${window.location.pathname}${window.location.search}`,
	);
};

export const takePortalAssertion = () => {
	capturePortalAssertion();
	const assertion = captured;
	captured = null;
	return assertion;
};

export const isSameOriginPath = (value) => {
	if (typeof value !== "string" || !value.startsWith("/")) return false;
	if (value.startsWith("//") || value.includes("\\")) return false;
	for (let i = 0; i < value.length; i++) {
		const code = value.charCodeAt(i);
		if (code < 0x20 || code === 0x7f) return false;
	}
	return true;
};

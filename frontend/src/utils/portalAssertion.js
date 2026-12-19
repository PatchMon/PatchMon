export const PORTAL_SIGNIN_PATH = "/login/portal";
export const PORTAL_LOGIN_URL = "/api/v1/auth/portal/login";
export const PORTAL_CONFIG_URL = "/api/v1/auth/portal/config";
export const PORTAL_BUTTON_TEXT = "Continue with your PatchMon account";
export const PORTAL_REAUTH_RETURN = "/settings/profile?tab=password";

const REAUTH_KEY = "portal_reauth_at";
const AUTO_KEY = "portal_auto_started_at";
const AUTO_GUARD_MS = 2 * 60 * 1000;

// "Open PatchMon" in the client portal links to /login?portal=1.
export const wantsPortalAutoStart = (search) =>
	new URLSearchParams(search).get("portal") === "1";

// Once per two minutes per tab, so a cancelled or failed hand-off lands on the normal page.
export const claimPortalAutoStart = (now = Date.now()) => {
	const last = Number(sessionStorage.getItem(AUTO_KEY));
	if (Number.isFinite(last) && last > 0 && now - last < AUTO_GUARD_MS) {
		return false;
	}
	sessionStorage.setItem(AUTO_KEY, String(now));
	return true;
};
const REAUTH_TTL_MS = 10 * 60 * 1000;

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

export const markPortalReauth = () => {
	try {
		sessionStorage.setItem(REAUTH_KEY, String(Date.now()));
	} catch {
		// Storage unavailable: the user lands on the dashboard instead.
	}
};

export const takePortalReauth = () => {
	try {
		const at = Number(sessionStorage.getItem(REAUTH_KEY));
		sessionStorage.removeItem(REAUTH_KEY);
		const age = Date.now() - at;
		return at > 0 && age >= 0 && age < REAUTH_TTL_MS;
	} catch {
		return false;
	}
};

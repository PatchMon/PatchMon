export const PORTAL_SIGNIN_PATH = "/login/portal";
export const PORTAL_LOGIN_URL = "/api/v1/auth/portal/login";
export const PORTAL_CONFIG_URL = "/api/v1/auth/portal/config";
export const PORTAL_BUTTON_TEXT = "Continue with your PatchMon account";
export const PORTAL_REAUTH_RETURN = "/settings/profile?tab=password";

const REAUTH_KEY = "patchmon.portal_reauth";
const REAUTH_TAB_KEY = "portal_reauth_here";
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
const REAUTH_TTL_MS = 20 * 60 * 1000;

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

// The answer can open in another tab, from an emailed link: the marker is shared, and the tab the answer reaches takes it.
export const expectPortalReauth = () => {
	try {
		sessionStorage.setItem(REAUTH_TAB_KEY, "1");
	} catch {}
};

export const markPortalReauth = (userId) => {
	try {
		localStorage.setItem(
			REAUTH_KEY,
			JSON.stringify({ userId, at: Date.now() }),
		);
	} catch {}
	expectPortalReauth();
};

export const clearPortalReauth = () => {
	try {
		localStorage.removeItem(REAUTH_KEY);
	} catch {}
};

export const takePortalReauth = (userId) => {
	try {
		const expected = sessionStorage.getItem(REAUTH_TAB_KEY);
		sessionStorage.removeItem(REAUTH_TAB_KEY);
		if (!expected) return false;
		const stored = localStorage.getItem(REAUTH_KEY);
		clearPortalReauth();
		const marker = JSON.parse(stored);
		const age = Date.now() - marker?.at;
		return marker?.userId === userId && age >= 0 && age < REAUTH_TTL_MS;
	} catch {
		return false;
	}
};

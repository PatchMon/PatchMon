const KEY = "patchmon.licence.pending_claim";
const TTL_MS = 10 * 60 * 1000;

export const LICENCE_PATH = "/settings/licence";

const hashHasClaim = (hash) =>
	Boolean(new URLSearchParams((hash ?? "").replace(/^#/, "")).get("claim"));

export const stashLicenceClaim = (pathname, hash, now = Date.now()) => {
	if ((pathname ?? "").replace(/\/+$/, "") !== LICENCE_PATH) return;
	if (!hashHasClaim(hash)) return;
	try {
		sessionStorage.setItem(KEY, JSON.stringify({ hash, at: now }));
	} catch {}
};

export const peekLicenceClaim = (now = Date.now()) => {
	try {
		const v = JSON.parse(sessionStorage.getItem(KEY) ?? "null");
		if (
			v &&
			typeof v.hash === "string" &&
			hashHasClaim(v.hash) &&
			typeof v.at === "number" &&
			now - v.at >= 0 &&
			now - v.at < TTL_MS
		) {
			return v.hash.startsWith("#") ? v.hash : `#${v.hash}`;
		}
	} catch {}
	return null;
};

export const clearLicenceClaim = () => {
	try {
		sessionStorage.removeItem(KEY);
	} catch {}
};

const WAITING_KEY = "patchmon.licence.waiting_claim";
const WAITING_TTL_MS = 60 * 60 * 1000;

export const clearWaitingClaim = () => {
	try {
		sessionStorage.removeItem(WAITING_KEY);
	} catch {}
};

export const keepWaitingClaim = (claim, userId, now = Date.now()) => {
	try {
		sessionStorage.setItem(
			WAITING_KEY,
			JSON.stringify({ ...claim, userId: userId ?? null, at: claim.at ?? now }),
		);
		return true;
	} catch {
		return false;
	}
};

export const readWaitingClaim = (userId, now = Date.now()) => {
	try {
		const claim = JSON.parse(sessionStorage.getItem(WAITING_KEY) ?? "null");
		if (!claim) return null;
		const age = now - claim.at;
		if (
			typeof claim.code === "string" &&
			claim.userId === (userId ?? null) &&
			age >= 0 &&
			age < WAITING_TTL_MS
		) {
			return claim;
		}
	} catch {}
	clearWaitingClaim();
	return null;
};

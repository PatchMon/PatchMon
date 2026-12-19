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

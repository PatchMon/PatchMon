import { CLIENTS_PATH } from "./clientsModule";

const KEY = "patchmon.clients.return";
const TTL_MS = 10 * 60 * 1000;

export const stashClientsReturn = (pathname, now = Date.now()) => {
	if ((pathname ?? "").replace(/\/+$/, "") !== CLIENTS_PATH) return;
	try {
		sessionStorage.setItem(KEY, String(now));
	} catch {}
};

export const takeClientsReturn = (now = Date.now()) => {
	try {
		const at = Number(sessionStorage.getItem(KEY));
		sessionStorage.removeItem(KEY);
		return at > 0 && now - at >= 0 && now - at < TTL_MS;
	} catch {
		return false;
	}
};

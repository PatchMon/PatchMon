import { formatLicenceDate } from "./licenceDisplay";

const MARKER_PREFIX = "patchmon.account_link.";
const MARKER_TTL_MS = 20 * 60 * 1000;

export const BILLING_PATH = "/settings/billing";

const RETURN_LABELS = {
	[BILLING_PATH]: "Billing",
	"/settings/support": "Support",
	"/settings/licence": "Licence",
};

export const safeReturnPath = (value) =>
	Object.hasOwn(RETURN_LABELS, value ?? "") ? value : BILLING_PATH;

export const returnPathLabel = (value) => RETURN_LABELS[safeReturnPath(value)];

const readMarker = (key) => {
	try {
		const marker = JSON.parse(localStorage.getItem(key));
		return typeof marker?.userId === "string" && Number.isFinite(marker.at)
			? marker
			: null;
	} catch {
		return null;
	}
};

const isFresh = (marker) => {
	const age = Date.now() - marker?.at;
	return age >= 0 && age < MARKER_TTL_MS;
};

const dropMarkers = (keep = () => false) => {
	try {
		Array.from({ length: localStorage.length ?? 0 }, (_, i) =>
			localStorage.key(i),
		)
			.filter((key) => key?.startsWith(MARKER_PREFIX) && !keep(readMarker(key)))
			.forEach((key) => {
				localStorage.removeItem(key);
			});
	} catch {}
};

export const clearAccountLinkMarkers = () => dropMarkers();

const assertionNonce = (assertion) => {
	try {
		const payload = assertion.split(".")[1];
		const claims = JSON.parse(
			atob(payload.replace(/-/g, "+").replace(/_/g, "/")),
		);
		return typeof claims.nonce === "string" ? claims.nonce : null;
	} catch {
		return null;
	}
};

// Each Connect has a marker of its own, under the nonce its answer carries. It only routes the answer: the server does the checking.
export const takeAccountLinkMarker = (assertion) => {
	const state = assertionNonce(assertion);
	if (!state) return null;
	const key = `${MARKER_PREFIX}${state}`;
	const marker = readMarker(key);
	try {
		localStorage.removeItem(key);
	} catch {}
	return (
		marker && {
			userId: marker.userId,
			returnPath: safeReturnPath(marker.returnPath),
			expired: !isFresh(marker),
		}
	);
};

const httpsURL = (value) => {
	try {
		const url = new URL(value);
		return url.protocol === "https:" && !url.username && !url.password
			? url
			: null;
	} catch {
		return null;
	}
};

export const openAccountLink = (target, portalBase, returnPath, userId) => {
	const url = httpsURL(target);
	const state = url?.searchParams.get("state");
	if (!state || url.origin !== httpsURL(portalBase)?.origin) {
		throw new Error("The portal address is not valid");
	}
	dropMarkers(isFresh);
	localStorage.setItem(
		`${MARKER_PREFIX}${state}`,
		JSON.stringify({
			userId,
			returnPath: safeReturnPath(returnPath),
			at: Date.now(),
		}),
	);
	window.location.assign(url.href);
};

export const errorCode = (error) => error?.response?.data?.code ?? null;

export const retryAfterSeconds = (error) => {
	const seconds = Number(
		error?.response?.data?.retry_after ??
			error?.response?.headers?.["retry-after"],
	);
	return Number.isFinite(seconds) && seconds > 0 ? seconds : null;
};

export const waitText = (seconds) => {
	if (seconds === null) return "in a few minutes";
	if (seconds < 60) return "in less than a minute";
	const minutes = Math.ceil(seconds / 60);
	return `in ${minutes} ${minutes === 1 ? "minute" : "minutes"}`;
};

const DEFAULT_WAIT_SECONDS = 60;
const MAX_WAIT_SECONDS = 24 * 60 * 60;

export const rateLimitMs = (error) =>
	error?.response?.status === 429
		? Math.min(
				retryAfterSeconds(error) ?? DEFAULT_WAIT_SECONDS,
				MAX_WAIT_SECONDS,
			) * 1000
		: 0;

export const isTransferBusy = (error) =>
	errorCode(error) === "transfer_in_progress";

const TRANSFER_WAIT_SECONDS = 5;

// A busy answer may name its own wait too.
export const retryWaitMs = (error) => {
	const seconds = retryAfterSeconds(error);
	if (isTransferBusy(error)) {
		return Math.min(seconds ?? TRANSFER_WAIT_SECONDS, MAX_WAIT_SECONDS) * 1000;
	}
	return error?.response?.status === 503 && seconds !== null
		? Math.min(seconds, MAX_WAIT_SECONDS) * 1000
		: rateLimitMs(error);
};

export const rateLimitText = (seconds) =>
	`Too many attempts. Try again ${waitText(seconds)}.`;

const UNAVAILABLE =
	"Your PatchMon account cannot be reached at the moment. Try again shortly.";
const NOT_OFFERED =
	"Connecting to your PatchMon account is not available here at the moment.";
const START_AGAIN = "This attempt has expired. Start again.";
const SESSION_ENDED = "Your session has ended. Sign in again, then try again.";

export const COPIED_TEXT =
	"This looks like a copy of another PatchMon server, so it cannot connect to your PatchMon account.";

const ERROR_TEXT = {
	state_invalid: START_AGAIN,
	assertion_invalid: START_AGAIN,
	different_person:
		"That PatchMon account belongs to a different person here. Sign out of the PatchMon portal and connect with your own account.",
	session_ended: SESSION_ENDED,
	confirm_person:
		"That PatchMon account has an email address that cannot be shown safely, so it was not connected.",
	access_denied:
		"The PatchMon portal did not allow this account to be connected.",
	copied: COPIED_TEXT,
	weak_key:
		"PatchMon cannot store the connection safely on this server, so your account cannot be connected. Contact support.",
	needs_https: "Open PatchMon over HTTPS to connect your PatchMon account.",
	no_licence:
		"This PatchMon instance has no licence yet, so it cannot connect to your PatchMon account.",
	offline_licence:
		"This PatchMon instance uses an offline licence, so it cannot connect to your PatchMon account.",
	portal_off: NOT_OFFERED,
	switched_off: NOT_OFFERED,
	self_hosted_off: NOT_OFFERED,
	not_found: NOT_OFFERED,
	use_primary_host:
		"Open PatchMon at its main address to connect your account.",
};

export const accountLinkErrorText = (error) => {
	const response = error?.response;
	if (!response) return UNAVAILABLE;
	const code = errorCode(error);
	if (response.status === 429) {
		return rateLimitText(retryAfterSeconds(error));
	}
	// The server words this code two ways: another person's account, or a user changed while connecting.
	if (code === "different_person" && typeof response.data.error === "string") {
		return response.data.error;
	}
	if (Object.hasOwn(ERROR_TEXT, code ?? "")) return ERROR_TEXT[code];
	if (response.status === 401) return SESSION_ENDED;
	if (response.status === 403) {
		return typeof response.data?.error === "string"
			? response.data.error
			: "You are not allowed to connect your PatchMon account here.";
	}
	return UNAVAILABLE;
};

export const emailToConfirm = (error) => {
	const email = error?.response?.data?.email;
	return errorCode(error) === "confirm_person" &&
		typeof email === "string" &&
		email !== "" &&
		!/[\p{C}\p{Zl}\p{Zp}]/u.test(email)
		? email
		: null;
};

export const primaryHostURL = (error) =>
	errorCode(error) === "use_primary_host"
		? (httpsURL(error.response.data.address)?.origin ?? null)
		: null;

export const mainAddress = (value) => {
	const url = httpsURL(value);
	return url && url.href === `${url.origin}/` ? url.origin : null;
};

const BROWSER_CODES = ["browser_unknown", "other_address"];

export const isBrowserCode = (code) => BROWSER_CODES.includes(code);

// Anything but a clear "known" counts as unknown, so nothing personal is shown on a doubt.
export const browserView = (me, refusal = null) => {
	if (isBrowserCode(refusal)) return refusal;
	if (me?.browser === "other_address") return "other_address";
	return me?.browser === "unknown" ||
		(me?.status === "linked" && me.browser !== "known")
		? "browser_unknown"
		: null;
};

export const switchedOn = (me, feature) =>
	Array.isArray(me?.available) && me.available.includes(feature);

export const FALLBACK_CODES = [
	"switched_off",
	"no_licence",
	"offline_licence",
	"portal_off",
	"weak_key",
	"needs_https",
	"self_hosted_off",
	"not_found",
];

export const LINK_CHANGED_CODES = [
	...FALLBACK_CODES,
	"not_linked",
	"insufficient_scope",
	"reconnect",
	"copied",
];

const BILLING_MAX_AGE_MS = 24 * 60 * 60 * 1000;

// Measured by the server's clock alone, because the browser's can be wrong.
export const ageOnArrival = (asOf, dateHeader) => {
	const age = Date.parse(dateHeader) - Date.parse(asOf);
	return Math.max(age || 0, 0);
};

export const answerExpired = (data, arrivedAt, now, maxAgeMs) =>
	Boolean(data) &&
	(data.age_on_arrival ?? 0) + Math.max(now - arrivedAt, 0) > maxAgeMs;

export const billingExpired = (data, arrivedAt, now) =>
	answerExpired(data, arrivedAt, now, BILLING_MAX_AGE_MS);

const REFUSAL_CODES = [
	...LINK_CHANGED_CODES,
	...BROWSER_CODES,
	"billing_role_required",
	"access_denied",
];

// An answer about access, not a failure to answer: it replaces the figures and stays on screen during a refetch.
export const billingRefusal = (error) => {
	const code = errorCode(error);
	if (REFUSAL_CODES.includes(code)) return code;
	return !code && error?.response?.status === 403 ? "forbidden" : null;
};

// Servers without me.missing only say can_connect, which was about billing alone.
export const canAddBilling = ({ can_connect, missing } = {}) =>
	can_connect === true &&
	(!Array.isArray(missing) || missing.includes("billing"));

export const accountLinkView = (status, refusal = null) => {
	if (status?.available !== true) return "hidden";
	if (status.server?.status === "copied") return "copied";
	const { status: person, scopes } = status.me ?? {};
	const canConnect = canAddBilling(status.me);
	const offer = canConnect ? "connect" : "hidden";
	const browser = browserView(status.me, refusal);
	if (browser) return switchedOn(status.me, "billing") ? browser : "hidden";
	if (person === "reconnect") return "reconnect";
	if (person !== "linked") return offer;
	if (!scopes?.includes("billing") || refusal === "insufficient_scope") {
		return canConnect ? "ask_contact" : "not_included";
	}
	if (refusal === null) return "figures";
	if (refusal === "billing_role_required") return "ask_contact";
	if (refusal === "reconnect" || refusal === "copied") return refusal;
	if (refusal === "access_denied") return "refused";
	return refusal === "not_linked" ? offer : "hidden";
};

export const formatMinorUnits = (amount, currency) => {
	if (!Number.isSafeInteger(amount) || !currency) return null;
	try {
		const format = new Intl.NumberFormat(undefined, {
			style: "currency",
			currency,
		});
		const { maximumFractionDigits } = format.resolvedOptions();
		return format.format(amount / 10 ** maximumFractionDigits);
	} catch {
		return null;
	}
};

// Calendar dates: parsed as local midnight, so no time zone can move them to the day before.
export const formatBillingDate = (value) =>
	/^\d{4}-\d{2}-\d{2}$/.test(value ?? "")
		? formatLicenceDate(`${value}T00:00:00`)
		: null;

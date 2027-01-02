import {
	ageOnArrival,
	browserView,
	errorCode,
	isBrowserCode,
	LINK_CHANGED_CODES,
	retryAfterSeconds,
	switchedOn,
	waitText,
} from "./accountLink";

export const SUPPORT_PATH = "/settings/support";

const MB = 1024 * 1024;
export const SUBJECT_MAX = 250;
export const TEXT_MAX = 20000;
export const MAX_FILES = 10;
export const MAX_FILE_BYTES = 20 * MB;
export const MAX_TOTAL_BYTES = 25 * MB;

export const MAX_TICKET_PAGE = 100;

export const TICKET_LIST_MAX_AGE_MS = 60 * 60 * 1000;
export const COVER_MAX_AGE_MS = 24 * 60 * 60 * 1000;

export const IMPACTS = [
	{ value: "single_user", label: "Just me" },
	{ value: "users_2_10", label: "2 to 10 people" },
	{ value: "department", label: "My team" },
	{ value: "site", label: "Whole site" },
	{ value: "company", label: "Whole company" },
];

const STATUS = {
	open: { label: "Open", className: "badge-primary" },
	waiting_on_you: { label: "Waiting on you", className: "badge-warning" },
	resolved: { label: "Resolved", className: "badge-success" },
	closed: { label: "Closed", className: "badge-secondary" },
	merged: { label: "Closed", className: "badge-secondary" },
};

export const ticketStatus = (status) =>
	Object.hasOwn(STATUS, status ?? "")
		? STATUS[status]
		: { label: "Unknown", className: "badge-secondary" };

export const isTicketReference = (value) =>
	/^T-(\d{4}-\d{4}|\d{6,18})$/.test(value ?? "");

// Multipart form data sends every line break as two characters, and the portal counts them.
export const sentLength = (text) =>
	[...text.replace(/\r\n|\r|\n/g, "\r\n")].length;

export const fileSizeText = (bytes) => {
	if (!Number.isFinite(bytes) || bytes < 0) return null;
	if (bytes < 1024) return `${bytes} bytes`;
	return bytes < MB
		? `${Math.ceil(bytes / 1024)} KB`
		: `${(bytes / MB).toFixed(1)} MB`;
};

export const safeFileName = (name) =>
	(typeof name === "string" ? name : "")
		.replace(/[\p{C}\p{Zl}\p{Zp}]/gu, "")
		.replace(/[\\/:*?"<>|]/g, "_")
		.trim() || "attachment";

export const filesProblem = (files) => {
	if (files.length > MAX_FILES) {
		return `Attach ${MAX_FILES} files at most.`;
	}
	const tooBig = files.find((file) => file.size > MAX_FILE_BYTES);
	if (tooBig) {
		return `${safeFileName(tooBig.name)} is larger than 20 MB.`;
	}
	if (files.reduce((sum, file) => sum + file.size, 0) > MAX_TOTAL_BYTES) {
		return "The files are larger than 25 MB in total.";
	}
	return null;
};

const textProblem = (value, name, max) => {
	if (!value.trim()) return `Enter ${name}.`;
	const over = sentLength(value) - max;
	return over > 0
		? `Shorten this by ${over} ${over === 1 ? "character" : "characters"}. The limit is ${max.toLocaleString()}, and a line break counts as two.`
		: null;
};

const present = (problems) =>
	Object.fromEntries(Object.entries(problems).filter(([, text]) => text));

export const ticketProblems = ({ subject, description, files }) =>
	present({
		subject: textProblem(subject, "a subject", SUBJECT_MAX),
		description: textProblem(description, "a description", TEXT_MAX),
		files: filesProblem(files),
	});

export const replyProblems = ({ body, files }) =>
	present({
		body: textProblem(body, "a reply", TEXT_MAX),
		files: filesProblem(files),
	});

const FIELD_REFUSED = {
	subject: "The portal did not accept this subject. Change it and try again.",
	description:
		"The portal did not accept this description. Change it and try again.",
	body: "The portal did not accept this reply. Change it and try again.",
	impact: "The portal did not accept this choice. Choose another.",
	files:
		"The portal did not accept these files. Remove one or more and try again.",
};

export const refusedFields = (error) => {
	const fields = error?.response?.data?.fields;
	return Object.fromEntries(
		(Array.isArray(fields) ? fields : [])
			.filter((name) => Object.hasOwn(FIELD_REFUSED, name))
			.map((name) => [name, FIELD_REFUSED[name]]),
	);
};

export const newIdempotencyKey = () => {
	if (typeof crypto.randomUUID === "function") return crypto.randomUUID();
	const bytes = crypto.getRandomValues(new Uint8Array(16));
	bytes[6] = (bytes[6] & 0x0f) | 0x40;
	bytes[8] = (bytes[8] & 0x3f) | 0x80;
	const hex = [...bytes].map((b) => b.toString(16).padStart(2, "0")).join("");
	return [
		hex.slice(0, 8),
		hex.slice(8, 12),
		hex.slice(12, 16),
		hex.slice(16, 20),
		hex.slice(20),
	].join("-");
};

export const sameContent = (a, b) => {
	const keys = Object.keys(a ?? {});
	return (
		Boolean(a && b) &&
		keys.length === Object.keys(b).length &&
		keys.every((key) =>
			key === "files"
				? a.files.length === b.files.length &&
					a.files.every((file, i) => file === b.files[i])
				: a[key] === b[key],
		)
	);
};

export const toFormData = ({ files, ...fields }) => {
	const form = new FormData();
	for (const [name, value] of Object.entries(fields)) {
		if (value) form.append(name, value);
	}
	for (const file of files) form.append("files[]", file, file.name);
	return form;
};

const SUPPORT_REFUSAL_CODES = [
	...LINK_CHANGED_CODES.filter((code) => code !== "not_found"),
	"access_denied",
	"support_not_included",
];

export const supportRefusal = (error) => {
	const code = errorCode(error);
	if (SUPPORT_REFUSAL_CODES.includes(code) || isBrowserCode(code)) return code;
	return !code && error?.response?.status === 403 ? "forbidden" : null;
};

// can_connect alone can be about billing, so a Connect here has to name tickets.
const canAddTickets = ({ can_connect, missing } = {}) =>
	can_connect === true && Array.isArray(missing) && missing.includes("tickets");

export const supportView = (status, refusal = null) => {
	if (status?.available !== true) return "hidden";
	if (status.server?.status === "copied") return "copied";
	const { status: person, scopes } = status.me ?? {};
	const offer = (view) => (canAddTickets(status.me) ? view : "hidden");
	const browser = browserView(status.me, refusal);
	if (browser) return switchedOn(status.me, "tickets") ? browser : "hidden";
	if (person === "reconnect") return offer("reconnect");
	if (person !== "linked") return offer("connect");
	if (!scopes?.includes("tickets")) return offer("add_tickets");
	switch (refusal) {
		case null:
			return "tickets";
		case "not_linked":
			return offer("connect");
		case "insufficient_scope":
			return offer("add_tickets");
		case "reconnect":
			return offer("reconnect");
		case "copied":
			return "copied";
		case "support_not_included":
			return "locked";
		default:
			return "hidden";
	}
};

const UNREACHABLE = "The PatchMon portal cannot be reached at the moment.";

const tryAgain = (error) => {
	const seconds = retryAfterSeconds(error);
	return seconds === null
		? "Try again shortly."
		: `Try again ${waitText(seconds)}.`;
};

export const readErrorText = (error, what = "ticket") => {
	if (error?.response?.status === 429) {
		return `Too many attempts. Try again ${waitText(retryAfterSeconds(error))}.`;
	}
	if (errorCode(error) === "not_found" || error?.response?.status === 404) {
		return what === "list"
			? "Tickets are not available in PatchMon at the moment. Use the portal."
			: "This ticket is not available here any more.";
	}
	const reason =
		errorCode(error) === "cover_unknown"
			? "Your support plan cannot be checked at the moment."
			: UNREACHABLE;
	return `${reason} ${tryAgain(error)}`;
};

export const TRANSFER_BUSY_TEXT =
	"Another file is still being sent or downloaded. Try again in a moment.";

const NOT_SENT = {
	ticket_closed:
		"this ticket has been closed or joined to another one. Your text is still here.",
	support_not_included: "your plan does not include support tickets.",
	too_large: "the files are too large. Remove one or more and try again.",
	validation_failed:
		"some fields need changing. Check the fields marked below and try again.",
	cover_unknown:
		"your support plan cannot be checked at the moment. Your text is still here. Try again shortly.",
	reconnect:
		"the connection to your PatchMon account has ended. Copy your text, then connect again or use the portal.",
	access_denied: "the PatchMon portal did not allow it.",
	owner_changed:
		"the account signed in here has changed. Copy your text, then reload the page.",
	session_expired:
		"your session has ended. Try again now that you have signed in.",
	browser_unknown:
		"PatchMon has to check that it's you in this browser. Copy your text before you go to the portal.",
	other_address:
		"tickets open only at this workspace's main address. Copy your text to use it there.",
	owner_unchecked:
		"PatchMon could not check who is signed in. Try again shortly.",
};
NOT_SENT.not_linked = NOT_SENT.reconnect;
NOT_SENT.insufficient_scope = NOT_SENT.reconnect;

const NOT_FOUND = {
	ticket:
		"tickets are not available in PatchMon at the moment. Use the portal.",
	reply:
		"this ticket is not available here any more. Open the portal to continue.",
};

const LOOK = {
	ticket: "Look in your tickets below",
	reply: "Look in the messages above",
};

const refusalReason = (error, what) => {
	const status = error?.response?.status;
	const code = errorCode(error);
	if (status === 429) {
		return `you have sent too many in a short time. Try again ${waitText(retryAfterSeconds(error))}.`;
	}
	if (status === 401) {
		return "PatchMon could not confirm your session. Try again. If you have to sign in first, your text is kept.";
	}
	if (status === 404) return NOT_FOUND[what];
	if (Object.hasOwn(NOT_SENT, code ?? "")) return NOT_SENT[code];
	return status === 413 ? NOT_SENT.too_large : null;
};

export const sendErrorText = (error, what = "ticket", unsure = false) => {
	const status = error?.response?.status;
	const code = errorCode(error);
	const unconfirmed = `PatchMon could not confirm that your ${what} was sent.`;
	const safe = "It cannot be sent twice, even if you change it first.";

	if (code === "transfer_in_progress") {
		return unsure
			? `${TRANSFER_BUSY_TEXT} An earlier try may have been sent.`
			: TRANSFER_BUSY_TEXT;
	}
	if (code === "idempotency_conflict") {
		return `An earlier version of this ${what} was already sent. ${LOOK[what]} to see it. Your changes since then have not been sent.`;
	}
	if (code === "key_expired") {
		return `${unconfirmed} That was about a day ago, so trying again could send it twice. ${LOOK[what]} first.`;
	}
	if (code === "upload_timeout") {
		return `The upload took too long. ${unconfirmed} Try again on a faster connection. ${safe}`;
	}
	const reason = refusalReason(error, what);
	if (reason || (status >= 400 && status < 500)) {
		const text = reason
			? `Your ${what} was not sent, because ${reason}`
			: `Your ${what} was not sent. Try again, or use the portal.`;
		return unsure ? `${text} An earlier try may have been sent.` : text;
	}
	return `${unconfirmed} ${tryAgain(error)} ${safe}`;
};

export const withArrival = ({ data, headers }) => ({
	...data,
	age_on_arrival: ageOnArrival(data?.as_of, headers?.date),
});

const count = (value) => Number.isInteger(value) && value >= 0;

export const coverUsage = (cover) => {
	if (cover?.included === false) return { kind: "none" };
	if (!cover || cover.unknown === true || !count(cover.used)) {
		return { kind: "unknown" };
	}
	if (cover.unlimited === true) return { kind: "unlimited", used: cover.used };
	if (cover.unlimited !== false || !count(cover.allowed)) {
		return { kind: "unknown" };
	}
	return {
		kind: "limited",
		used: cover.used,
		allowed: cover.allowed,
		reached: cover.used >= cover.allowed,
		over: cover.used > cover.allowed,
	};
};

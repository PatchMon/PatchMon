import {
	ageOnArrival,
	errorCode,
	LINK_CHANGED_CODES,
	retryAfterSeconds,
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
	merged: { label: "Joined to another ticket", className: "badge-secondary" },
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
	if (SUPPORT_REFUSAL_CODES.includes(code)) return code;
	return !code && error?.response?.status === 403 ? "forbidden" : null;
};

export const supportView = (status, refusal = null) => {
	if (status?.available !== true) return "hidden";
	if (status.server?.status === "copied") return "copied";
	const { status: person, scopes, can_connect } = status.me ?? {};
	const offer = can_connect === true ? "connect" : "hidden";
	if (person === "reconnect") {
		return can_connect === true ? "reconnect" : "hidden";
	}
	if (person !== "linked" || !scopes?.includes("tickets")) return offer;
	switch (refusal) {
		case null:
			return "tickets";
		case "not_linked":
		case "insufficient_scope":
			return offer;
		case "reconnect":
			return can_connect === true ? "reconnect" : "hidden";
		case "copied":
			return "copied";
		case "support_not_included":
			return "locked";
		default:
			return "hidden";
	}
};

const UNREACHABLE = "The PatchMon portal cannot be reached at the moment.";

const READ_ERROR = {
	not_found: "This ticket is not available here any more.",
	cover_unknown: "Your support plan cannot be checked at the moment.",
};

const tryAgain = (error) => {
	const seconds = retryAfterSeconds(error);
	return seconds === null
		? "Try again shortly."
		: `Try again ${waitText(seconds)}.`;
};

export const readErrorText = (error) => {
	const code = errorCode(error);
	if (error?.response?.status === 429) {
		return `Too many attempts. Try again ${waitText(retryAfterSeconds(error))}.`;
	}
	if (code === "not_found" || error?.response?.status === 404) {
		return READ_ERROR.not_found;
	}
	return `${READ_ERROR[code] ?? UNREACHABLE} ${tryAgain(error)}`;
};

const NOT_SENT = {
	ticket_closed:
		"Your reply was not sent, because this ticket has been closed or joined to another one. Open it in the portal, or raise a new ticket.",
	not_found:
		"Your reply was not sent, because this ticket is not available here any more. Open the portal to continue.",
	support_not_included:
		"Your ticket was not sent, because your plan does not include support tickets.",
	too_large:
		"This was not sent, because the files are too large. Remove one or more and try again.",
	validation_failed:
		"This was not sent. Check the fields marked below and try again.",
	cover_unknown:
		"This was not sent, because your support plan cannot be checked at the moment. Your text is still here.",
	idempotency_conflict:
		"This may have been sent already. Check your tickets before you try again.",
	reconnect:
		"This was not sent, because the connection to your PatchMon account has ended. Copy your text, then connect again or use the portal.",
	access_denied:
		"This was not sent, because the PatchMon portal did not allow it.",
	upload_timeout:
		"The upload took too long. Try again on a faster connection. The same text and files cannot be sent twice.",
};
NOT_SENT.not_linked = NOT_SENT.reconnect;
NOT_SENT.insufficient_scope = NOT_SENT.reconnect;

const UNSURE =
	"PatchMon could not confirm that this was sent. Trying again with the same text and files cannot send it twice.";

export const sendErrorText = (error) => {
	const status = error?.response?.status;
	const code = errorCode(error);
	if (status === 429) {
		return `This was not sent, because you have sent too many in a short time. Try again ${waitText(retryAfterSeconds(error))}.`;
	}
	if (Object.hasOwn(NOT_SENT, code ?? "")) return NOT_SENT[code];
	if (status === 413) return NOT_SENT.too_large;
	if (status === 401) {
		return "This was not sent, because your session has ended. Sign in again to continue.";
	}
	if (status >= 400 && status < 500) {
		return "This was not sent. Try again, or use the portal.";
	}
	const wait = retryAfterSeconds(error);
	return wait === null ? UNSURE : `${UNSURE} Try again ${waitText(wait)}.`;
};

export const withArrival = ({ data, headers }) => ({
	...data,
	age_on_arrival: ageOnArrival(data?.as_of, headers?.date),
});

const count = (value) => Number.isInteger(value) && value >= 0;

export const coverUsage = (cover) => {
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

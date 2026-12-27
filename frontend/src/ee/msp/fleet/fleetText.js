import { formatDate } from "../../../utils/api";
import { humaniseIdentifier } from "../../../utils/humanise";
import { isModuleRequiredBody } from "../../../utils/license";

const pick = (table, key) =>
	Object.hasOwn(table, key ?? "") ? table[key] : undefined;

export const ACTIVE_HOSTS_TEXT =
	"A host counts for 30 days after its last report. A host moved to another server can count twice in that time, and a deleted one can count for up to 30 more days.";

const STATUSES = {
	confirm: {
		label: "Waiting for you",
		badge: "badge-warning",
		about:
			"A server joined with this client's code. Check its address, then confirm it.",
		actions: ["confirm", "not_ours"],
	},
	address_changed: {
		label: "Address changed",
		badge: "badge-warning",
		about:
			"This client now gives another address. Open goes to the old one until you confirm the new one.",
		actions: ["confirm", "remove"],
	},
	paused: {
		label: "Paused",
		badge: "badge-danger",
		about:
			"Two servers report as this client. One of them may be a copy, a restored backup or an attacker. If you know which is which, stop the wrong one and choose Resume. If not, make a new code for the right one.",
		actions: ["resume", "new_code", "remove"],
	},
	not_answering: {
		label: "Not answering",
		badge: "badge-danger",
		about: "No report for 15 minutes. The numbers are the last ones it sent.",
		actions: ["new_code", "remove"],
	},
	ok: { label: "OK", badge: "badge-success", actions: ["remove"] },
	waiting: {
		label: "Waiting to join",
		badge: "badge-primary",
		about: "The code is open and nobody has used it yet.",
		actions: ["cancel_code", "remove"],
	},
	code_expired: {
		label: "Code expired",
		badge: "badge-secondary",
		about: "Nobody used the code in time.",
		actions: ["new_code", "remove"],
	},
	no_code: {
		label: "No code",
		badge: "badge-secondary",
		about: "The last code was cancelled. The client needs a new one to join.",
		actions: ["new_code", "remove"],
	},
	left: {
		label: "Left",
		badge: "badge-secondary",
		about: "The client left your fleet. It needs a new code to come back.",
		actions: ["new_code", "remove"],
	},
	not_ours: {
		label: "Not ours",
		badge: "badge-secondary",
		about: "You said the last server that joined was not this client's.",
		actions: ["new_code", "remove"],
	},
};

export const clientStatus = (client) =>
	pick(STATUSES, client.status) ?? {
		label: humaniseIdentifier(client.status) || "Unknown",
		badge: "badge-secondary",
		actions: ["remove"],
	};

export const clientActions = (client) => {
	const { actions } = clientStatus(client);
	if (!client.code || actions.includes("cancel_code")) return actions;
	return [...actions, "cancel_code"].sort(
		(a, b) => (a === "remove") - (b === "remove"),
	);
};

export const canConfirm = (client) =>
	Boolean(client?.member) && clientStatus(client).actions.includes("confirm");

export const openableAddress = (address) => {
	try {
		const url = new URL(address);
		return url.protocol === "https:" && !url.username && !url.password
			? address
			: null;
	} catch {
		return null;
	}
};

const LICENCE_OWNERS = { own: "Client's own", provided: "Provided by you" };

const LICENCE_STATES = {
	grace: "in its grace period",
	read_only: "read-only",
	invalid: "not valid",
};

export const licenceText = (licence) => {
	if (!licence) return null;
	const { state, owner } = licence;
	if (owner === "none" || state === "unlicensed") return "None";
	const whose = pick(LICENCE_OWNERS, owner);
	if (!whose) return "Unknown";
	if (state === "active") return whose;
	return `${whose}, ${pick(LICENCE_STATES, state) ?? "state not known"}`;
};

export const memberPlace = (member) =>
	member?.address ?? member?.new_address ?? member?.ip ?? null;

const SHARES = {
	address: "The address of this server",
	install_id: "Installation ID",
	version: "Its PatchMon version",
	licence: "The state of its licence, and whose licence it is",
	host_counts: "How many hosts it has, in total and in the last 30 days",
	outdated_hosts: "How many hosts have updates waiting",
	security_updates:
		"How many security updates are waiting, and on how many hosts",
	client_totals: "Totals per client, with their names",
};

export const shareText = (key) => pick(SHARES, key) ?? humaniseIdentifier(key);

export const clientTotalsProblem = ({ problem, clients }) =>
	problem === "too_many_clients"
		? `Totals per client are not sent. This server has ${clients} clients, and either there are too many of them or their names are too long for one report. Everything else is still reported.`
		: "Totals per client are not sent at the moment. Everything else is still reported.";

export const errorCode = (error) => error?.response?.data?.code;

const minutesText = (seconds) => {
	const minutes = Math.ceil(seconds / 60);
	return minutes <= 1 ? "a minute" : `${minutes} minutes`;
};

const rateLimitText = (error) => {
	const seconds = Number(error.response.headers?.["retry-after"]);
	return `Too many attempts. Try again in ${
		seconds > 0 ? minutesText(seconds) : "a few minutes"
	}.`;
};

const COMMON_ERRORS = {
	origin_mismatch:
		"The request was refused because this page is open at another address than the server expects. Open PatchMon at its own URL and try again.",
	fleet_unavailable: "Fleet is not available on this server.",
	unavailable: "The database is not answering. Try again in a moment.",
};

const CLIENT_ERRORS = {
	name_invalid: "Enter a name of up to 100 characters.",
	name_taken: "Another client already has this name.",
	client_not_found: "This client is no longer on the list.",
	home_address_unusable:
		"Set this server's URL to an HTTPS address in Settings and list it in CORS_ORIGIN first.",
	no_open_code: "This client has no open code any more.",
	member_changed:
		"This client changed while you were looking. Check it again before you go on.",
	nothing_to_confirm: "This client is already confirmed.",
	not_paused: "This client is not paused any more.",
};

const JOIN_ERRORS = {
	code_invalid: "This is not a valid join code. Copy it again.",
	already_joined: "Leave the current fleet first.",
	code_used:
		"This code was already used on this server. Ask your provider for a new one.",
	not_joined: "This server is not in a fleet.",
	code_refused:
		"Your provider's PatchMon did not accept this code. Ask for a new one.",
	encryption_unavailable:
		"This server cannot store the fleet token safely, so it did not join. Set AI_ENCRYPTION_KEY, restart PatchMon, then try again.",
};

const errorText = (table, error, fallback) => {
	const status = error?.response?.status;
	const code = errorCode(error);
	if (status === 429) return rateLimitText(error);
	return (
		pick(table, code) ??
		pick(COMMON_ERRORS, code) ??
		(status === 403 ? "You do not have permission to do this." : fallback)
	);
};

export const isLicenceEnded = (error) =>
	isModuleRequiredBody(error?.response?.status, error?.response?.data);

export const clientErrorText = (error, fallback) =>
	isLicenceEnded(error)
		? "This needs an active licence."
		: errorText(CLIENT_ERRORS, error, fallback);

export const unreachableText = (host) =>
	`Could not reach ${host || "your provider's PatchMon"}. Check that it opens over HTTPS from this server, then try again.`;

export const joinErrorText = (error, fallback, host) =>
	errorCode(error) === "home_unreachable"
		? unreachableText(error.response.data.home_host ?? host)
		: errorText(JOIN_ERRORS, error, fallback);

const LAST_JOIN_ERRORS = {
	home_unreachable: "could not be reached",
	code_refused: "did not accept the code",
	rate_limited: "was getting too many requests",
};

export const lastJoinText = ({ code, home_host: host, at }) => {
	const when = at ? ` Last try: ${formatDate(at)}.` : "";
	if (code === "code_invalid") {
		return `the code in PATCHMON_FLEET_JOIN is not a valid join code.${when}`;
	}
	const why = pick(LAST_JOIN_ERRORS, code) ?? "gave no usable answer";
	return `${host || "your provider's PatchMon"} ${why}.${when}`;
};

export const homeAddressText = (address) => {
	if (!address) {
		return "This server's URL in Settings is missing, or it does not start with https://.";
	}
	return `This server's URL is ${address}, but it is not listed in CORS_ORIGIN, so clients would be refused there.`;
};

export const reportErrorText = (code, host) => {
	if (code === "home_unreachable") {
		return `Could not reach ${host}. This server keeps trying.`;
	}
	if (code === "token_unreadable") {
		return "This server can no longer read its fleet token. Leave the fleet and join again.";
	}
	if (code === "rate_limited") {
		return `${host} is getting too many requests. This server tries again by itself.`;
	}
	return `${host} is not accepting reports from this server. Your provider may have paused it, so ask them.`;
};

export const notToldText = (last) =>
	last?.home_told === false
		? `This server was moved or restored from a backup, so ${last.home?.host} was not told. Ask them to remove it from their fleet.`
		: null;

export const endedText = ({ home, ended_at: endedAt, reason }) =>
	reason === "removed"
		? `${home?.host} removed this server from its fleet on ${formatDate(endedAt)}.`
		: `This server left the fleet at ${home?.host} on ${formatDate(endedAt)}.`;

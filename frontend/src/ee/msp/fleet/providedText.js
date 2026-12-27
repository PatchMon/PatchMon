import { formatLicenceDate } from "../../../utils/licenceDisplay";
import { clientErrorText, errorCode } from "./fleetText";

const pick = (table, key) =>
	Object.hasOwn(table, key ?? "") ? table[key] : undefined;

const FAMILY_NOTICES = {
	unknown: "Checking whether licences can be provided...",
	switched_off:
		"Licences for clients are switched off at the moment. Servers that already have one keep working.",
	offline_licence:
		"This server has an offline licence. It needs an online one before it can provide licences for clients.",
	no_msp_licence:
		"This server's licence does not include licences for clients. Contact us.",
	licence_inactive:
		"This server's licence is not active, so it cannot provide new licences for clients.",
	copy_suspected:
		"This server's licence seems to be in use on two servers, so new and ended licences for clients wait. On the right server, choose Connect my server in the portal, or enter the licence key again. That also shuts the copy out.",
	server_copied:
		"This looks like a copy of another server, so it sends nothing about client licences. If you moved PatchMon here, choose Connect my server in the portal, or enter your licence key again under Licence.",
	unreachable:
		"The PatchMon portal did not answer. New licences and changes are sent again by themselves.",
};

export const familyNoticeText = (family) =>
	pick(FAMILY_NOTICES, family?.notice);

const LICENCE_REFUSALS = {
	licences_unknown: () => FAMILY_NOTICES.unknown,
	licences_switched_off: () => FAMILY_NOTICES.switched_off,
	licences_unavailable: (family) =>
		(!canProvide(family) && familyNoticeText(family)) ||
		"This server cannot provide licences for clients at the moment.",
};

export const issueErrorText = (error, family, fallback) => {
	const why = pick(LICENCE_REFUSALS, errorCode(error))?.(family);
	return why
		? `${why} You can create the code without a licence.`
		: clientErrorText(error, fallback);
};

export const canProvide = (family) =>
	Boolean(family) && (!family.notice || family.notice === "unreachable");

export const provideField = (family, provide) =>
	family ? { provide_licence: provide && canProvide(family) } : {};

export const overPool = (family) =>
	family?.hosts != null && family.pool != null && family.hosts > family.pool;

export const familyText = (
	{ hosts, home_hosts: home, min_hosts: min },
	withWorkspaces = false,
) =>
	[
		`Hosts on your licence: ${home} on this server${withWorkspaces ? " with its own workspaces" : ""} and ${hosts - home} on servers that you provide a licence for. Clients with their own licence are not counted.`,
		min > hosts && `Your minimum is ${min} hosts.`,
	]
		.filter(Boolean)
		.join(" ");

const ON_ITS_WAY = { text: "On its way" };
const OWN_OR_MOVED = { text: "Uses its own licence, or was moved" };
const WAITING = {
	overdue: "Waiting: your account has an unpaid invoice.",
	review: "Waiting for PatchMon to approve this licence.",
};

const INSTALL_ERRORS = {
	claim_refused: {
		text: "This client's server could not install the licence. Contact us.",
		attention: true,
	},
	licence_service_unreachable: {
		text: "This client's server cannot reach the PatchMon licence service. It tries again by itself.",
	},
	upgrade_required: {
		text: "This client has to update PatchMon before it can use the licence.",
		attention: true,
	},
	online_disabled: {
		text: "Online licences are switched off on this client's server.",
		attention: true,
	},
	clock_wrong: {
		text: "The clock of this client's server is wrong. It has to be corrected first.",
		attention: true,
	},
};

export const providedLicence = ({ licence, member }) => {
	const reported = member?.summary?.licence?.owner;
	if (!licence || !member) return null;
	const { state, reason } = licence;
	const attention = (text) => ({ text, attention: true });
	if (reason === "mismatch") {
		return attention(
			"This server changed since it joined. Make a new code for this client.",
		);
	}
	if (state === "ended") {
		if (reason === "cloud") {
			return attention(
				"This is a PatchMon Cloud workspace. It can't use a licence from you.",
			);
		}
		return reported === "own"
			? null
			: attention(
					"This client's licence has ended. Make a new code to provide one again.",
				);
	}
	if (reason === "suspended") {
		return attention("Paused by PatchMon. Contact us.");
	}
	if (state === "waiting") {
		const why = pick(WAITING, reason);
		if (why) return attention(why);
	}
	if (state === "issued" && reported === "provided") return null;
	return (
		pick(INSTALL_ERRORS, licence.install_error) ??
		(reported === "unknown" ? OWN_OR_MOVED : ON_ITS_WAY)
	);
};

export const holdsLicence = (client) =>
	Boolean(client.licence) && client.licence.state !== "ended";

export const LICENCE_ENDS_TEXT =
	"The licence you provide ends too, and its PRO features stop within 37 days.";

export const leaveText = ({ home, licence, leaves_only_here: onlyHere }) => {
	const provided = licence?.state === "installed";
	const text = [`This server stops sending its summary to ${home.host}.`];
	if (onlyHere) {
		text.push(
			`It was moved or restored from a backup, so ${home.host} is not told. Ask them to remove it from their fleet.`,
			provided
				? "The licence they provide stays on this server until you choose Remove licence. A day after a move, leaving works as usual again."
				: "Your hosts, data and licence stay as they are.",
		);
	} else {
		text.push(
			provided
				? "PRO features stop straight away, unless you apply your own licence first. Your hosts and data stay."
				: "Your hosts, data and licence stay as they are.",
		);
	}
	return [...text, "To join again you need a new code."].join(" ");
};

const askAfterADay = (whom) => `If it takes more than a day, ask ${whom}.`;

const TRY_ERRORS = {
	claim_refused: (home) => `The licence could not be installed. Ask ${home}.`,
	licence_service_unreachable: () =>
		"This server could not reach the PatchMon licence service. It tries again by itself.",
	upgrade_required: () => "Update PatchMon on this server to use the licence.",
	online_disabled: () =>
		"Online licences are switched off on this server, so it cannot get the licence.",
	clock_wrong: () =>
		"The clock of this server is wrong. Correct it, then the licence can be installed.",
};

const MEMBER_STATES = {
	own: (home) =>
		`This server has its own licence, so it does not use one from ${home}.`,
	own_suspended: (home) =>
		`This server has its own licence, which is suspended. Remove it to use the one from ${home}. ${askAfterADay(home)}`,
	own_file: (home) =>
		`This server's licence comes from PATCHMON_LICENSE_FILE. To use the one from ${home}, remove that setting and restart PatchMon, then choose Remove licence under Apply licence. ${askAfterADay(home)}`,
	clock_wrong: TRY_ERRORS.clock_wrong,
	upgrade_required: TRY_ERRORS.upgrade_required,
};

// The Licence page has its own words for a wrong clock, but only in these cases.
export const clockIsExplained = (status) =>
	Boolean(
		status?.flags?.includes("clock_rollback") ||
			(status?.flags?.includes("refresh_failing") &&
				status.online?.last_error === "clock_slow"),
	);

export const memberLicenceText = (licence, home, clockExplained = false) => {
	if (clockExplained && licence?.state === "clock_wrong") return null;
	if (licence?.state === "on_its_way") {
		const problem =
			clockExplained && licence.last_error === "clock_wrong"
				? undefined
				: pick(TRY_ERRORS, licence.last_error)?.(home);
		return {
			text: `Licence on its way from ${home}. ${askAfterADay("them")}`,
			problem,
		};
	}
	const text = pick(MEMBER_STATES, licence?.state)?.(home);
	return text ? { text } : null;
};

const PROVIDER = "your IT provider";

export const providedByText = (provider) =>
	`Licence provided by ${provider || PROVIDER}`;

export const providedSupportText = (provider) =>
	`Your licence is provided by ${provider || PROVIDER}. Ask them for support.`;

export const providedBillingText = (provider) =>
	`Your licence is provided by ${provider || PROVIDER}, so there is nothing to pay here. Ask them about billing.`;

export const managedText = (manager) =>
	`${manager} looks after this PatchMon. Ask them about PRO features.`;

export const managedSupportText = (manager) =>
	`${manager} looks after this PatchMon. Ask them for support.`;

export const managedBillingText = (manager) =>
	`${manager} looks after this PatchMon, so there is nothing to pay here. Ask them about billing.`;

export const providedRefusalText = (refused, provider) => {
	const end = formatLicenceDate(refused.features_end);
	return [
		end &&
			(refused.features_active
				? `PRO features stay on until ${end}.`
				: `PRO features stopped on ${end}.`),
		`Contact ${provider || PROVIDER}, who provides it, or apply your own licence.`,
	]
		.filter(Boolean)
		.join(" ");
};

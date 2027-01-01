import { loadRetryDelay, shouldRetryLoad } from "./loadErrors";

export const LICENSE_MODULE_REQUIRED_EVENT = "license:module-required";

export const LICENSE_QUERY_KEY = ["license"];

export const ACCOUNT_LINK_QUERY_KEY = [...LICENSE_QUERY_KEY, "account-link"];

export const LICENSE_REFRESH_KEY = ["license", "refresh"];

export const LICENSE_LIMIT_CODES = [
	"host_limit_reached",
	"module_limit_reached",
];

export const LICENCE_SETTINGS_PATH = "/settings/licence";

export const isModuleRequiredBody = (status, data) =>
	(status === 402 || status === 403) && data?.code === "module_not_available";

export const isLicenseEventResponse = (status, data) =>
	isModuleRequiredBody(status, data) ||
	(status === 402 && LICENSE_LIMIT_CODES.includes(data?.code));

export const isLicenseLimitError = (error) =>
	error?.response?.status === 402 &&
	LICENSE_LIMIT_CODES.includes(error?.response?.data?.code);

export const isCalendarBusy = (error) =>
	error?.response?.status === 429 &&
	error?.response?.data?.code === "calendar_busy";

const CALENDAR_BUSY_RETRIES = 3;
const CALENDAR_BUSY_DEFAULT_MS = 5000;

export const calendarBusyDelay = (error) => {
	const seconds = Number(error?.response?.headers?.["retry-after"]);
	return Number.isFinite(seconds) && seconds > 0
		? seconds * 1000
		: CALENDAR_BUSY_DEFAULT_MS;
};

export const shouldRetryQuery = (failureCount, error) => {
	if (isCalendarBusy(error)) return failureCount < CALENDAR_BUSY_RETRIES;
	return (
		error?.response?.status !== 402 && shouldRetryLoad(failureCount, error)
	);
};

export const queryRetryDelay = (failureCount, error) =>
	isCalendarBusy(error)
		? calendarBusyDelay(error)
		: loadRetryDelay(failureCount, error);

export const moduleStatePresent = (state) =>
	state === "active" || state === "read_only";

const ERROR_TEXT = {
	activation_refused: "The licence service refused this key.",
	licence_inactive: "This licence is no longer active.",
	licence_bound_elsewhere:
		"This licence is already in use on another server. Remove it there first, or contact us.",
	no_acceptable_key:
		"This licence was signed with a key this version does not recognise. Update PatchMon, then try again.",
	rate_limited: "Too many attempts. Wait a few minutes and try again.",
	license_server_unreachable:
		"Could not reach the PatchMon licence service. Check this server's outbound connection.",
	license_managed: "Your licence is managed by PatchMon Cloud.",
	leave_fleet_instead: "Leave the fleet to remove this licence.",
	license_env_managed:
		"The licence is supplied by PATCHMON_LICENSE_FILE and cannot be changed here.",
	license_online_disabled: "Online activation is turned off on this server.",
	provision_in_progress:
		"Another licence change is in progress. Try again in a moment.",
	trial_unavailable: "A trial is not available for this server.",
	trial_service_unavailable:
		"Trials are not available right now. Try again later, or contact us.",
	license_service_unavailable:
		"The PatchMon licence service is not available right now. Try again later.",
	invalid_code: "That code is not right.",
	verification_expired: "The code has expired. Request a new one.",
	malformed: "That file is not a PatchMon licence.",
	unknown_kid:
		"This licence was signed with a key this version does not recognise. Update PatchMon, then try again.",
	bad_signature: "The licence file is damaged or has been edited.",
	non_canonical: "The licence file is damaged or has been edited.",
	unknown_field:
		"This licence uses features this version does not understand. Update PatchMon, then try again.",
	class_violation: "This licence file cannot be used on this server.",
	wrong_install:
		"This licence was issued for a different server. Request a new file with this server's install ID.",
	not_yet_valid:
		"This licence is not valid yet. Check this server's clock, or wait until its start date.",
	expired:
		"This licence has expired. If its end date is still ahead, the clock on this server is wrong: correct it before you ask for a new file.",
	unsupported_version:
		"This licence format is newer than this version supports. Update PatchMon, then try again.",
};

export const licenseErrorText = (code) => ERROR_TEXT[code] ?? null;

export const licenseErrorMessage = (error, fallback) => {
	const data = error?.response?.data;
	if (data?.code === "invalid_code" && data.attempts_remaining != null) {
		return `That code is not right. ${data.attempts_remaining} ${
			data.attempts_remaining === 1 ? "attempt" : "attempts"
		} left.`;
	}
	return licenseErrorText(data?.code) ?? data?.error ?? fallback;
};

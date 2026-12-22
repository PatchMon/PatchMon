import {
	accountLinkErrorText,
	errorCode,
	retryAfterSeconds,
	waitText,
} from "./accountLink";
import { formatDate } from "./api";

export const CODE_LENGTH = 6;

export const codeDigits = (value) =>
	value.replace(/\D/g, "").slice(0, CODE_LENGTH);

export const clockText = (value, now = Date.now()) => {
	const date = new Date(value);
	return date.toDateString() === new Date(now).toDateString()
		? date.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })
		: formatDate(date);
};

const CODE_INVALID = {
	wrong_code: "That code is not right. Check the email and type it again.",
	too_many_tries:
		"That was the last try with this code. Ask for a new one below.",
	expired: "This code has expired. Ask for a new one below.",
	used: "This code can no longer be used. Ask for a new one below.",
};

const DENIED = {
	joins_closed:
		"Your company doesn't let people join from PatchMon. Ask your main contact to add you in the portal.",
	declined:
		"Your main contact declined this request. Ask them if you think that is a mistake.",
	full_contact:
		"You already have a full account in the PatchMon portal, so a code is not enough. Continue to the portal instead.",
};

const TEXT = {
	email_unusable:
		"We can't send a code to the email address of your PatchMon account. Change it in your profile, or ask an administrator to.",
	already_linked: "This browser can already show your tickets.",
	account_changed:
		"Your PatchMon account changed in the meantime. Ask for a new code.",
	other_address: "Open PatchMon at its main address to raise tickets.",
	session_ended: "Your session has ended. Sign in again.",
	support_not_included: "Your plan does not include support tickets.",
	user_changed: "Somebody else is signed in to PatchMon in this browser now.",
	not_found: "Codes are not available here at the moment.",
	invalid_request: "Enter the 6 digits from the email.",
};

const pauseReason = (error, code, codeEnds) => {
	if (error.response.status === 429) {
		return codeEnds
			? "Nobody else can join for your company at the moment."
			: "Too many attempts.";
	}
	return code === "cover_unknown"
		? "Your support plan cannot be checked at the moment."
		: "Support cannot be reached at the moment.";
};

const LONG_WAIT_SECONDS = 60 * 60;

// A refused new code leaves the one before it as it was.
const sendPaused = (error, code, now) => {
	const seconds = retryAfterSeconds(error);
	const until = seconds === null ? 0 : now + seconds * 1000;
	const reason =
		error.response.status === 429
			? "No new code can be sent at the moment."
			: pauseReason(error, code, 0);
	const again =
		seconds !== null && seconds > LONG_WAIT_SECONDS
			? `after ${clockText(until, now)}`
			: seconds === null
				? "shortly"
				: waitText(seconds);
	const codeEnds = Date.parse(error.response.data?.code_expires_at) || 0;
	const kept =
		codeEnds > now
			? ` The code you have still works until ${clockText(codeEnds, now)}.`
			: "";
	return { text: `${reason} Try again ${again}.${kept}`, until };
};

const paused = (error, code, now) => {
	const seconds = retryAfterSeconds(error);
	const until = seconds === null ? 0 : now + seconds * 1000;
	const codeEnds = Date.parse(error.response.data?.code_expires_at) || 0;
	const reason = pauseReason(error, code, codeEnds);
	if (codeEnds && until > codeEnds) {
		return {
			text: `${reason} Try again after ${clockText(until, now)}. You will need a new code then.${error.response.status === 429 ? " You can also ask your main contact to add you." : ""}`,
			until,
			codeOver: true,
		};
	}
	return {
		text: `${reason} Try again ${seconds === null ? "shortly" : waitText(seconds)}.${codeEnds ? " Your code still works." : ""}`,
		until,
		keepCode: true,
	};
};

// codeOver: the code cannot be used any more. denied: asking for another one would not help. recheck: the server may know more now.
export const joinFailure = (error, step, now = Date.now()) => {
	const response = error?.response;
	const code = errorCode(error);
	if (!response) {
		return {
			text:
				step === "send"
					? "PatchMon could not confirm that a code was sent. Look in your email before you ask for another."
					: "PatchMon could not confirm your code. Try again.",
			keepCode: true,
			recheck: true,
		};
	}
	if (response.status === 401 && code !== "session_ended") {
		return {
			text: "PatchMon could not confirm your session. Try again.",
			keepCode: true,
			recheck: true,
		};
	}
	const reason = response.data?.reason;
	if (code === "code_invalid") {
		const known = Object.hasOwn(CODE_INVALID, reason ?? "") ? reason : "used";
		return {
			text: CODE_INVALID[known],
			codeOver: known !== "wrong_code",
			recheck: known === "used",
		};
	}
	if (code === "access_denied") {
		return {
			text: Object.hasOwn(DENIED, reason ?? "")
				? DENIED[reason]
				: "You can't join from here. Ask your main contact.",
			denied: true,
			recheck: true,
		};
	}
	if (
		response.status === 429 ||
		["temporarily_unavailable", "cover_unknown"].includes(code)
	) {
		return step === "send"
			? sendPaused(error, code, now)
			: paused(error, code, now);
	}
	if (Object.hasOwn(TEXT, code ?? "")) {
		return {
			text: TEXT[code],
			toProfile: code === "email_unusable",
			codeOver: code === "account_changed",
			recheck: true,
		};
	}
	return { text: accountLinkErrorText(error), keepCode: true, recheck: true };
};

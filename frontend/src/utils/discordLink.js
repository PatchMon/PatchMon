import { errorCode, rateLimitText, retryAfterSeconds } from "./accountLink";

export const CONNECTIONS_PATH = "/settings/profile?tab=connections";
export const DISCORD_NOT_FINISHED_PATH =
	"/settings/profile?discord_linked=false&error=not_finished";
export const DISCORD_LINKED_TEXT = "Discord account linked successfully!";
export const DISCORD_SIGNED_OUT_TEXT =
	"Discord was not linked, because your session has ended. Sign in again, then link Discord from your profile.";

const STARTED_KEY = "discord_link_started_at";
const REAUTH_KEY = "discord_link_reauth_at";
const TTL_MS = 30 * 60 * 1000;

const mark = (key) => {
	try {
		sessionStorage.setItem(key, String(Date.now()));
	} catch {}
};

const clear = (key) => {
	try {
		sessionStorage.removeItem(key);
	} catch {}
};

const isMarked = (key) => {
	try {
		const at = Number(sessionStorage.getItem(key));
		const age = Date.now() - at;
		return at > 0 && age >= 0 && age < TTL_MS;
	} catch {
		return false;
	}
};

export const markDiscordLinkStarted = () => mark(STARTED_KEY);
export const discordLinkStarted = () => isMarked(STARTED_KEY);
export const clearDiscordLinkStarted = () => clear(STARTED_KEY);

export const markDiscordReauth = () => mark(REAUTH_KEY);
export const takeDiscordReauth = () => {
	const marked = isMarked(REAUTH_KEY);
	clear(REAUTH_KEY);
	return marked;
};

const UNLINK_FIRST =
	"Your account already has a Discord account linked. Unlink it first, then link the other one.";
const NOT_LINKED = "Discord was not linked. Try again shortly.";

const RESULT_TEXT = {
	already_linked:
		"That Discord account is linked to another PatchMon user. Use a different Discord account, or unlink it from the other user first.",
	unlink_first: UNLINK_FIRST,
	session_ended:
		"Discord was not linked, because the session that started it has ended. Link it again.",
	not_finished:
		"Discord was not linked. Either you cancelled at Discord or Discord could not confirm your account.",
};

export const discordResultText = (code) =>
	Object.hasOwn(RESULT_TEXT, code ?? "") ? RESULT_TEXT[code] : NOT_LINKED;

const ERROR_TEXT = {
	discord_linked: UNLINK_FIRST,
	password_required: "Enter your current password.",
	invalid_password: "That password is not correct. Try again.",
	tfa_required: "Enter the code from your authenticator app.",
	invalid_tfa_code:
		"That code is not correct or has already been used. Enter a new one.",
	session_ended: DISCORD_SIGNED_OUT_TEXT,
	use_other_address:
		"Discord can only be linked at this PatchMon's main address. Open that address, sign in there if asked, and link Discord from your profile.",
};

export const discordLinkErrorText = (error) => {
	const status = error?.response?.status;
	const code = errorCode(error);
	if (status === 429) return rateLimitText(retryAfterSeconds(error));
	if (Object.hasOwn(ERROR_TEXT, code ?? "")) return ERROR_TEXT[code];
	if (status === 401) return DISCORD_SIGNED_OUT_TEXT;
	if (status === 400) {
		return "Discord sign-in is not turned on here, so Discord cannot be linked. Ask an administrator.";
	}
	return "Discord cannot be linked at the moment. Try again shortly.";
};

export const discordOtherAddress = (error) => {
	if (errorCode(error) !== "use_other_address") return null;
	try {
		const url = new URL(error.response.data.address);
		return ["https:", "http:"].includes(url.protocol) ? url.origin : null;
	} catch {
		return null;
	}
};

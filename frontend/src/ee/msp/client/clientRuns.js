import {
	extraDependencies,
	hasExtraDependencies,
	requestedPackageNames,
} from "../../../utils/patchRun";
import { isProxmox } from "../../../utils/proxmox";
import { canRetryRun, FAILURE_CAUSES } from "../../../utils/runOutcome";
import { restartNote } from "../../../utils/windowsPatching";
import { windowEndText } from "./clientWindow";

const DECIDABLE = ["validated", "pending_approval"];
const STOPPABLE = ["queued", "scheduled", "pending_validation", "running"];

export const runActions = (run, refusedAccess = false) => {
	// Without "own", the server still names only this client's users here.
	const own = run.own ?? Boolean(run.triggered_by_username);
	const lostAccess = own && run.approval?.reason === "no_permission";
	const noAccess = lostAccess || refusedAccess;
	const decide = DECIDABLE.includes(run.status);
	const stop = STOPPABLE.includes(run.status);
	const retry = canRetryRun(run);
	return {
		cause: own ? likelyCause(run) : null,
		lostAccess,
		decide: own && decide && !noAccess,
		stop: own && stop && !noAccess,
		retry: own && retry && !noAccess,
		notYours: !own && (decide || stop || retry),
	};
};

export const DECLINED_BY_PROVIDER =
	"Your provider declined this run. Ask them why.";

// The server names only this client's own users here too.
export const isDeclinedByProvider = (run) =>
	run.status === "declined" && !run.declined_by_username;

// By code only: "evidence" is text from the host's output.
export const likelyCause = (run) => {
	const { cause } = run.failure ?? {};
	if (run.status !== "failed" || cause === "unknown") return null;
	return Object.hasOwn(FAILURE_CAUSES, cause ?? "")
		? FAILURE_CAUSES[cause].title
		: null;
};

const plural = (n, one) => `${n} ${one}${n === 1 ? "" : "s"}`;

const checkLine = (run) => {
	if (run.status !== "validated") {
		return "Not checked first, so what is installed can still change before the patch starts.";
	}
	return hasExtraDependencies(run)
		? `Checked first: it will also install ${plural(extraDependencies(run).length, "other package")}.`
		: "Checked first: the host confirmed what would change.";
};

export const reviewLines = (run, username) => {
	const all = run.patch_type === "patch_all";
	const by = run.triggered_by_username;
	return [
		by && `${by === username ? "You" : by} asked for this patch.`,
		all
			? "All pending updates will be installed."
			: `${plural(requestedPackageNames(run).length, "package")} will be installed.`,
		checkLine(run),
		all &&
			run.status !== "validated" &&
			isProxmox(run.hosts?.os_type) &&
			"This is a Proxmox host, so a full upgrade can also remove packages. Which ones is not known until the patch starts.",
		windowEndText(run, {
			rebootAfter: ["if_required", "always"].includes(run.reboot_policy),
		}),
		restartNote(run.reboot_policy),
	].filter(Boolean);
};

export const stopWarning = (run) => {
	if (run.dry_run)
		return "This is only a check, so nothing has been installed.";
	return run.status === "running"
		? "Updates that are already installed stay installed. While packages are being changed, that step runs to its end first and the run shows as stopping."
		: "Nothing has been installed yet, and this run will not start.";
};

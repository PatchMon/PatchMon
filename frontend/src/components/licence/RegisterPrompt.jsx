import { useQuery } from "@tanstack/react-query";
import { Gift, X } from "lucide-react";
import { useState } from "react";
import { useAuth } from "../../contexts/AuthContext";
import { useSettings } from "../../contexts/SettingsContext";
import { licenseStatusQuery } from "../../queries/pageQueries";
import {
	installUsage,
	portalBaseURL,
	startSignup,
} from "../../utils/licenceSignup";

export const REGISTER_PROMPT_TEXT =
	"Register for free to unlock CVE scanning and macOS on 25 hosts in total";
export const REGISTER_DISMISS_MS = 30 * 24 * 60 * 60 * 1000;

const dismissKey = (userId) =>
	`patchmon.register_prompt_dismissed.${userId || "anonymous"}`;

export const registerPromptDismissed = (userId, now = Date.now()) => {
	try {
		const at = Number(localStorage.getItem(dismissKey(userId)));
		return Number.isFinite(at) && at > 0 && now - at < REGISTER_DISMISS_MS;
	} catch {
		return false;
	}
};

export const dismissRegisterPrompt = (userId, now = Date.now()) => {
	try {
		localStorage.setItem(dismissKey(userId), String(now));
	} catch {}
};

const RegisterButton = ({ portalBase, status }) => (
	<button
		type="button"
		onClick={() =>
			startSignup(portalBase, status.install?.install_id, installUsage(status))
		}
		disabled={!status.install?.install_id}
		className="btn-primary min-h-[44px] w-fit whitespace-nowrap disabled:opacity-50 disabled:cursor-not-allowed"
	>
		Register for free
	</button>
);

export const RegisterCard = ({ portalBase, status }) => (
	<div className="card p-4 sm:p-6 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
		<p className="flex items-center gap-2 text-sm font-medium text-secondary-900 dark:text-white">
			<Gift className="h-5 w-5 flex-shrink-0 text-primary-600 dark:text-primary-400" />
			{REGISTER_PROMPT_TEXT}
		</p>
		<RegisterButton portalBase={portalBase} status={status} />
	</div>
);

export const RegisterBanner = () => {
	const { canManageLicense, entitlements, user } = useAuth();
	const { settings } = useSettings();
	const eligible =
		typeof canManageLicense === "function" &&
		canManageLicense() &&
		entitlements?.state === "unlicensed" &&
		entitlements?.cloud !== true &&
		settings?.admin_mode !== true;
	const { data: status } = useQuery({
		...licenseStatusQuery,
		enabled: eligible,
	});
	const [dismissed, setDismissed] = useState(() =>
		registerPromptDismissed(user?.id),
	);

	if (!eligible || dismissed || !status || status.managed) return null;
	if (status.state !== "unlicensed") return null;

	return (
		<div
			role="status"
			className="mb-4 flex flex-col gap-3 rounded-md border border-primary-200 bg-primary-50 p-3 text-sm text-primary-900 sm:flex-row sm:items-center dark:border-primary-700 dark:bg-primary-900/30 dark:text-primary-100"
		>
			<p className="flex flex-1 min-w-0 items-center gap-2">
				<Gift className="h-5 w-5 flex-shrink-0" />
				{REGISTER_PROMPT_TEXT}
			</p>
			<div className="flex items-center gap-2">
				<RegisterButton portalBase={portalBaseURL(settings)} status={status} />
				<button
					type="button"
					onClick={() => {
						dismissRegisterPrompt(user?.id);
						setDismissed(true);
					}}
					aria-label="Dismiss"
					className="flex min-h-[44px] min-w-[44px] items-center justify-center rounded p-1 hover:bg-primary-100 dark:hover:bg-primary-800/50"
				>
					<X className="h-4 w-4" />
				</button>
			</div>
		</div>
	);
};

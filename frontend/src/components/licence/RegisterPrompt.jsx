import { useQuery } from "@tanstack/react-query";
import { Gift, X } from "lucide-react";
import { useState } from "react";
import { useAuth } from "../../contexts/AuthContext";
import { useSettings } from "../../contexts/SettingsContext";
import { useInWorkspace } from "../../ee/msp/workspaces/useInWorkspace";
import { licenseStatusQuery } from "../../queries/pageQueries";
import {
	COMMUNITY_OFFER_TEXT,
	COMMUNITY_OFFER_TITLE,
} from "../../utils/communityOffer";
import { managerName } from "../../utils/edition";
import {
	installUsage,
	portalBaseURL,
	startSignup,
} from "../../utils/licenceSignup";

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
		Register free
	</button>
);

export const RegisterBanner = () => {
	const { canManageLicense, entitlements, user } = useAuth();
	const { settings } = useSettings();
	const inWorkspace = useInWorkspace();
	const eligible =
		typeof canManageLicense === "function" &&
		canManageLicense() &&
		entitlements?.state === "unlicensed" &&
		entitlements?.cloud !== true &&
		!managerName(entitlements) &&
		settings?.admin_mode !== true &&
		!inWorkspace;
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
				<span className="min-w-0">
					<span className="block font-medium">{COMMUNITY_OFFER_TITLE}</span>
					<span className="block">{COMMUNITY_OFFER_TEXT}</span>
				</span>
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

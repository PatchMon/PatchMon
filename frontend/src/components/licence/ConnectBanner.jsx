import { useQuery } from "@tanstack/react-query";
import { Link2, RefreshCw, X } from "lucide-react";
import { useId, useState } from "react";
import { useAuth } from "../../contexts/AuthContext";
import { useSettings } from "../../contexts/SettingsContext";
import { useAccountConnect } from "../../hooks/useAccountConnect";
import { useLeaveUnsent } from "../../hooks/useLeaveUnsent";
import { accountLinkStatusQuery } from "../../queries/pageQueries";
import { BILLING_PATH, browserView } from "../../utils/accountLink";
import { SUPPORT_PATH } from "../../utils/supportTickets";
import AccountLinkError from "./AccountLinkError";

const STATUS_FRESH_MS = 5 * 60 * 1000;

const dismissKey = (userId) => `patchmon.connect_banner_dismissed.${userId}`;

const isDismissed = (userId) => {
	try {
		return localStorage.getItem(dismissKey(userId)) !== null;
	} catch {
		return false;
	}
};

const keepDismissed = (userId) => {
	try {
		localStorage.setItem(dismissKey(userId), "1");
	} catch {}
};

const offerFor = (status, settings) => {
	const me = status?.me;
	if (
		status?.available !== true ||
		me?.status !== "none" ||
		me.can_connect !== true ||
		browserView(me) !== null
	) {
		return null;
	}
	const billing =
		settings.billing_portal === true && me.missing?.includes("billing");
	const support = me.missing?.includes("tickets");
	if (billing) {
		return {
			what: support ? "billing and support" : "billing",
			returnPath: BILLING_PATH,
		};
	}
	return support ? { what: "support", returnPath: SUPPORT_PATH } : null;
};

const Offer = ({ what, returnPath, onDismiss }) => {
	const titleId = useId();
	const connect = useAccountConnect(returnPath);
	const mayLeave = useLeaveUnsent();
	return (
		<section
			aria-labelledby={titleId}
			className="mb-4 flex flex-col gap-3 rounded-md border border-primary-200 bg-primary-50 p-3 text-sm text-primary-900 dark:border-primary-700 dark:bg-primary-900/30 dark:text-primary-100"
		>
			<div className="flex flex-col gap-3 sm:flex-row sm:items-center">
				<div className="flex min-w-0 flex-1 items-center gap-2">
					<Link2 className="h-5 w-5 flex-shrink-0" aria-hidden="true" />
					<div className="min-w-0">
						<h2 id={titleId} className="font-medium">
							Connect your PatchMon account to see {what} here.
						</h2>
						<p>You sign in to the PatchMon portal, then come straight back.</p>
					</div>
				</div>
				<div className="flex items-center gap-2">
					<button
						type="button"
						onClick={async () => {
							if (await mayLeave()) connect.mutate();
						}}
						disabled={connect.isPending}
						className="btn-primary inline-flex min-h-[44px] w-fit items-center gap-2 whitespace-nowrap disabled:cursor-not-allowed disabled:opacity-50"
					>
						{connect.isPending && (
							<RefreshCw className="h-4 w-4 animate-spin" aria-hidden="true" />
						)}
						Connect
					</button>
					<button
						type="button"
						onClick={onDismiss}
						aria-label="Dismiss the offer to connect your PatchMon account"
						className="flex min-h-[44px] min-w-[44px] items-center justify-center rounded p-1 hover:bg-primary-100 focus:outline-none focus:ring-2 focus:ring-primary-500 dark:hover:bg-primary-800/50"
					>
						<X className="h-4 w-4" aria-hidden="true" />
					</button>
				</div>
			</div>
			{connect.error && (
				<AccountLinkError error={connect.error} returnPath={returnPath} />
			)}
		</section>
	);
};

const ConnectBanner = () => {
	const { user, hasPermission } = useAuth();
	const { settings } = useSettings();
	const userId = user?.id;
	const [dismissedFor, setDismissedFor] = useState(null);
	const enabled =
		Boolean(userId) &&
		settings?.admin_mode === true &&
		hasPermission("can_manage_billing") &&
		dismissedFor !== userId &&
		!isDismissed(userId);
	const { data: status } = useQuery({
		...accountLinkStatusQuery(userId),
		staleTime: STATUS_FRESH_MS,
		enabled,
	});
	const offer = enabled ? offerFor(status, settings) : null;
	if (!offer) return null;

	return (
		<Offer
			{...offer}
			onDismiss={() => {
				keepDismissed(userId);
				setDismissedFor(userId);
			}}
		/>
	);
};

export default ConnectBanner;

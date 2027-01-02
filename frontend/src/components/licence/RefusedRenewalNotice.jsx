import { AlertTriangle } from "lucide-react";
import ProvidedRefusedNotice from "../../ee/msp/fleet/ProvidedRefusedNotice";
import { managedText } from "../../ee/msp/fleet/providedText";
import { usePortalSignup } from "../../hooks/usePortalSignup";
import { refusedRenewalText } from "../../utils/licenceDisplay";
import { portalBaseURL } from "../../utils/licenceSignup";
import PortalButton from "./PortalButton";

const RefusedRenewalNotice = ({ account }) => {
	const { refused, cloud, settings, status, linkTo, manager } = account;
	const portal = usePortalSignup();
	if (!refused) return null;
	if (account.provided) {
		return (
			<ProvidedRefusedNotice refused={refused} provider={account.provider} />
		);
	}

	const newLicence = refused.reason === "revoked" && !cloud;
	const billedElsewhere = cloud && settings?.billing_portal === false;
	const next = manager
		? managedText(manager)
		: newLicence
			? `PRO features ${refused.features_active ? "will need" : "need"} a new licence.`
			: billedElsewhere
				? "Raise a request to ask about it."
				: "Check your account in the PatchMon portal, or ask your main contact.";
	const installId = status.install?.install_id;

	return (
		<div
			role="status"
			className="flex flex-col gap-3 rounded-md border border-danger-200 bg-danger-50 p-3 text-sm text-danger-800 sm:flex-row sm:items-center dark:border-danger-700 dark:bg-danger-900/30 dark:text-danger-200"
		>
			<AlertTriangle className="hidden h-5 w-5 flex-shrink-0 sm:block" />
			<div className="min-w-0 flex-1">
				<p className="font-medium">
					{refused.reason === "revoked"
						? "Your licence has been revoked"
						: "Your licence is suspended"}
				</p>
				<p>
					{refusedRenewalText(refused)} {next}
				</p>
			</div>
			{manager ? null : newLicence ? (
				<button
					type="button"
					onClick={() => portal.signup(status, "Get a new licence")}
					disabled={!installId || portal.busy}
					className="btn-outline min-h-[44px] w-fit disabled:opacity-50 disabled:cursor-not-allowed"
				>
					{portal.text("Get a new licence")}
				</button>
			) : (
				<PortalButton
					href={
						billedElsewhere ? linkTo("raiseRequest") : portalBaseURL(settings)
					}
					screen={billedElsewhere ? "raise_request" : undefined}
				>
					{billedElsewhere ? "Raise a request" : "Open the portal"}
				</PortalButton>
			)}
		</div>
	);
};

export default RefusedRenewalNotice;

import { useMutation } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react";
import AccountBilling from "../../components/licence/AccountBilling";
import HiddenWhileAway from "../../components/licence/HiddenWhileAway";
import {
	LicencePageError,
	LicencePageLoading,
} from "../../components/licence/LicencePageState";
import PlanPageTitle from "../../components/licence/PlanPageTitle";
import PortalButton from "../../components/licence/PortalButton";
import PurchaseWait from "../../components/licence/PurchaseWait";
import RefusedRenewalNotice from "../../components/licence/RefusedRenewalNotice";
import RegisterAction from "../../components/licence/RegisterAction";
import { PortalLinks } from "../../contexts/PortalLinksContext";
import { useToast } from "../../contexts/ToastContext";
import ProvidedCard from "../../ee/msp/fleet/ProvidedCard";
import { providedBillingText } from "../../ee/msp/fleet/providedText";
import { useLicenceAccount } from "../../hooks/useLicenceAccount";
import { usePurchaseWait } from "../../hooks/usePurchaseWait";
import { billingAPI } from "../../utils/api";
import { COMMUNITY_PLAN } from "../../utils/edition";
import {
	installUsage,
	portalBaseURL,
	startSignup,
} from "../../utils/licenceSignup";
import { licenseErrorMessage } from "../../utils/license";

const Card = ({ text, children }) => (
	<div className="card p-4 sm:p-6 flex flex-col gap-4">
		<p className="text-sm text-secondary-700 dark:text-secondary-200">{text}</p>
		{children && <div className="flex flex-wrap gap-2">{children}</div>}
	</div>
);

const PaymentProviderCard = () => {
	const toast = useToast();
	const paymentPortal = useMutation({
		mutationFn: () => billingAPI.createPortalSession().then((res) => res.data),
		onSuccess: (data) => {
			if (typeof data?.url === "string" && data.url.startsWith("https://")) {
				window.location.assign(data.url);
				return;
			}
			toast.error("The payment portal could not be opened.");
		},
		onError: () => toast.error("The payment portal could not be opened."),
	});
	return (
		<Card text="Your payment details are held by our payment provider.">
			<button
				type="button"
				onClick={() => paymentPortal.mutate()}
				disabled={paymentPortal.isPending}
				className="btn-outline min-h-[44px] w-fit inline-flex items-center gap-2"
			>
				{paymentPortal.isPending && (
					<RefreshCw className="h-4 w-4 animate-spin" />
				)}
				Manage payment details
			</button>
		</Card>
	);
};

const SettingsBilling = () => {
	const account = useLicenceAccount();
	const wait = usePurchaseWait();
	const { cloud, entitlements, entitlementsQuery, settings, linkTo } = account;

	const installId = account.status?.install?.install_id;
	const buyPro = account.trialCanBuy && Boolean(installId);
	const packsCard = (label) => (
		<Card text="Packs are bought in the PatchMon portal, which opens in a new tab.">
			<PortalButton
				href={linkTo("addPacks")}
				screen="add_packs"
				onClick={wait.start}
				primary
			>
				{label}
			</PortalButton>
		</Card>
	);

	const billingCard = () => {
		if (!entitlements && entitlementsQuery.error) {
			return (
				<LicencePageError
					title="Error loading billing"
					message={licenseErrorMessage(
						entitlementsQuery.error,
						"Your plan could not be loaded.",
					)}
					onRetry={() => entitlementsQuery.refetch()}
				/>
			);
		}
		if (!entitlements || account.settingsLoading) return <LicencePageLoading />;
		if (account.provided) {
			return <ProvidedCard text={providedBillingText(account.provider)} />;
		}
		if (cloud && typeof settings?.billing_portal !== "boolean") {
			return (
				<LicencePageError
					title="Error loading billing"
					message="Your billing details could not be loaded."
					onRetry={() => account.refetchSettings()}
				/>
			);
		}
		if (cloud && !settings.billing_portal) {
			return <PaymentProviderCard />;
		}
		if (!account.refused && cloud && entitlements.plan === "cloud_free") {
			return packsCard("Add packs");
		}
		if (account.unregistered) {
			return (
				<Card text="Register this server for free to connect it to the PatchMon portal, where billing is managed.">
					<RegisterAction account={account} label="Register to connect" />
				</Card>
			);
		}
		if (!account.refused && !cloud && entitlements.plan === COMMUNITY_PLAN) {
			return packsCard("Buy packs");
		}
		return (
			<Card text="Your plan, payment methods and invoices are managed in the PatchMon portal. It shows payment methods and invoices only to your Primary or Billing contact.">
				{buyPro && (
					<button
						type="button"
						onClick={() =>
							startSignup(
								portalBaseURL(settings),
								installId,
								installUsage(account.status),
							)
						}
						className="btn-primary min-h-[44px]"
					>
						Buy PRO
					</button>
				)}
				<PortalButton href={portalBaseURL(settings)} primary={!buyPro}>
					Open in portal
				</PortalButton>
				<PortalButton href={linkTo("paymentMethods")} screen="payment_methods">
					Payment methods
				</PortalButton>
				<PortalButton href={linkTo("invoices")} screen="invoices">
					Invoices
				</PortalButton>
			</Card>
		);
	};

	return (
		<PortalLinks enabled={account.usesPortal}>
			<div className="flex flex-col gap-6">
				<PlanPageTitle title="Billing" account={account} />
				<RefusedRenewalNotice account={account} />
				<PurchaseWait wait={wait} />
				{billingCard()}
				{entitlements && !account.settingsLoading && (
					<HiddenWhileAway>
						<AccountBilling
							portalShowsBilling={entitlements.plan !== "cloud_free"}
							licenceTermEnd={account.status?.licence?.term_end}
							enabled={
								cloud &&
								account.canManageBilling &&
								settings?.billing_portal === true
							}
							invoicesHref={linkTo("invoices")}
						/>
					</HiddenWhileAway>
				)}
			</div>
		</PortalLinks>
	);
};

export default SettingsBilling;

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
import {
	managedBillingText,
	providedBillingText,
} from "../../ee/msp/fleet/providedText";
import { useLicenceAccount } from "../../hooks/useLicenceAccount";
import { usePurchaseWait } from "../../hooks/usePurchaseWait";
import { billingAPI } from "../../utils/api";
import { portalBaseURL } from "../../utils/licenceSignup";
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
	const { cloud, entitlements, entitlementsQuery, settings } = account;
	const inPortal =
		Boolean(entitlements) &&
		!account.settingsLoading &&
		!account.unregistered &&
		!account.provided &&
		!account.manager &&
		(!cloud || settings?.billing_portal === true);

	const billing = () => {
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
		if (account.manager) {
			return <ProvidedCard text={managedBillingText(account.manager)} />;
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
		if (account.unregistered) {
			return (
				<Card text="Register this server for free to connect it to the PatchMon portal, where billing is managed.">
					<RegisterAction account={account} label="Register to connect" />
				</Card>
			);
		}
		if (!inPortal) return <PaymentProviderCard />;
		return (
			<HiddenWhileAway>
				<AccountBilling
					enabled={cloud && account.canManageBilling}
					account={account}
					onOpenPlan={wait.start}
				/>
			</HiddenWhileAway>
		);
	};

	return (
		<PortalLinks enabled={account.usesPortal}>
			<div className="flex flex-col gap-6">
				<PlanPageTitle title="Billing" account={account}>
					{inPortal && (
						<PortalButton href={portalBaseURL(settings)} screen="home">
							Open portal
						</PortalButton>
					)}
				</PlanPageTitle>
				<RefusedRenewalNotice account={account} />
				<PurchaseWait wait={wait} />
				{billing()}
			</div>
		</PortalLinks>
	);
};

export default SettingsBilling;

import { useMutation } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react";
import {
	LicencePageError,
	LicencePageLoading,
} from "../../components/licence/LicencePageState";
import PortalButton from "../../components/licence/PortalButton";
import PurchaseWait from "../../components/licence/PurchaseWait";
import { useToast } from "../../contexts/ToastContext";
import { useLicenceAccount } from "../../hooks/useLicenceAccount";
import { usePurchaseWait } from "../../hooks/usePurchaseWait";
import { billingAPI } from "../../utils/api";
import { COMMUNITY_PLAN, editionBadge } from "../../utils/edition";
import {
	installUsage,
	portalBaseURL,
	startSignup,
} from "../../utils/licenceSignup";
import { licenseErrorMessage } from "../../utils/license";

const Card = ({ plan, text, children }) => (
	<div className="card p-4 sm:p-6 flex flex-col gap-4">
		{plan && (
			<p className="text-lg font-medium text-secondary-900 dark:text-white">
				{plan}
			</p>
		)}
		<p className="text-sm text-secondary-700 dark:text-secondary-200">{text}</p>
		{children && <div className="flex flex-wrap gap-2">{children}</div>}
	</div>
);

const PaymentProviderCard = ({ plan }) => {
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
		<Card
			plan={plan}
			text="Your payment details are held by our payment provider."
		>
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

const RegisterCard = ({ plan, account }) => {
	const { canManageLicence, settings, status, statusQuery } = account;
	const text =
		"Register this server for free to connect it to the PatchMon portal, where billing is managed.";
	if (!canManageLicence) {
		return (
			<Card
				plan={plan}
				text={`${text} Ask someone who can manage the licence to register it.`}
			/>
		);
	}
	if (statusQuery.error && !status) {
		return (
			<LicencePageError
				title="Error loading licence"
				message={licenseErrorMessage(
					statusQuery.error,
					"The licence status could not be loaded.",
				)}
				onRetry={() => statusQuery.refetch()}
			/>
		);
	}
	return (
		<Card plan={plan} text={text}>
			<button
				type="button"
				onClick={() =>
					startSignup(
						portalBaseURL(settings),
						status.install.install_id,
						installUsage(status),
					)
				}
				disabled={!status?.install?.install_id}
				className="btn-primary min-h-[44px] w-fit disabled:opacity-50 disabled:cursor-not-allowed"
			>
				Register to connect
			</button>
		</Card>
	);
};

const SettingsBilling = () => {
	const account = useLicenceAccount();
	const wait = usePurchaseWait();
	const { cloud, entitlements, entitlementsQuery, settings, linkTo } = account;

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

	const plan = editionBadge(entitlements)?.label;
	const packsCard = (label) => (
		<Card
			plan={plan}
			text="Packs are bought in the PatchMon portal, which opens in a new tab."
		>
			<PortalButton href={linkTo("addPacks")} onClick={wait.start} primary>
				{label}
			</PortalButton>
		</Card>
	);

	const billingCard = () => {
		if (cloud && settings?.billing_portal !== true) {
			return <PaymentProviderCard plan={plan} />;
		}
		if (cloud && entitlements.plan === "cloud_free") {
			return packsCard("Add packs");
		}
		if (!cloud && entitlements.state === "unlicensed") {
			return <RegisterCard plan={plan} account={account} />;
		}
		if (!cloud && entitlements.plan === COMMUNITY_PLAN) {
			return packsCard("Buy packs");
		}
		return (
			<Card
				plan={plan}
				text="Your plan, payment methods and invoices are managed in the PatchMon portal."
			>
				<PortalButton href={portalBaseURL(settings)} primary>
					Open in portal
				</PortalButton>
				<PortalButton href={linkTo("paymentMethods")}>
					Payment methods
				</PortalButton>
				<PortalButton href={linkTo("invoices")}>Invoices</PortalButton>
			</Card>
		);
	};

	return (
		<div className="flex flex-col gap-6">
			<PurchaseWait wait={wait} />
			{billingCard()}
		</div>
	);
};

export default SettingsBilling;

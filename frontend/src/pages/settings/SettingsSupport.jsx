import { useQuery } from "@tanstack/react-query";
import { BookOpen, ExternalLink } from "lucide-react";
import { Link } from "react-router-dom";
import { useCommunityLinks } from "../../components/CommunityLinks";
import DiscordIcon from "../../components/DiscordIcon";
import HiddenWhileAway from "../../components/licence/HiddenWhileAway";
import {
	LicencePageError,
	LicencePageLoading,
} from "../../components/licence/LicencePageState";
import PlanPageTitle from "../../components/licence/PlanPageTitle";
import PortalButton from "../../components/licence/PortalButton";
import PurchaseWait from "../../components/licence/PurchaseWait";
import RefusedRenewalNotice from "../../components/licence/RefusedRenewalNotice";
import SupportTickets from "../../components/support/SupportTickets";
import { LockedCard } from "../../components/support/TicketsCard";
import { PortalLinks } from "../../contexts/PortalLinksContext";
import ProvidedCard from "../../ee/msp/fleet/ProvidedCard";
import {
	managedSupportText,
	providedSupportText,
} from "../../ee/msp/fleet/providedText";
import { useLicenceAccount } from "../../hooks/useLicenceAccount";
import { usePurchaseWait } from "../../hooks/usePurchaseWait";
import { licenseSupportQuery } from "../../queries/pageQueries";
import { portalBaseURL } from "../../utils/licenceSignup";
import { licenseErrorMessage } from "../../utils/license";
import { supportAccess, supportPlanLabel } from "../../utils/supportAccess";

const HELP_LINKS = [
	{
		id: "docs",
		label: "Documentation",
		text: "Guides for installing, running and connecting PatchMon.",
		url: "https://patchmon.net/docs",
		icon: BookOpen,
	},
	{
		id: "discord",
		label: "Discord",
		text: "Ask the PatchMon community.",
		url: "https://patchmon.net/discord",
		icon: DiscordIcon,
	},
];

const HelpLinks = () => {
	const { links } = useCommunityLinks();
	return (
		<div className="card p-4 sm:p-6 flex flex-col gap-4">
			<h2 className="text-lg font-medium text-secondary-900 dark:text-white">
				Help for everyone
			</h2>
			<div className="grid gap-3 sm:grid-cols-2">
				{HELP_LINKS.map(({ id, label, text, url, icon: Icon }) => (
					<a
						key={id}
						href={links.find((l) => l.id === id)?.url || url}
						target="_blank"
						rel="noopener noreferrer"
						className="flex min-h-[44px] items-center gap-3 rounded-lg border border-secondary-200 p-3 transition-colors hover:bg-secondary-50 dark:border-secondary-600 dark:hover:bg-secondary-700"
					>
						<Icon
							className="h-5 w-5 flex-shrink-0 text-primary-600 dark:text-primary-400"
							aria-hidden="true"
						/>
						<span className="min-w-0 flex-1">
							<span className="block text-sm font-medium text-secondary-900 dark:text-white">
								{label}
							</span>
							<span className="block text-sm text-secondary-600 dark:text-secondary-300">
								{text}
							</span>
						</span>
						<ExternalLink
							className="h-4 w-4 flex-shrink-0 text-secondary-400"
							aria-hidden="true"
						/>
						<span className="sr-only">(opens in a new tab)</span>
					</a>
				))}
			</div>
		</div>
	);
};

const SettingsSupport = () => {
	const account = useLicenceAccount();
	const wait = usePurchaseWait();
	const supportQuery = useQuery(licenseSupportQuery);
	const { entitlements, entitlementsQuery, linkTo } = account;

	const requests = () => {
		const error =
			(!entitlements && entitlementsQuery.error) ||
			(!supportQuery.data && supportQuery.error);
		if (error) {
			return (
				<LicencePageError
					title="Error loading support"
					message={licenseErrorMessage(
						error,
						"Your support plan could not be loaded.",
					)}
					onRetry={() => {
						if (!entitlements) entitlementsQuery.refetch();
						if (!supportQuery.data) supportQuery.refetch();
					}}
				/>
			);
		}
		if (!entitlements || !supportQuery.data || account.settingsLoading) {
			return <LicencePageLoading />;
		}
		if (account.provided) {
			return <ProvidedCard text={providedSupportText(account.provider)} />;
		}
		if (account.manager) {
			return <ProvidedCard text={managedSupportText(account.manager)} />;
		}
		if (account.inactive && account.refused) {
			return <LockedCard text="Support tickets need an active licence." />;
		}
		if (account.inactive) {
			const text =
				"Your licence isn't active on this server. Any support it includes comes back when it is.";
			return account.canManageLicence ? (
				<LockedCard text={text}>
					<Link
						to="/settings/licence"
						className="btn-primary inline-flex min-h-[44px] w-fit items-center"
					>
						Open Licence settings
					</Link>
				</LockedCard>
			) : (
				<LockedCard text={`${text} Ask your admin to check the licence.`} />
			);
		}
		const access = supportAccess(
			{ ...entitlements, cloud: account.cloud },
			supportQuery.data.support_tier,
		);
		const canBuy = account.canManageLicence || account.canManageBilling;
		const lockedCard = (text) =>
			canBuy ? (
				<LockedCard text={text}>
					<PortalButton
						href={linkTo("supportPlans")}
						screen="support_plans"
						onClick={account.unregistered ? undefined : wait.start}
						primary
					>
						{supportPlanLabel(entitlements)}
					</PortalButton>
				</LockedCard>
			) : (
				<LockedCard text={`${text} Ask your admin to add support.`} />
			);
		if (access.unknown) {
			return (
				<LockedCard
					title="Your support plan"
					badge="Not shown here"
					text="An offline licence file does not say which support plan you have, so PatchMon cannot show it. Any support you bought still applies."
				>
					<p className="text-sm text-secondary-700 dark:text-secondary-200">
						To reach us, raise a request in the PatchMon portal, or email{" "}
						<a
							href="mailto:support@patchmon.net"
							className="text-primary-600 underline dark:text-primary-400"
						>
							support@patchmon.net
						</a>
						. You can do either from any computer with internet access.
					</p>
					<PortalButton
						href={linkTo("raiseRequest")}
						screen="raise_request"
						primary
					>
						Raise a request
					</PortalButton>
				</LockedCard>
			);
		}
		if (!access.open) {
			return lockedCard("Raising a ticket needs a support plan.");
		}
		return (
			<HiddenWhileAway>
				<SupportTickets
					enabled={account.cloud && account.canUseSupport}
					access={access}
					raiseHref={linkTo("raiseRequest")}
					portalHref={portalBaseURL(account.settings)}
					plansHref={canBuy ? linkTo("supportPlans") : null}
					onPlans={wait.start}
					lockedCard={lockedCard("Your plan does not include support tickets.")}
				/>
			</HiddenWhileAway>
		);
	};

	return (
		<PortalLinks enabled={account.usesPortal}>
			<div className="flex flex-col gap-6">
				<PlanPageTitle title="Support" account={account}>
					{account.cloud &&
						account.canUseSupport &&
						!account.settingsLoading && (
							<PortalButton
								href={portalBaseURL(account.settings)}
								screen="home"
							>
								Open portal
							</PortalButton>
						)}
				</PlanPageTitle>
				<RefusedRenewalNotice account={account} />
				<PurchaseWait wait={wait} />
				{requests()}
				<HelpLinks />
			</div>
		</PortalLinks>
	);
};

export default SettingsSupport;

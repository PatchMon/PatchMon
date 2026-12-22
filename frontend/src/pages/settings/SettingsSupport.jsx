import { useQuery } from "@tanstack/react-query";
import { BookOpen, ExternalLink, LifeBuoy, Lock } from "lucide-react";
import { Link } from "react-router-dom";
import { useCommunityLinks } from "../../components/CommunityLinks";
import DiscordIcon from "../../components/DiscordIcon";
import {
	LicencePageError,
	LicencePageLoading,
} from "../../components/licence/LicencePageState";
import PlanPageTitle from "../../components/licence/PlanPageTitle";
import PortalButton from "../../components/licence/PortalButton";
import PurchaseWait from "../../components/licence/PurchaseWait";
import { useLicenceAccount } from "../../hooks/useLicenceAccount";
import { usePurchaseWait } from "../../hooks/usePurchaseWait";
import { licenseSupportQuery } from "../../queries/pageQueries";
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

const OpenCard = ({ access, href }) => (
	<div className="card p-4 sm:p-6 flex flex-col gap-4">
		<h2 className="flex items-center gap-2 text-lg font-medium text-secondary-900 dark:text-white">
			<LifeBuoy
				className="h-5 w-5 text-primary-600 dark:text-primary-400"
				aria-hidden="true"
			/>
			Support tickets
		</h2>
		<div className="text-sm text-secondary-700 dark:text-secondary-200">
			<p className="font-medium">{access.text}</p>
			<p>Tickets are raised in the PatchMon portal.</p>
		</div>
		<PortalButton href={href} primary>
			Raise a request
		</PortalButton>
	</div>
);

const LockedCard = ({ text, children }) => (
	<div
		data-testid="support-locked"
		className="card border border-dashed border-secondary-300 p-4 sm:p-6 flex flex-col gap-4 dark:border-secondary-500"
	>
		<div className="flex flex-wrap items-center gap-2">
			<h2 className="flex items-center gap-2 text-lg font-medium text-secondary-500 dark:text-secondary-300">
				<Lock className="h-5 w-5" aria-hidden="true" />
				Support tickets
			</h2>
			<span className="badge-secondary">Locked</span>
		</div>
		<p className="text-sm text-secondary-700 dark:text-secondary-200">{text}</p>
		{children}
	</div>
);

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
		if (access.open) {
			return <OpenCard access={access} href={linkTo("raiseRequest")} />;
		}
		const text = "Raising a ticket needs a support plan.";
		return account.canManageLicence || account.canManageBilling ? (
			<LockedCard text={text}>
				<PortalButton
					href={linkTo("supportPlans")}
					onClick={account.unregistered ? undefined : wait.start}
					primary
				>
					{supportPlanLabel(entitlements)}
				</PortalButton>
			</LockedCard>
		) : (
			<LockedCard text={`${text} Ask your admin to add support.`} />
		);
	};

	return (
		<div className="flex flex-col gap-6">
			<PlanPageTitle title="Support" account={account} />
			<PurchaseWait wait={wait} />
			{requests()}
			<HelpLinks />
		</div>
	);
};

export default SettingsSupport;

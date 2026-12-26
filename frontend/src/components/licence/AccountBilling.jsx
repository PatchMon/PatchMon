import { RefreshCw } from "lucide-react";
import { useEffect, useRef } from "react";
import { useAccountLink } from "../../hooks/useAccountLink";
import {
	accountLinkErrorText,
	COPIED_TEXT,
	canAddBilling,
} from "../../utils/accountLink";
import { planView } from "../../utils/planView";
import { Invoices, PaymentCard } from "./BillingFigures";
import BrowserProof from "./BrowserProof";
import ConnectAccount from "./ConnectAccount";
import { LicencePageError } from "./LicencePageState";
import Panel from "./Panel";
import PlanCard from "./PlanCard";
import PortalButton from "./PortalButton";
import StaleNotice from "./StaleNotice";

const IN_PORTAL = "Payment and invoices";
const OPEN_THERE = "You can still open them in the portal.";

const oldestStale = (queries) =>
	queries
		.filter((q) => q.data && (q.data.stale || q.isRefetchError))
		.map((q) => q.data.as_of)
		.sort()[0];

const PortalScreens = ({ linkTo }) => (
	<div className="mt-auto flex flex-wrap gap-2">
		<PortalButton href={linkTo("paymentMethods")} screen="payment_methods">
			Payment methods
		</PortalButton>
		<PortalButton href={linkTo("invoices")} screen="invoices">
			Invoices
		</PortalButton>
	</div>
);

const LoadingFigures = () => (
	<div className="page-fallback-delayed flex items-center gap-2" role="status">
		<RefreshCw
			className="h-5 w-5 animate-spin text-primary-600"
			aria-hidden="true"
		/>
		<span className="text-sm text-secondary-700 dark:text-secondary-200">
			Loading your billing details
		</span>
	</div>
);

const WithoutFigures = ({ link, focus, screens }) => {
	const { view, status, checking, summary, refetchBilling } = link;
	const canConnect = canAddBilling(status?.me);
	switch (view) {
		case "connect":
			return (
				<Panel title="See your billing here">
					<ConnectAccount />
					{screens}
				</Panel>
			);
		case "browser_unknown":
		case "other_address":
			return (
				<BrowserProof view={view} mainUrl={status.me.main_url} focus={focus}>
					{screens}
				</BrowserProof>
			);
		case "reconnect":
			return (
				<Panel
					title="Connect again"
					text={
						canConnect || checking
							? "The connection to your PatchMon account has ended."
							: "The connection to your PatchMon account has ended, and it cannot be made again at the moment. Try again later."
					}
				>
					{canConnect && <ConnectAccount />}
					{screens}
				</Panel>
			);
		case "ask_contact":
			return (
				<Panel
					title="Ask your company's main contact"
					text={`${status.me.as ? `You are connected as ${status.me.as}, which` : "Your PatchMon account"} does not have access to billing. Only your company's Primary or Billing contact can see it.${canConnect ? " Once you have been given access, connect again." : ""}`}
				>
					{canConnect && <ConnectAccount />}
					{screens}
				</Panel>
			);
		case "not_included":
			return (
				<Panel
					title="Billing is not part of your connection"
					text={`Your PatchMon account is connected, but PatchMon cannot show your billing details at the moment. ${OPEN_THERE}`}
				>
					{screens}
				</Panel>
			);
		case "copied":
			return (
				<Panel title="This server cannot connect" text={COPIED_TEXT}>
					{screens}
				</Panel>
			);
		case "refused":
			return (
				<Panel
					title="Your billing details are not available here"
					text={`The PatchMon portal did not allow PatchMon to show them. ${OPEN_THERE}`}
				>
					{screens}
				</Panel>
			);
		case "figures":
			return (
				<Panel title={IN_PORTAL}>
					{summary.isFetching ? (
						<LoadingFigures />
					) : (
						<LicencePageError
							title="Your billing details could not be loaded"
							message={accountLinkErrorText(summary.error)}
							onRetry={refetchBilling}
						/>
					)}
					{screens}
				</Panel>
			);
		default:
			return (
				<Panel
					title={IN_PORTAL}
					text="Your payment methods and invoices are in the PatchMon portal."
				>
					{screens}
				</Panel>
			);
	}
};

const AccountBilling = ({ enabled, account, onOpenPlan }) => {
	const { linkTo } = account;
	const link = useAccountLink(enabled);
	const { view, status, summary, invoices, page, setPage } = link;
	const hadFigures = useRef(false);
	useEffect(() => {
		if (view === "figures") hadFigures.current = true;
	}, [view]);

	const figures = view === "figures" ? summary.data : undefined;
	const plan = planView(account, figures && (figures.plan ?? null));
	const staleSince = figures && oldestStale([summary, invoices]);
	const company = status?.server?.company;
	const as = status?.me?.as;

	return (
		<>
			{staleSince && (
				<StaleNotice
					since={staleSince}
					text="The latest figures cannot be loaded at the moment."
					waitMs={link.waitMs}
					fetching={summary.isFetching || invoices.isFetching}
					onRetry={link.refetchBilling}
				/>
			)}
			<div className="grid grid-cols-1 gap-6 xl:grid-cols-2">
				<PlanCard account={account} view={plan} onOpen={onOpenPlan} />
				{figures ? (
					<PaymentCard
						card={figures.card}
						directDebit={figures.direct_debit === true}
						inTrial={plan.inTrial}
						href={linkTo("paymentMethods")}
					/>
				) : (
					<WithoutFigures
						link={link}
						focus={hadFigures.current}
						screens={<PortalScreens linkTo={linkTo} />}
					/>
				)}
			</div>
			{figures && (
				<Invoices
					query={invoices}
					summary={figures}
					page={page}
					onPage={setPage}
					href={linkTo("invoices")}
					beforeFirst={plan.action === "choose" || plan.action === "add"}
				/>
			)}
			{figures && as && (
				<p className="break-words text-xs text-secondary-600 dark:text-secondary-300">
					Connected as {as}
					{company ? ` for ${company}` : ""}.
				</p>
			)}
		</>
	);
};

export default AccountBilling;

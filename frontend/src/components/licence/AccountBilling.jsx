import { useAccountLink } from "../../hooks/useAccountLink";
import { COPIED_TEXT } from "../../utils/accountLink";
import BillingFigures from "./BillingFigures";
import ConnectAccount from "./ConnectAccount";

const Panel = ({ title, text, children }) => (
	<section className="card p-4 sm:p-6 flex flex-col gap-4">
		<h2 className="text-lg font-medium text-secondary-900 dark:text-white">
			{title}
		</h2>
		{text && (
			<p className="break-words text-sm text-secondary-700 dark:text-secondary-200">
				{text}
			</p>
		)}
		{children}
	</section>
);

const AccountBilling = ({ enabled, licenceTermEnd, portalShowsBilling }) => {
	const link = useAccountLink(enabled);
	const { view, status, checking } = link;
	const openThere = portalShowsBilling
		? " You can still open them in the portal."
		: "";
	const canConnect = status?.me?.can_connect === true;

	switch (view) {
		case "connect":
			return (
				<Panel title="See your billing here">
					<ConnectAccount />
				</Panel>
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
				</Panel>
			);
		case "ask_contact":
			return (
				<Panel
					title="Ask your company's main contact"
					text={`${status.me.as ? `You are connected as ${status.me.as}, which` : "Your PatchMon account"} does not have access to billing. Only your company's Primary or Billing contact can see it.${canConnect ? " Once you have been given access, connect again." : ""}`}
				>
					{canConnect && <ConnectAccount />}
				</Panel>
			);
		case "not_included":
			return (
				<Panel
					title="Billing is not part of your connection"
					text={`Your PatchMon account is connected, but PatchMon cannot show your billing details at the moment.${openThere}`}
				/>
			);
		case "copied":
			return <Panel title="This server cannot connect" text={COPIED_TEXT} />;
		case "refused":
			return (
				<Panel
					title="Your billing details are not available here"
					text={`The PatchMon portal did not allow PatchMon to show them.${openThere}`}
				/>
			);
		case "figures":
			return <BillingFigures link={link} licenceTermEnd={licenceTermEnd} />;
		default:
			return null;
	}
};

export default AccountBilling;

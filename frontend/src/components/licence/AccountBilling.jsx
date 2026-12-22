import { useEffect, useRef } from "react";
import { useAccountLink } from "../../hooks/useAccountLink";
import { COPIED_TEXT, canAddBilling } from "../../utils/accountLink";
import BillingFigures from "./BillingFigures";
import BrowserProof from "./BrowserProof";
import ConnectAccount from "./ConnectAccount";
import Panel from "./Panel";

const AccountBilling = ({
	enabled,
	licenceTermEnd,
	portalShowsBilling,
	invoicesHref,
}) => {
	const link = useAccountLink(enabled);
	const { view, status, checking } = link;
	const hadFigures = useRef(false);
	useEffect(() => {
		if (view === "figures") hadFigures.current = true;
	}, [view]);
	const openThere = portalShowsBilling
		? " You can still open them in the portal."
		: "";
	const canConnect = canAddBilling(status?.me);

	switch (view) {
		case "connect":
			return (
				<Panel title="See your billing here">
					<ConnectAccount />
				</Panel>
			);
		case "browser_unknown":
		case "other_address":
			return (
				<BrowserProof
					view={view}
					mainUrl={status.me.main_url}
					focus={hadFigures.current}
				/>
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
			return (
				<BillingFigures
					link={link}
					licenceTermEnd={licenceTermEnd}
					invoicesHref={invoicesHref}
				/>
			);
		default:
			return null;
	}
};

export default AccountBilling;

import {
	BILLING_PATH,
	mainAddress,
	returnPathLabel,
} from "../../utils/accountLink";
import ConnectAccount from "./ConnectAccount";
import Panel from "./Panel";
import PortalButton from "./PortalButton";

const BrowserProof = ({
	view,
	mainUrl,
	focus,
	what = "billing",
	returnPath = BILLING_PATH,
	children,
}) => {
	const isBilling = what === "billing";
	if (view === "browser_unknown") {
		return (
			<Panel title="Show that it's you" focus={focus}>
				<ConnectAccount
					returnPath={returnPath}
					text={`You're signed in to PatchMon. Your ${what} ${isBilling ? "needs" : "need"} one more step in this browser: continue to the PatchMon portal, and you come straight back to this page. PatchMon then remembers this browser for 180 days. On a shared computer, use a private window.`}
					label="Continue to the portal"
				/>
				{children}
			</Panel>
		);
	}
	const address = mainAddress(mainUrl);
	const opens = isBilling ? "Your billing opens" : "Your tickets open";
	return (
		<Panel
			focus={focus}
			title={`See your ${what} at the main address`}
			text={`${opens} only at this workspace's main address${address ? `, ${new URL(address).host}` : ""}. You may have to sign in there.`}
		>
			{address && (
				<PortalButton href={`${address}${returnPath}`}>
					Open {returnPathLabel(returnPath)} there
				</PortalButton>
			)}
			{children}
		</Panel>
	);
};

export default BrowserProof;

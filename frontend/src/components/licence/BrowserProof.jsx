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
	what = "billing",
	returnPath = BILLING_PATH,
}) => {
	if (view === "browser_unknown") {
		return (
			<Panel title="Show that it's you">
				<ConnectAccount
					returnPath={returnPath}
					text={`To see your ${what} here, sign in to the PatchMon portal from this browser. You come straight back to this page, and PatchMon remembers this browser for 180 days.`}
					label="Continue to the portal"
				/>
			</Panel>
		);
	}
	const address = mainAddress(mainUrl);
	const opens = what === "billing" ? "Your billing opens" : "Your tickets open";
	return (
		<Panel
			title={`See your ${what} at the main address`}
			text={`${opens} only at this workspace's main address${address ? `, ${new URL(address).host}` : ""}. You may have to sign in there.`}
		>
			{address && (
				<PortalButton href={`${address}${returnPath}`}>
					Open {returnPathLabel(returnPath)} there
				</PortalButton>
			)}
		</Panel>
	);
};

export default BrowserProof;

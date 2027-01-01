import { upgradeMethod } from "../../utils/proxmox";
import CutText, { ONE_LINE } from "../ui/CutText";
import { Field } from "./OverviewCard";

const UpgradeMethodField = ({ host }) => {
	const method = upgradeMethod(host);
	if (!method) return null;
	return (
		<Field label="Upgrade method">
			<CutText text={method} className={ONE_LINE} />
		</Field>
	);
};

export default UpgradeMethodField;

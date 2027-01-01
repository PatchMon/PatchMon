import { upgradeMethod } from "../../utils/proxmox";
import { Field } from "./OverviewCard";

const UpgradeMethodField = ({ host, className }) => {
	const method = upgradeMethod(host);
	if (!method) return null;
	return (
		<Field label="Upgrade method" className={className}>
			{method}
		</Field>
	);
};

export default UpgradeMethodField;

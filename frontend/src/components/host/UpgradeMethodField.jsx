import { upgradeMethod } from "../../utils/proxmox";

const UpgradeMethodField = ({ host }) => {
	const method = upgradeMethod(host);
	if (!method) return null;
	return (
		<div>
			<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
				Upgrade method
			</p>
			<p className="font-medium text-secondary-900 dark:text-white text-sm">
				{method}
			</p>
		</div>
	);
};

export default UpgradeMethodField;

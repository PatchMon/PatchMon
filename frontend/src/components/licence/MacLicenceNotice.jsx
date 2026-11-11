import { ArrowUpRight, Mail } from "lucide-react";
import {
	BILLING_PATH,
	MAC_LICENCE_MESSAGE,
} from "../../hooks/useMacLicenceGate";

const MacLicenceNotice = ({ destination, onOpen }) => {
	if (!destination) {
		return (
			<div className="flex items-start gap-3 px-4 py-3 rounded-md bg-primary-50 dark:bg-primary-900/20 border border-primary-200 dark:border-primary-800 text-sm text-primary-800 dark:text-primary-200">
				<Mail className="h-4 w-4 mt-0.5 flex-shrink-0" />
				<span>{MAC_LICENCE_MESSAGE}</span>
			</div>
		);
	}
	return (
		<div className="space-y-3">
			<p className="text-sm text-secondary-600 dark:text-secondary-300">
				macOS agents need a licence.
			</p>
			<button
				type="button"
				onClick={onOpen}
				className="btn-primary inline-flex items-center gap-2 min-h-[44px]"
			>
				{destination === BILLING_PATH
					? "Open Billing"
					: "Open Licence settings"}
				<ArrowUpRight className="h-4 w-4" />
			</button>
		</div>
	);
};

export default MacLicenceNotice;

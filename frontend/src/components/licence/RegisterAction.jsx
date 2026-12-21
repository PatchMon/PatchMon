import {
	installUsage,
	portalBaseURL,
	startSignup,
} from "../../utils/licenceSignup";
import { licenseErrorMessage } from "../../utils/license";
import { LicencePageError } from "./LicencePageState";

const RegisterAction = ({ account, label }) => {
	const { canManageLicence, settings, status, statusQuery } = account;
	if (!canManageLicence) {
		return (
			<p className="text-sm text-secondary-700 dark:text-secondary-200">
				Someone who can manage the licence needs to register this server first.
			</p>
		);
	}
	if (statusQuery.error && !status) {
		return (
			<LicencePageError
				title="Error loading licence"
				message={licenseErrorMessage(
					statusQuery.error,
					"The licence status could not be loaded.",
				)}
				onRetry={() => statusQuery.refetch()}
			/>
		);
	}
	return (
		<button
			type="button"
			onClick={() =>
				startSignup(
					portalBaseURL(settings),
					status.install.install_id,
					installUsage(status),
				)
			}
			disabled={!status?.install?.install_id}
			className="btn-primary min-h-[44px] w-fit disabled:opacity-50 disabled:cursor-not-allowed"
		>
			{label}
		</button>
	);
};

export default RegisterAction;

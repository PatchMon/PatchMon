import { usePortalSignup } from "../../hooks/usePortalSignup";
import { licenseErrorMessage } from "../../utils/license";
import { LicencePageError } from "./LicencePageState";

const RegisterAction = ({ account, label }) => {
	const { canManageLicence, status, statusQuery } = account;
	const portal = usePortalSignup();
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
	return [
		{ label, className: "btn-primary" },
		{ label: "See prices", className: "btn-outline" },
	].map((button) => (
		<button
			key={button.label}
			type="button"
			onClick={() => portal.signup(status, button.label)}
			disabled={!status?.install?.install_id || portal.busy}
			className={`${button.className} min-h-[44px] w-fit disabled:opacity-50 disabled:cursor-not-allowed`}
		>
			{portal.text(button.label)}
		</button>
	));
};

export default RegisterAction;

import { Link } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useSettings } from "../../contexts/SettingsContext";
import { useInWorkspace } from "../../ee/msp/workspaces/useInWorkspace";
import { managerName } from "../../utils/edition";
import { portalBaseURL } from "../../utils/licenceSignup";
import { LICENCE_SETTINGS_PATH } from "../../utils/license";

export const useLicenceLimitTarget = () => {
	const { entitlements } = useAuth();
	const { settings } = useSettings();
	const manager = managerName(entitlements);
	if (manager) return { manager };
	const unlicensedSelfHosted =
		entitlements?.state === "unlicensed" &&
		entitlements?.cloud !== true &&
		settings?.admin_mode !== true;
	return unlicensedSelfHosted
		? { internal: true, to: LICENCE_SETTINGS_PATH, label: "Get a licence" }
		: {
				internal: false,
				to: portalBaseURL(settings),
				label: "Open the PatchMon portal",
			};
};

const LicenceLimitLink = ({ className = "underline font-medium" }) => {
	const target = useLicenceLimitTarget();
	if (useInWorkspace()) return "Ask your provider.";
	if (target.manager) return <span>Ask {target.manager} about it.</span>;
	return target.internal ? (
		<Link to={target.to} className={className}>
			{target.label}
		</Link>
	) : (
		<a
			href={target.to}
			target="_blank"
			rel="noopener noreferrer"
			className={className}
		>
			{target.label}
		</a>
	);
};

export default LicenceLimitLink;

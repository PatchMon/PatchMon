import { useQuery } from "@tanstack/react-query";
import { useAuth } from "../contexts/AuthContext";
import { useSettings } from "../contexts/SettingsContext";
import {
	licenseEntitlementsQuery,
	licenseStatusQuery,
} from "../queries/pageQueries";
import { managerName } from "../utils/edition";
import {
	isInactiveState,
	isRunningTrial,
	lapsedLicence,
	refusedRenewal,
} from "../utils/licenceDisplay";
import { isUnregistered, portalLink } from "../utils/portalLinks";

export const useLicenceAccount = () => {
	const { hasPermission, tenant } = useAuth();
	const {
		settings,
		isLoading: settingsLoading,
		refetch: refetchSettings,
	} = useSettings();
	const canManageLicence = hasPermission("can_manage_license");
	const canManageBilling = hasPermission("can_manage_billing");
	const canUseSupport = hasPermission("can_use_support");
	const entitlementsQuery = useQuery(licenseEntitlementsQuery);
	const statusQuery = useQuery({
		...licenseStatusQuery,
		enabled: canManageLicence,
	});
	const entitlements = entitlementsQuery.data;
	const status = canManageLicence ? statusQuery.data : undefined;
	const cloud = settings?.admin_mode === true || entitlements?.cloud === true;

	const state = entitlements?.state;

	const linkTo = (screen) =>
		portalLink(settings, screen, {
			cloud,
			state,
			workspaceHost: tenant?.host,
			licenceId: status?.licence?.licence_id || entitlements?.licence_id,
			installId: status?.install?.install_id,
		});

	const manager = managerName(entitlements);
	const provider =
		status?.provided_by ?? (entitlements?.provided ? manager : null);
	const refused = refusedRenewal(status);
	const lapsed = cloud || refused ? null : lapsedLicence(status);

	return {
		settings,
		settingsLoading: settingsLoading === true,
		refetchSettings,
		cloud,
		unregistered: isUnregistered({ cloud, state }),
		inactive: !cloud && isInactiveState(state),
		refused,
		lapsed,
		manager,
		provider,
		provided: Boolean(provider) || entitlements?.provided === true,
		trialCanBuy:
			!cloud && !refused && (lapsed === "trial" || isRunningTrial(status)),
		canManageLicence,
		canManageBilling,
		canUseSupport,
		usesPortal: cloud && (canManageBilling || canUseSupport),
		entitlementsQuery,
		entitlements,
		statusQuery,
		status,
		linkTo,
		renewLink: linkTo("invoices"),
	};
};

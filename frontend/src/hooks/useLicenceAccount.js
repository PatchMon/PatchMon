import { useQuery } from "@tanstack/react-query";
import { useAuth } from "../contexts/AuthContext";
import { useSettings } from "../contexts/SettingsContext";
import {
	licenseEntitlementsQuery,
	licenseStatusQuery,
} from "../queries/pageQueries";
import { isInactiveState, lapsedLicence } from "../utils/licenceDisplay";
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

	return {
		settings,
		settingsLoading: settingsLoading === true,
		refetchSettings,
		cloud,
		unregistered: isUnregistered({ cloud, state }),
		inactive: !cloud && isInactiveState(state),
		lapsed: cloud ? null : lapsedLicence(status),
		canManageLicence,
		canManageBilling,
		entitlementsQuery,
		entitlements,
		statusQuery,
		status,
		linkTo,
		renewLink: linkTo("invoices"),
	};
};

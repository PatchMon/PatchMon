import { useQuery } from "@tanstack/react-query";
import { useAuth } from "../contexts/AuthContext";
import { useSettings } from "../contexts/SettingsContext";
import {
	licenseEntitlementsQuery,
	licenseStatusQuery,
} from "../queries/pageQueries";
import { isUnregistered, portalLink } from "../utils/portalLinks";

export const useLicenceAccount = () => {
	const { hasPermission, tenant } = useAuth();
	const { settings, isLoading: settingsLoading } = useSettings();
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

	return {
		settings,
		settingsLoading: settingsLoading === true,
		cloud,
		unregistered: isUnregistered({ cloud, state }),
		inactive: !cloud && (state === "read_only" || state === "invalid"),
		canManageLicence,
		canManageBilling,
		entitlementsQuery,
		entitlements,
		statusQuery,
		status,
		linkTo: (screen) =>
			portalLink(settings, screen, {
				cloud,
				state,
				workspaceHost: tenant?.host,
				licenceId: status?.licence?.licence_id || entitlements?.licence_id,
				installId: status?.install?.install_id,
			}),
	};
};

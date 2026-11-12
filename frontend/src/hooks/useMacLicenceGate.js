import { useCallback } from "react";
import { useNavigate } from "react-router-dom";
import { useAuth } from "../contexts/AuthContext";
import { useSettings } from "../contexts/SettingsContext";
import { useToast } from "../contexts/ToastContext";
import { LICENCE_SETTINGS_PATH } from "../utils/license";

export const MAC_LICENCE_MESSAGE =
	"macOS agents need a licence. Ask an administrator to add one.";

export const BILLING_PATH = "/billing";

export const macLicenceDestination = ({
	cloud,
	canManageLicense,
	canManageBilling,
}) => {
	if (cloud) return canManageBilling ? BILLING_PATH : null;
	return canManageLicense ? LICENCE_SETTINGS_PATH : null;
};

export const useMacLicenceGate = () => {
	const { entitlements, canManageLicense, hasPermission } = useAuth();
	const { settings } = useSettings();
	const navigate = useNavigate();
	const toast = useToast();

	const locked = entitlements?.ui?.mac_agents === "unlicensed";
	const destination = macLicenceDestination({
		cloud: settings?.admin_mode === true,
		canManageLicense: canManageLicense(),
		canManageBilling: hasPermission("can_manage_billing"),
	});

	const redirect = useCallback(() => {
		if (destination) {
			navigate(destination);
			return true;
		}
		toast.info(MAC_LICENCE_MESSAGE);
		return false;
	}, [destination, navigate, toast]);

	return { locked, destination, redirect };
};

import { useCallback } from "react";
import { useNavigate } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useToast } from "../../contexts/ToastContext";
import { LICENCE_SETTINGS_PATH } from "../../utils/license";

export const MAC_LICENCE_MESSAGE =
	"macOS agents need a licence. Ask an administrator to add one.";

export const macLicenceDestination = ({ canManageLicense }) =>
	canManageLicense ? LICENCE_SETTINGS_PATH : null;

export const useMacLicenceGate = () => {
	const { entitlements, canManageLicense } = useAuth();
	const navigate = useNavigate();
	const toast = useToast();

	const locked = entitlements?.ui?.mac_agents === "unlicensed";
	const destination = macLicenceDestination({
		canManageLicense: canManageLicense(),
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

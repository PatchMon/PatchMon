import { useCallback } from "react";
import { useNavigate } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useToast } from "../../contexts/ToastContext";
import { LICENCE_SETTINGS_PATH } from "../../utils/license";
import { useInWorkspace } from "../msp/workspaces/useInWorkspace";

export const MAC_LICENCE_MESSAGE =
	"macOS agents need a licence. Ask an administrator to add one.";

export const macLicenceDestination = ({ canManageLicense }) =>
	canManageLicense ? LICENCE_SETTINGS_PATH : null;

export const useMacLicenceGate = () => {
	const { entitlements, canManageLicense } = useAuth();
	const inWorkspace = useInWorkspace();
	const navigate = useNavigate();
	const toast = useToast();

	const locked = entitlements?.ui?.mac_agents === "unlicensed";
	const destination = macLicenceDestination({
		canManageLicense: canManageLicense() && !inWorkspace,
	});

	const redirect = useCallback(() => {
		if (destination) {
			navigate(destination);
			return true;
		}
		toast.info(
			inWorkspace
				? "macOS agents need a licence. Ask your provider."
				: MAC_LICENCE_MESSAGE,
		);
		return false;
	}, [destination, inWorkspace, navigate, toast]);

	return { locked, destination, redirect };
};

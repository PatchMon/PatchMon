import { Navigate } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";

/** Picks a sensible default tab under /settings for the current permissions. */
const SettingsHomeRedirect = () => {
	const { canManageSettings, canViewUsers, canManageHosts } = useAuth();

	if (canManageSettings()) {
		return <Navigate to="/settings/server-config" replace />;
	}
	if (canViewUsers()) {
		return <Navigate to="/settings/users" replace />;
	}
	if (canManageHosts()) {
		return <Navigate to="/settings/host-groups" replace />;
	}
	return <Navigate to="/settings/profile" replace />;
};

export default SettingsHomeRedirect;

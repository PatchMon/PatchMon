import { useEffect, useRef } from "react";
import { Navigate, useLocation, useNavigate } from "react-router-dom";
import { useAuth } from "../contexts/AuthContext";
import { CLIENTS_PATH } from "../ee/msp/clientsModule";
import { stashClientsReturn, takeClientsReturn } from "../ee/msp/clientsReturn";
import { CONNECTIONS_PATH, takeDiscordReauth } from "../utils/discordLink";
import {
	clearLicenceClaim,
	LICENCE_PATH,
	peekLicenceClaim,
	stashLicenceClaim,
} from "../utils/licenceClaimHandoff";
import {
	PORTAL_REAUTH_RETURN,
	takePortalReauth,
} from "../utils/portalAssertion";

const ProtectedRoute = ({
	children,
	requirePermission = null,
	requireAnyPermissions = null,
}) => {
	const { user, isAuthenticated, isLoading, hasPermission } = useAuth();
	const location = useLocation();
	const navigate = useNavigate();
	const signedIn = !isLoading && isAuthenticated();
	const wasSignedIn = useRef(false);
	const userId = user?.id;

	useEffect(() => {
		if (!signedIn) return;
		wasSignedIn.current = true;
		const openClients = takeClientsReturn();
		const linkDiscord = takeDiscordReauth();
		const setPassword = takePortalReauth(userId);
		const pending = peekLicenceClaim();
		if (!pending) {
			if (linkDiscord) navigate(CONNECTIONS_PATH, { replace: true });
			else if (setPassword) navigate(PORTAL_REAUTH_RETURN, { replace: true });
			else if (openClients) navigate(CLIENTS_PATH, { replace: true });
			return;
		}
		clearLicenceClaim();
		navigate(`${LICENCE_PATH}${pending}`, { replace: true });
	}, [signedIn, userId, navigate]);

	useEffect(() => {
		if (!isLoading && !signedIn) {
			stashLicenceClaim(location.pathname, location.hash);
			if (!wasSignedIn.current) stashClientsReturn(location.pathname);
		}
	}, [isLoading, signedIn, location.pathname, location.hash]);

	if (isLoading) {
		return (
			<div className="page-fallback-delayed flex items-center justify-center h-64">
				<div className="animate-spin rounded-full h-8 w-8 border-b-2 border-primary-600"></div>
			</div>
		);
	}

	if (!isAuthenticated()) {
		return <Navigate to="/login" replace />;
	}

	if (
		requireAnyPermissions?.length > 0 &&
		!requireAnyPermissions.some((p) => hasPermission(p))
	) {
		return (
			<div className="flex items-center justify-center h-64">
				<div className="text-center">
					<h2 className="text-xl font-semibold text-secondary-900 dark:text-white mb-2">
						Access Denied
					</h2>
					<p className="text-secondary-600 dark:text-secondary-400">
						You don't have permission to access this page.
					</p>
				</div>
			</div>
		);
	}

	// Check specific permission requirement
	if (requirePermission && !hasPermission(requirePermission)) {
		return (
			<div className="flex items-center justify-center h-64">
				<div className="text-center">
					<h2 className="text-xl font-semibold text-secondary-900 dark:text-white mb-2">
						Access Denied
					</h2>
					<p className="text-secondary-600 dark:text-secondary-400">
						You don't have permission to access this page.
					</p>
				</div>
			</div>
		);
	}

	return children;
};

export default ProtectedRoute;

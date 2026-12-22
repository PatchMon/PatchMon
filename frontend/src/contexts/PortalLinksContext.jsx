import { useQuery, useQueryClient } from "@tanstack/react-query";
import { createContext, useContext, useMemo } from "react";
import { accountLinkStatusQuery } from "../queries/pageQueries";
import { accountLinkAPI } from "../utils/api";
import { openInPortal, opensSignedIn } from "../utils/portalOpen";
import { useAuth } from "./AuthContext";

const PortalLinksContext = createContext(null);

const SUPPORT_SCREENS = ["raise_request", "ticket"];

const plainClick = (event) =>
	!event.defaultPrevented &&
	event.button === 0 &&
	!event.metaKey &&
	!event.ctrlKey &&
	!event.shiftKey &&
	!event.altKey;

// Without this around them, and until the person is linked with the right to it, portal buttons are ordinary links.
export const PortalLinks = ({ enabled, children }) => {
	const { user, hasPermission } = useAuth();
	const queryClient = useQueryClient();
	const userId = user?.id;
	const query = useQuery({
		...accountLinkStatusQuery(userId),
		enabled: enabled && Boolean(userId),
	});
	const status = enabled ? query.data : undefined;
	const signedIn = opensSignedIn(status);
	const portalUrl = status?.portal_url;
	const billing = hasPermission("can_manage_billing");
	const support = hasPermission("can_use_support");
	const value = useMemo(() => {
		if (!signedIn) return null;
		const { queryKey } = accountLinkStatusQuery(userId);
		return {
			opens: (screen) => (SUPPORT_SCREENS.includes(screen) ? support : billing),
			open: (screen, reference, href) =>
				openInPortal({
					href,
					portalUrl,
					request: (signal) =>
						accountLinkAPI
							.portalLink(screen, reference, signal)
							.then((res) => res.data?.url),
					onFailed: (error) => {
						if (error?.response) queryClient.invalidateQueries({ queryKey });
					},
				}),
		};
	}, [signedIn, portalUrl, billing, support, userId, queryClient]);
	return (
		<PortalLinksContext.Provider value={value}>
			{children}
		</PortalLinksContext.Provider>
	);
};

export const useOpensSignedIn = (screen) => {
	const links = useContext(PortalLinksContext);
	return Boolean(screen && links?.opens(screen));
};

export const usePortalClick = ({ href, screen, reference, onClick }) => {
	const links = useContext(PortalLinksContext);
	return (event) => {
		onClick?.(event);
		if (!screen || !links?.opens(screen) || !plainClick(event)) return;
		if (links.open(screen, reference, href)) event.preventDefault();
	};
};

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { createContext, useContext, useMemo } from "react";
import { accountLinkStatusQuery } from "../queries/pageQueries";
import { errorCode } from "../utils/accountLink";
import { accountLinkAPI } from "../utils/api";
import { openInPortal, opensSignedIn } from "../utils/portalOpen";
import { useAuth } from "./AuthContext";
import { useSettings } from "./SettingsContext";

const PortalLinksContext = createContext(null);

// The portal shows the billing screens only to its Primary and Billing contacts, who are the ones it gives this scope.
const mayOpen = (screen, { billing, support, scopes, home }) => {
	if (screen === "home") return home && (billing || support);
	if (screen === "raise_request") return support;
	return screen === "ticket"
		? support && scopes.includes("tickets")
		: billing && scopes.includes("billing");
};

const plainClick = (event) =>
	!event.defaultPrevented &&
	event.button === 0 &&
	!event.metaKey &&
	!event.ctrlKey &&
	!event.shiftKey &&
	!event.altKey;

// Without this around them, and until the person is linked with the right to it, portal buttons are ordinary links.
export const PortalLinks = ({ enabled, children }) => {
	const { user, hasPermission, userChanged } = useAuth();
	const { settings } = useSettings();
	const queryClient = useQueryClient();
	const userId = user?.id;
	const on = enabled && settings?.portal_links === true;
	const query = useQuery({
		...accountLinkStatusQuery(userId),
		enabled: on && Boolean(userId),
	});
	const status = on ? query.data : undefined;
	const signedIn = opensSignedIn(status);
	const portalUrl = status?.portal_url;
	const scopes = status?.me?.scopes;
	const home = status?.portal_home === true;
	const billing = hasPermission("can_manage_billing");
	const support = hasPermission("can_use_support");
	const value = useMemo(() => {
		if (!signedIn) return null;
		const { queryKey } = accountLinkStatusQuery(userId);
		return {
			opens: (screen) => mayOpen(screen, { billing, support, scopes, home }),
			open: (screen, reference, href) =>
				openInPortal({
					href,
					portalUrl,
					request: (signal) =>
						accountLinkAPI
							.portalLink(screen, reference, { expectedUser: userId, signal })
							.then((res) => res.data?.url),
					onFailed: (error) => {
						if (errorCode(error) === "user_changed") userChanged();
						else if (error?.response) {
							queryClient.invalidateQueries({ queryKey });
						}
					},
				}),
		};
	}, [
		signedIn,
		portalUrl,
		scopes,
		home,
		billing,
		support,
		userId,
		userChanged,
		queryClient,
	]);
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

import { useQuery } from "@tanstack/react-query";
import {
	BadgeCheck,
	BarChart3,
	Bot,
	Building2,
	CalendarDays,
	Code,
	CreditCard,
	Folder,
	Image,
	KeyRound,
	LifeBuoy,
	Link2,
	Plug,
	RefreshCw,
	Server,
	ServerCog,
	Settings,
	Shield,
	UserCircle,
	Users,
	UsersRound,
	Variable,
	Wrench,
} from "lucide-react";
import { useLocation } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useSettings } from "../../contexts/SettingsContext";
import { useClientsAccess } from "../../ee/msp/useClientsAccess";
import { useInWorkspace } from "../../ee/msp/workspaces/useInWorkspace";
import { mcpStatusQuery } from "../../queries/pageQueries";
import {
	canOpenBillingPage,
	canOpenLicencePage,
	canOpenSupportPage,
} from "../../utils/serverPageAccess";
import DiscordIcon from "../DiscordIcon";

export const AUTOMATION_HREF = "/automation";
const SUPPORT_HREF = "/settings/support";
const PROFILE_HREF = "/settings/profile";

export const canViewAutomationNav = ({
	canViewHosts,
	canViewPackages,
	canViewReports,
}) => canViewHosts || canViewPackages || canViewReports;

export const isSettingsMenuPath = (pathname) =>
	pathname.startsWith("/settings") || pathname === AUTOMATION_HREF;

const ACTIVE_ALIASES = {
	"/settings/server-config": "/settings/server-url",
	"/settings/server-config/version": "/settings/server-version",
	"/settings/agent-config/management": "/settings/agent-version",
};

export const buildSettingsNavigation = ({
	canManageSettings,
	canManageHosts,
	canViewUsers,
	canManageUsers,
	canManageLicense,
	canManageBilling = false,
	canUseSupport = false,
	isAdminMode,
	inWorkspace = false,
	mcpConfigured = false,
	canViewAutomation = false,
	canViewClients = false,
}) => {
	const nav = [];

	const userItems = [];
	if (canViewUsers || canManageUsers) {
		userItems.push(
			{ name: "Users", href: "/settings/users", icon: Users },
			{ name: "Roles", href: "/settings/roles", icon: Shield },
		);
	}
	if (canViewClients) {
		userItems.push({
			name: "Clients",
			href: "/settings/clients",
			icon: Building2,
		});
	}
	userItems.push({
		name: "My Profile",
		href: PROFILE_HREF,
		icon: UserCircle,
	});
	if (canManageSettings) {
		userItems.push(
			{
				name: "Discord Auth",
				href: "/settings/discord-auth",
				icon: DiscordIcon,
			},
			{ name: "OIDC / SSO", href: "/settings/oidc-auth", icon: KeyRound },
		);
	}
	if (canManageUsers && !canManageSettings) {
		userItems.push({
			name: "Calendar feeds",
			href: "/settings/calendar",
			icon: CalendarDays,
		});
	}
	nav.push({ section: "Users", icon: UsersRound, items: userItems });

	if (canManageHosts || canManageSettings) {
		const hostItems = [];
		if (canManageHosts) {
			hostItems.push({
				name: "Host Groups",
				href: "/settings/host-groups",
				icon: Folder,
			});
		}
		if (canManageSettings) {
			hostItems.push(
				{
					name: "Agent Updates",
					href: "/settings/agent-config",
					icon: RefreshCw,
				},
				{
					name: "Agent Version",
					href: "/settings/agent-version",
					icon: Settings,
				},
			);
		}
		nav.push({ section: "Hosts", icon: Server, items: hostItems });
	}

	if (canManageSettings) {
		const integrationItems = [
			{
				name: "API integrations",
				href: "/settings/integrations",
				icon: Wrench,
			},
			{ name: "AI Terminal", href: "/settings/ai-terminal", icon: Bot },
			{
				name: "Calendar feeds",
				href: "/settings/calendar",
				icon: CalendarDays,
			},
		];
		if (mcpConfigured) {
			integrationItems.push({
				name: "AI assistants (MCP)",
				href: "/settings/mcp",
				icon: Link2,
			});
		}
		nav.push({
			section: "Integrations",
			icon: Plug,
			items: integrationItems,
		});
	}

	const serverItems = [];
	if (canManageSettings) {
		if (!isAdminMode && !inWorkspace) {
			serverItems.push({
				name: "Server URL",
				href: "/settings/server-url",
				icon: Wrench,
			});
		}
		if (!isAdminMode) {
			serverItems.push({
				name: "Environment",
				href: "/settings/environment",
				icon: Variable,
			});
		}
		serverItems.push({
			name: "Branding",
			href: "/settings/branding",
			icon: Image,
		});
		if (!isAdminMode && !inWorkspace) {
			serverItems.push(
				{
					name: "Server Version",
					href: "/settings/server-version",
					icon: Code,
				},
				{ name: "Metrics", href: "/settings/metrics", icon: BarChart3 },
			);
		}
	}
	// Automation shows asynq queue activity for every context in the process.
	if (canViewAutomation && !isAdminMode && !inWorkspace) {
		serverItems.push({
			name: "Automation",
			href: AUTOMATION_HREF,
			icon: RefreshCw,
		});
	}
	const held = {
		can_manage_license: canManageLicense,
		can_manage_billing: canManageBilling,
		can_use_support: canUseSupport,
	};
	const access = {
		adminMode: isAdminMode,
		hasPermission: (permission) => held[permission] === true,
	};
	if (canOpenLicencePage(access)) {
		serverItems.push({
			name: "Licence",
			href: "/settings/licence",
			icon: BadgeCheck,
		});
	}
	if (canOpenBillingPage(access) && !inWorkspace) {
		serverItems.push({
			name: "Billing",
			href: "/settings/billing",
			icon: CreditCard,
		});
	}
	if (canOpenSupportPage(access) && !inWorkspace) {
		serverItems.push({
			name: "Support",
			href: SUPPORT_HREF,
			icon: LifeBuoy,
		});
	}
	if (serverItems.length > 0) {
		nav.push({ section: "Server", icon: ServerCog, items: serverItems });
	}

	return nav;
};

export const settingsHomeHref = (items) =>
	(
		items.find((i) => i.href !== PROFILE_HREF && i.href !== SUPPORT_HREF) ??
		items[0]
	)?.href ?? "/settings";

export const settingsActiveHref = (pathname) =>
	pathname.startsWith("/settings/clients/")
		? "/settings/clients"
		: (ACTIVE_ALIASES[pathname] ?? pathname);

export const settingsTitle = (items, activeHref) =>
	items.find((item) => item.href === activeHref)?.name;

export const useSettingsNavigation = () => {
	const { pathname } = useLocation();
	const {
		canManageSettings,
		canManageHosts,
		canViewUsers,
		canManageUsers,
		canManageLicense,
		canViewHosts,
		canViewPackages,
		canViewReports,
		hasPermission,
	} = useAuth();
	const { settings } = useSettings();
	const mayManageSettings = canManageSettings();
	const { canOpenPage: canViewClients } = useClientsAccess();
	const inWorkspace = useInWorkspace();
	const { data: mcpStatus } = useQuery({
		...mcpStatusQuery,
		enabled: mayManageSettings,
	});
	const sections = buildSettingsNavigation({
		canManageSettings: mayManageSettings,
		canManageHosts: canManageHosts(),
		canViewUsers: canViewUsers(),
		canManageUsers: canManageUsers(),
		canManageLicense: canManageLicense(),
		canManageBilling: hasPermission("can_manage_billing"),
		canUseSupport: hasPermission("can_use_support"),
		isAdminMode: Boolean(settings?.admin_mode),
		inWorkspace,
		mcpConfigured: mcpStatus?.configured === true,
		canViewClients,
		canViewAutomation: canViewAutomationNav({
			canViewHosts: canViewHosts?.() ?? false,
			canViewPackages: canViewPackages?.() ?? false,
			canViewReports: canViewReports?.() ?? false,
		}),
	});
	const items = sections.flatMap((s) =>
		s.items.map((item) => ({ ...item, section: s.section })),
	);
	return { sections, items, activeHref: settingsActiveHref(pathname) };
};

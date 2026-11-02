import { useQuery } from "@tanstack/react-query";
import {
	AlertTriangle,
	ArrowLeft,
	BarChart3,
	Bell,
	BookOpen,
	Calendar,
	ChevronDown,
	ChevronLeft,
	ChevronRight,
	Clock,
	Container,
	CreditCard,
	GitBranch,
	HardDrive,
	History,
	Layers,
	LayoutDashboard,
	Link2,
	ListChecks,
	LogOut,
	Menu,
	Network,
	Package,
	Plus,
	RefreshCw,
	Search,
	Server,
	Settings,
	Shield,
	UserCircle,
	Users,
	Wrench,
	X,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Link, Outlet, useLocation, useNavigate } from "react-router-dom";
import { getRequiredTier } from "../constants/tiers";
import { useAuth } from "../contexts/AuthContext";
import { useColorTheme } from "../contexts/ColorThemeContext";
import { PageHeaderContext } from "../contexts/PageHeaderContext";
import { useSettings } from "../contexts/SettingsContext";
import SidebarContext from "../contexts/SidebarContext";
import { useTheme } from "../contexts/ThemeContext";
import { useUpdateNotification } from "../contexts/UpdateNotificationContext";
import { useGlobalRefresh } from "../hooks/usePageRefresh";
import { useSlidingIndicator } from "../hooks/useSlidingIndicator";
import { alertsAPI, dashboardAPI, settingsAPI, versionAPI } from "../utils/api";
import { isRenderableAvatarSrc } from "../utils/avatar";
import { GLASS_ONLY_VARS, glassShellVars } from "../utils/glassStyle";
import {
	clearShellEntrance,
	consumeShellEntrance,
} from "../utils/loginTransition";
import { resolveLogoPath } from "../utils/logoPaths";
import { isNavChildActive } from "../utils/navActive";
import { prefetchRoute, warmPages } from "../utils/routePrefetch";
import DonateModal from "./DonateModal";
import AmbientBackground from "./glass/AmbientBackground";
import { useMotionAllowed } from "./glass/useMotionAllowed";
import LinksModal from "./LinksModal";
import Logo from "./Logo";
import MenuSwap, { MENU_SWAP_MS } from "./layout/MenuSwap";
import ReleaseNotesModal from "./ReleaseNotesModal";
import SearchModal from "./search/SearchModal";
import { isMacPlatform } from "./search/searchConfig";
import { useSettingsNavigation } from "./settings/settingsNav";
import TierBadge from "./TierBadge";
import UpgradeNotificationIcon from "./UpgradeNotificationIcon";
import Tooltip from "./ui/Tooltip";

const SHORTCUT_PASSTHROUGH = '[data-shortcuts="off"], .xterm';
const menuDepth = (mode) => (mode === "settings" ? 1 : 0);

const navChildClass = (active, mobile) =>
	`flex items-center gap-2 rounded px-2 transition-colors ${
		mobile ? "min-h-[44px] py-2 text-sm" : "py-1 text-[13px]"
	} ${
		active
			? "text-primary-600 dark:text-primary-400 font-medium"
			: "text-secondary-500 dark:text-white hover:text-secondary-900 dark:hover:text-primary-400"
	}`;
const SETTINGS_ALIAS_PATHS = ["/options", "/users", "/permissions"];
const MENU_INTENT_WINDOW_MS = 1500;

const useScrollMore = (ref, layoutKey) => {
	useEffect(() => {
		const el = ref.current;
		if (!el || layoutKey === undefined) return undefined;
		const update = () => {
			const more = el.scrollTop + el.clientHeight < el.scrollHeight - 2;
			if (more) el.dataset.more = "true";
			else delete el.dataset.more;
		};
		update();
		el.addEventListener("scroll", update, { passive: true });
		const observer =
			typeof ResizeObserver === "undefined" ? null : new ResizeObserver(update);
		observer?.observe(el);
		for (const child of el.children) observer?.observe(child);
		return () => {
			el.removeEventListener("scroll", update);
			observer?.disconnect();
		};
	}, [ref, layoutKey]);
};

// Sidebar counter next to the "Hosts" nav item. Renders green connected /
// red offline once WS status has loaded, and falls back to a neutral total
// while it is still in flight so the badge never disappears between paints.
const HostsNavBadge = ({ total, connected }) => {
	if (!(total > 0)) return null;

	if (connected === undefined || connected === null) {
		return (
			<span className="ml-2 inline-flex items-center justify-center px-1.5 py-0.5 text-xs rounded bg-secondary-100 text-secondary-700 dark:bg-secondary-600 dark:text-secondary-200">
				{total}
			</span>
		);
	}

	// `total` is cached for longer than `connected`, so a host added or removed
	// between refetches can transiently make the two disagree. Clamping both
	// ends keeps the pair summing to the total rather than rendering a
	// connected count larger than the fleet.
	const online = Math.min(connected, total);
	const offline = total - online;

	return (
		<span className="ml-2 flex items-center gap-1">
			{online > 0 && (
				<span
					className="inline-flex items-center justify-center px-1.5 py-0.5 text-xs rounded bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200"
					title={`${online} host${online === 1 ? "" : "s"} connected`}
				>
					{online}
				</span>
			)}
			{offline > 0 && (
				<span
					className="inline-flex items-center justify-center px-1.5 py-0.5 text-xs rounded bg-red-100 text-red-800 dark:bg-red-900 dark:text-red-200"
					title={`${offline} host${offline === 1 ? "" : "s"} offline`}
				>
					{offline}
				</span>
			)}
		</span>
	);
};

const Layout = ({ children }) => {
	const motionAllowed = useMotionAllowed();
	const [entering] = useState(consumeShellEntrance);
	useEffect(() => {
		warmPages();
		clearShellEntrance();
	}, []);
	// When used as a layout route, render Outlet; otherwise render children (backwards compat)
	const content = children ?? <Outlet />;
	const [sidebarOpen, setSidebarOpen] = useState(false);
	// Pinned collapsed state — the user's explicit choice via the toggle button.
	// Persisted to localStorage. Hover behavior only applies when pinned-collapsed.
	const [pinnedCollapsed, setPinnedCollapsed] = useState(() => {
		const saved = localStorage.getItem("sidebarCollapsed");
		return saved ? JSON.parse(saved) : false;
	});
	// Ephemeral hover state that temporarily expands the sidebar when pinned-collapsed.
	const [isSidebarHovered, setIsSidebarHovered] = useState(false);
	// Effective collapsed state: only collapsed when pinned AND not currently hovered.
	const sidebarCollapsed = pinnedCollapsed && !isSidebarHovered;
	// Keep the external API stable for context consumers (SshTerminal, etc.): the
	// setter always mutates the pinned state, not the ephemeral hover state.
	const setSidebarCollapsed = setPinnedCollapsed;
	const [linksOpen, setLinksOpen] = useState(false);
	const [searchOpen, setSearchOpen] = useState(false);
	const [titleOverride, setTitleOverride] = useState(null);
	const [headerStatsEl, setHeaderStatsEl] = useState(null);
	const [headerTabsEl, setHeaderTabsEl] = useState(null);
	const [subheaderEl, setSubheaderEl] = useState(null);
	const [headerActionsEl, setHeaderActionsEl] = useState(null);
	const [headerToolbarEl, setHeaderToolbarEl] = useState(null);
	const [settingsGroupPrefs, setSettingsGroupPrefs] = useState(() => {
		try {
			const stored = JSON.parse(
				localStorage.getItem("settingsNavGroups") || "{}",
			);
			return typeof stored === "object" &&
				stored !== null &&
				!Array.isArray(stored)
				? stored
				: {};
		} catch {
			return {};
		}
	});
	const headerRef = useRef(null);
	const mainRef = useRef(null);
	const [pageHasHeading, setPageHasHeading] = useState(false);
	const [showReleaseNotes, setShowReleaseNotes] = useState(false);
	const [showDonateModal, setShowDonateModal] = useState(false);
	const [expandedNav, setExpandedNav] = useState(null);
	const location = useLocation();
	const navigate = useNavigate();
	const {
		user,
		logout,
		canViewDashboard,
		canViewHosts,
		canManageHosts,
		canViewPackages,
		canViewUsers,
		canManageUsers,
		canViewReports,
		canExportData,
		canManageSettings,
		hasModule,
		hasPermission,
	} = useAuth();
	const { settings: publicSettings, isLoading: publicSettingsLoading } =
		useSettings();
	const canManageBilling =
		publicSettings?.admin_mode === true && hasPermission("can_manage_billing");
	const canViewHostsAllowed = canViewHosts();
	const { updateAvailable } = useUpdateNotification();
	const { themeConfig } = useColorTheme();
	const { isGlass } = useTheme();
	const desktopNavRef = useRef(null);
	const mobileNavRef = useRef(null);
	const navIndicator = useSlidingIndicator(desktopNavRef, isGlass, [
		location.pathname,
		sidebarCollapsed,
		expandedNav,
	]);

	// Fetch cheap navigation counters; full dashboard stats are page-local.
	const { data: stats } = useQuery({
		queryKey: ["navigationStats"],
		queryFn: () => dashboardAPI.getNavigationStats().then((res) => res.data),
		enabled: canViewDashboard(),
	});

	// Layout never unmounts, so this control sat next to a timestamp it reset
	// while refetching only the three sidebar counters. Everything the user was
	// actually looking at kept its cached values, which is what taught people to
	// reload the browser instead. Refresh every active query.
	const { refresh: refreshAll, isRefreshing } = useGlobalRefresh();

	// Fetch settings for favicon, logos, and alerts_enabled (public endpoint works for all users)
	const { data: settings } = useQuery({
		queryKey: ["settings", "public"],
		queryFn: () => settingsAPI.getPublic().then((res) => res.data),
	});

	// Fetch version info
	const { data: versionInfo } = useQuery({
		queryKey: ["versionInfo"],
		queryFn: () => versionAPI.getCurrent().then((res) => res.data),
		staleTime: 300000, // Consider data stale after 5 minutes
	});

	const { data: hostCounts } = useQuery({
		queryKey: ["hostCounts"],
		queryFn: () => dashboardAPI.getHostCounts().then((res) => res.data),
		enabled: canViewHostsAllowed,
	});

	// Live WebSocket connection count for the Hosts sidebar badge. Shares its
	// query key with the Hosts page "Connection Status" card so TanStack Query
	// dedupes them into a single request when both are mounted. The server counts
	// agents labelled with this deployment context straight out of its in-memory
	// registry, so the figure is scoped rather than a raw process-wide count and
	// costs no database work per poll. Paused in background tabs
	// (refetchIntervalInBackground defaults off).
	const { data: wsStatusSummary } = useQuery({
		queryKey: ["wsStatusSummary"],
		queryFn: () => dashboardAPI.getWsStatusSummary().then((res) => res.data),
		enabled: canViewHostsAllowed,
		refetchInterval: 10000,
		staleTime: 10000,
	});

	// Fetch alert stats for Reporting badge (only if user can view reports and alerts are enabled)
	const { data: alertStats } = useQuery({
		queryKey: ["alert-stats", "sidebar"],
		queryFn: () => alertsAPI.getAlertStats().then((res) => res.data.data || {}),
		enabled: canViewReports() && settings?.alerts_enabled !== false,
		refetchInterval: 30000, // Refresh every 30 seconds to reduce API load
		staleTime: 0, // Always consider stale
	});

	// Single source for the Hosts badge total across all four nav render sites.
	// `stats` is gated on can_view_dashboard, so hostCounts has to lead here or
	// hosts-only users lose the badge entirely.
	const hostsBadgeTotal = hostCounts?.total ?? stats?.cards?.totalHosts ?? 0;
	const hostsConnected = wsStatusSummary?.connected;

	// Check for new release notes when user or version changes.
	// Wait until public settings have loaded so ReleaseNotesModal can snapshot
	// admin_mode vs self-hosted correctly on first paint (avoids wrong steps).
	useEffect(() => {
		if (!user || !versionInfo?.version || publicSettingsLoading) return;

		// Get accepted versions from user object (loaded on login)
		const acceptedVersions = user.accepted_release_notes_versions || [];
		const currentVersion = versionInfo.version;

		// If already accepted, don't show
		if (acceptedVersions.includes(currentVersion)) {
			return;
		}

		// Check if release notes exist for this version
		fetch(`/api/v1/release-notes/${currentVersion}`, {
			credentials: "include",
		})
			.then((res) => res.json())
			.then((data) => {
				// Only show if release notes exist and version not accepted
				if (data.exists && !acceptedVersions.includes(currentVersion)) {
					setShowReleaseNotes(true);
				}
			})
			.catch((error) => {
				console.error("Error checking release notes:", error);
			});
	}, [user, versionInfo, publicSettingsLoading]);

	// Build navigation based on permissions
	const settingsNav = useSettingsNavigation();
	const settingsHomeHref =
		(
			settingsNav.items.find((item) => item.href !== "/settings/profile") ??
			settingsNav.items[0]
		)?.href ?? "/settings";

	const buildNavigation = () => {
		const nav = [];

		// Dashboard - only show if user can view dashboard
		if (canViewDashboard()) {
			nav.push({ name: "Dashboard", href: "/", icon: LayoutDashboard });
		}

		// Assets section
		if (canViewHosts() || canViewPackages()) {
			const assetItems = [];

			if (canViewHosts()) {
				assetItems.push({ name: "Hosts", href: "/hosts", icon: Server });
				assetItems.push({
					name: "Repos",
					href: "/repositories",
					icon: GitBranch,
				});
			}

			if (canViewPackages()) {
				assetItems.push({
					name: "Packages",
					href: "/packages",
					icon: Package,
				});
			}

			if (assetItems.length > 0) {
				nav.push({
					section: "ASSETS",
					items: assetItems,
				});
			}
		}

		// Operations section
		if (canViewHosts() || canViewReports()) {
			const opsItems = [];

			// Patching is a Plus-tier feature (module key: "patching"). Sub-tab
			// "Policies" additionally requires the patching_policies module.
			// Locked items stay visible with a TierBadge so users can discover
			// and upgrade; the route renders an upgrade screen via <ModuleGate>.
			if (canViewHosts()) {
				const patchingLocked = !hasModule("patching");
				const policiesLocked = !hasModule("patching_policies");
				const patchingChildren = [
					{
						name: "Overview",
						href: "/patching?tab=overview",
						icon: LayoutDashboard,
					},
					{ name: "Runs & History", href: "/patching?tab=runs", icon: History },
					{
						name: "Policies",
						href: "/patching?tab=policies",
						icon: Shield,
						lockedModule: policiesLocked ? "patching_policies" : null,
						lockedTier: policiesLocked
							? getRequiredTier("patching_policies")
							: null,
					},
				];
				opsItems.push({
					name: "Patching",
					href: "/patching",
					icon: Wrench,
					lockedModule: patchingLocked ? "patching" : null,
					lockedTier: patchingLocked ? getRequiredTier("patching") : null,
					children: patchingChildren,
				});
			}

			// Compliance is a Max-tier feature (module key: "compliance").
			if (canViewReports()) {
				const complianceLocked = !hasModule("compliance");
				opsItems.push({
					name: "Compliance",
					href: "/compliance",
					icon: Shield,
					lockedModule: complianceLocked ? "compliance" : null,
					lockedTier: complianceLocked ? getRequiredTier("compliance") : null,
					children: [
						{
							name: "Overview",
							href: "/compliance?tab=overview",
							icon: BarChart3,
						},
						{ name: "Hosts", href: "/compliance?tab=hosts", icon: Users },
						{
							name: "Scan Results",
							href: "/compliance?tab=scan-results",
							icon: ListChecks,
						},
						{ name: "History", href: "/compliance?tab=history", icon: History },
						{
							name: "Settings",
							href: "/compliance?tab=settings",
							icon: Settings,
						},
					],
				});
			}

			if (canViewReports() && settings?.alerts_enabled !== false) {
				// "Alert Lifecycle" uses /alerts/config endpoints (advanced alert tuning),
				// which require the alerts_advanced module (Plus tier).
				const alertLifecycleLocked = !hasModule("alerts_advanced");
				const reportingChildren = [
					{
						name: "Overview",
						href: "/reporting?tab=overview",
						icon: LayoutDashboard,
					},
					{
						name: "Alerts",
						href: "/reporting?tab=alerts",
						icon: AlertTriangle,
					},
					{
						name: "Alert Lifecycle",
						href: "/reporting?tab=alert-settings",
						icon: Settings,
						lockedModule: alertLifecycleLocked ? "alerts_advanced" : null,
						lockedTier: alertLifecycleLocked
							? getRequiredTier("alerts_advanced")
							: null,
					},
					{
						name: "Destinations",
						href: "/reporting?tab=destinations",
						icon: Bell,
					},
					{
						name: "Event Rules",
						href: "/reporting?tab=rules",
						icon: GitBranch,
					},
					{
						name: "Scheduled Reports",
						href: "/reporting?tab=reports",
						icon: Calendar,
					},
					{ name: "Delivery Log", href: "/reporting?tab=log", icon: BookOpen },
				];
				opsItems.push({
					name: "Reporting",
					href: "/reporting",
					icon: AlertTriangle,
					children: reportingChildren,
				});
			}

			// Docker container monitoring is a Plus-tier feature (module key: "docker").
			if (canViewReports()) {
				const dockerLocked = !hasModule("docker");
				opsItems.push({
					name: "Docker",
					href: "/docker",
					icon: Container,
					new: !dockerLocked,
					lockedModule: dockerLocked ? "docker" : null,
					lockedTier: dockerLocked ? getRequiredTier("docker") : null,
					children: [
						{ name: "Stacks", href: "/docker?tab=stacks", icon: Layers },
						{
							name: "Containers",
							href: "/docker?tab=containers",
							icon: Container,
						},
						{ name: "Images", href: "/docker?tab=images", icon: Package },
						{ name: "Volumes", href: "/docker?tab=volumes", icon: HardDrive },
						{ name: "Networks", href: "/docker?tab=networks", icon: Network },
						{ name: "Hosts", href: "/docker?tab=hosts", icon: Server },
					],
				});
			}

			if (opsItems.length > 0) {
				nav.push({
					section: "OPERATIONS",
					items: opsItems,
				});
			}
		}

		// System section
		if (canViewHosts() || canViewPackages() || canViewReports()) {
			const systemItems = [];

			// Automation shows asynq queue activity for the whole process, which
			// on a managed deployment spans every context. Hidden there, as
			// Metrics and Server Version are.
			if (publicSettings?.admin_mode !== true) {
				systemItems.push({
					name: "Automation",
					href: "/automation",
					icon: RefreshCw,
				});
			}

			// Billing — double-gated: only on cloud installs (admin_mode === true)
			// AND only for users with can_manage_billing permission. On self-hosted
			// installs (admin_mode === false) this item stays hidden entirely.
			if (canManageBilling) {
				systemItems.push({
					name: "Billing",
					href: "/billing",
					icon: CreditCard,
				});
			}

			if (
				canManageSettings() ||
				canManageHosts() ||
				canViewUsers() ||
				canManageUsers() ||
				canViewReports() ||
				canExportData()
			) {
				systemItems.push({
					name: "Settings",
					href: settingsHomeHref,
					icon: Settings,
					showUpgradeIcon: updateAvailable,
				});
			}

			if (systemItems.length > 0) {
				nav.push({
					section: "SYSTEM",
					items: systemItems,
				});
			}
		}

		return nav;
	};

	const navigation = buildNavigation();

	const isActive = (path) =>
		location.pathname === path ||
		(path !== "/" && location.pathname.startsWith(`${path}/`));

	// Auto-expand the nav item matching the current path on navigation
	const prevPathnameRef = useRef(location.pathname);
	useEffect(() => {
		const path = location.pathname;
		const prevPath = prevPathnameRef.current;
		prevPathnameRef.current = path;

		// Only auto-expand when navigating to a different base path
		if (path === prevPath) return;

		// Find which expandable item matches the new path
		let matched = null;
		for (const item of navigation) {
			if (item.items) {
				for (const sub of item.items) {
					if (
						sub.children &&
						(path === sub.href ||
							(sub.href !== "/" && path.startsWith(`${sub.href}/`)))
					) {
						matched = sub.name;
						break;
					}
				}
			}
			if (matched) break;
		}

		// Expand the matched item, or collapse if navigating to an unrelated page
		setExpandedNav(matched);
	}, [location.pathname, navigation]);

	// Get page title based on current route
	const getPageTitle = () => {
		const path = location.pathname;

		if (path === "/") return "Dashboard";
		if (path === "/hosts") return "Hosts";
		if (path === "/packages") return "Packages";
		if (path === "/reporting") return "Reporting";
		if (path === "/repositories" || path.startsWith("/repositories/"))
			return "Repositories";
		if (path === "/services") return "Services";
		if (path === "/docker") return "Docker";
		if (path === "/pro-action") return "Pro-Action";
		if (path === "/automation") return "Automation";
		if (path === "/patching" || path.startsWith("/patching/"))
			return "Patching";
		if (path === "/compliance" || path.startsWith("/compliance/"))
			return "Compliance";
		if (path === "/users") return "Users";
		if (path === "/permissions") return "Permissions";
		if (path === "/settings") return "Settings";
		if (path === "/audit-log") return "Audit Log";
		if (path === "/settings/profile") return "My Profile";
		if (path.startsWith("/hosts/")) return "Host Details";
		if (path.startsWith("/packages/")) return "Package Details";
		if (path.startsWith("/settings/")) return "Settings";

		return "PatchMon";
	};

	const pageTitle = titleOverride || getPageTitle();

	useEffect(() => {
		document.title =
			pageTitle === "PatchMon" ? "PatchMon" : `${pageTitle} - PatchMon`;
	}, [pageTitle]);

	const pageHeaderSlots = useMemo(
		() => ({
			statsEl: headerStatsEl,
			tabsEl: headerTabsEl,
			toolbarEl: headerToolbarEl,
			actionsEl: headerActionsEl,
			setTitle: setTitleOverride,
		}),
		[headerStatsEl, headerTabsEl, headerToolbarEl, headerActionsEl],
	);

	const searchShortcut = isMacPlatform() ? "⌘K" : "Ctrl+K";
	const closeSearch = useCallback(() => setSearchOpen(false), []);
	const closeLinks = useCallback(() => setLinksOpen(false), []);
	const openDonate = useCallback(() => {
		setLinksOpen(false);
		setShowDonateModal(true);
	}, []);

	useEffect(() => {
		const main = mainRef.current;
		if (!main || typeof MutationObserver === "undefined") return undefined;
		let frame = 0;
		const check = () => {
			frame = 0;
			setPageHasHeading(Boolean(main.querySelector("h1")));
		};
		const schedule = () => {
			if (!frame) frame = requestAnimationFrame(check);
		};
		check();
		const observer = new MutationObserver(schedule);
		observer.observe(main, { childList: true, subtree: true });
		return () => {
			observer.disconnect();
			if (frame) cancelAnimationFrame(frame);
		};
	}, []);

	const canSearch = canViewHostsAllowed;
	const hasDashboardItem = navigation.some((item) => item.name);

	useEffect(() => {
		if (!canSearch) return undefined;
		const onKeyDown = (e) => {
			if (e.target instanceof Element && e.target.closest(SHORTCUT_PASSTHROUGH))
				return;
			if (
				(e.metaKey || e.ctrlKey) &&
				!e.altKey &&
				e.key.toLowerCase() === "k"
			) {
				e.preventDefault();
				setSearchOpen((open) => !open);
			}
		};
		document.addEventListener("keydown", onKeyDown);
		return () => document.removeEventListener("keydown", onKeyDown);
	}, [canSearch]);

	useEffect(() => {
		const el = subheaderEl;
		if (!el || typeof ResizeObserver === "undefined") return undefined;
		const root = document.documentElement;
		const update = () => {
			root.style.setProperty("--app-subheader-h", `${el.offsetHeight}px`);
		};
		update();
		const observer = new ResizeObserver(update);
		observer.observe(el);
		const mutations = new MutationObserver(update);
		mutations.observe(el, { childList: true, subtree: true });
		return () => {
			observer.disconnect();
			mutations.disconnect();
			root.style.removeProperty("--app-subheader-h");
		};
	}, [subheaderEl]);

	useEffect(() => {
		const el = headerRef.current;
		if (!el || typeof ResizeObserver === "undefined") return undefined;
		const root = document.documentElement;
		const update = () =>
			root.style.setProperty("--app-header-h", `${el.offsetHeight}px`);
		update();
		const observer = new ResizeObserver(update);
		observer.observe(el);
		return () => {
			observer.disconnect();
			root.style.removeProperty("--app-header-h");
		};
	}, []);

	const renderSidebarSearch = (collapsed, withLabel = false) => (
		<Tooltip
			content={`Search (${searchShortcut})`}
			side={collapsed ? "right" : "bottom"}
			variant="label"
		>
			<button
				type="button"
				onClick={() => setSearchOpen(true)}
				aria-label="Search"
				aria-keyshortcuts="Meta+K Control+K"
				className={`flex flex-shrink-0 items-center gap-x-2.5 rounded-lg text-sm font-medium text-secondary-600 hover:text-primary-700 hover:bg-secondary-50 dark:text-secondary-200 dark:hover:text-primary-300 dark:hover:bg-secondary-700 transition-colors ${
					collapsed
						? "h-9 w-full justify-center"
						: withLabel
							? "w-full px-2 py-2 min-h-[36px]"
							: "h-9 w-9 justify-center"
				}`}
			>
				<Search className="h-[18px] w-[18px] shrink-0" />
				{withLabel && !collapsed && <span>Search</span>}
			</button>
		</Tooltip>
	);

	const renderMobileSearch = (withLabel) => (
		<button
			type="button"
			onClick={() => {
				setSidebarOpen(false);
				setSearchOpen(true);
			}}
			aria-label="Search"
			className={`flex flex-shrink-0 items-center rounded-md text-sm font-medium text-secondary-600 hover:bg-secondary-50 dark:text-white dark:hover:bg-secondary-700 min-h-[44px] ${
				withLabel ? "w-full px-2 py-3" : "h-11 w-11 justify-center"
			}`}
		>
			<Search className={`h-5 w-5 ${withLabel ? "mr-3" : ""}`} />
			{withLabel && "Search"}
		</button>
	);

	const settingsRailLinkClass = (active) =>
		`group flex items-center justify-center gap-x-2.5 rounded-lg px-2 py-1.5 text-sm leading-6 font-medium transition-all duration-200 min-h-[36px] ${
			active
				? "bg-primary-100 dark:bg-primary-600 text-primary-900 dark:text-white"
				: "text-secondary-700 dark:text-secondary-200 hover:text-primary-700 dark:hover:text-primary-300 hover:bg-secondary-50 dark:hover:bg-secondary-700"
		}`;

	const activeSettingsSection = settingsNav.items.find(
		(item) => item.href === settingsNav.activeHref,
	)?.section;
	const isSettingsGroupOpen = (section, prefs = settingsGroupPrefs) =>
		prefs[section] ?? section === activeSettingsSection;
	const toggleSettingsGroup = (section) => {
		setSettingsGroupPrefs((prev) => {
			const next = { ...prev, [section]: !isSettingsGroupOpen(section, prev) };
			try {
				localStorage.setItem("settingsNavGroups", JSON.stringify(next));
			} catch {}
			return next;
		});
	};
	const settingsGroupId = (section, mobile) =>
		`${mobile ? "mobile" : "desktop"}-settings-group-${section
			.toLowerCase()
			.replace(/[^a-z]+/g, "-")}`;

	const renderSettingsGroupHeader = (section, open, containsActive, mobile) => {
		const highlighted = containsActive;
		return (
			<button
				type="button"
				onClick={() => toggleSettingsGroup(section.section)}
				aria-expanded={open}
				aria-controls={settingsGroupId(section.section, mobile)}
				data-nav-active={(!mobile && highlighted) || undefined}
				className={`relative z-[1] flex w-full items-center rounded-lg text-left text-sm font-medium transition-all duration-200 ${
					mobile
						? "px-2 py-3 min-h-[44px] gap-x-3"
						: "gap-x-2.5 leading-6 px-2 py-2 min-h-[36px]"
				} ${
					highlighted
						? "bg-primary-100 dark:bg-primary-600 text-primary-900 dark:text-white"
						: "text-secondary-700 dark:text-secondary-200 hover:text-primary-700 dark:hover:text-primary-300 hover:bg-secondary-50 dark:hover:bg-secondary-700"
				}`}
			>
				<section.icon className="h-5 w-5 shrink-0" />
				<span className="min-w-0 flex-1 truncate" title={section.section}>
					{section.section}
				</span>
				<ChevronDown
					className={`h-4 w-4 shrink-0 text-secondary-400 transition-transform duration-200 motion-reduce:transition-none ${
						open ? "rotate-180" : ""
					}`}
				/>
			</button>
		);
	};

	const renderSettingsGroupItems = (section, open, mobile) => (
		<div
			id={settingsGroupId(section.section, mobile)}
			inert={open ? undefined : ""}
			className={`grid transition-[grid-template-rows] duration-200 ease-out motion-reduce:transition-none ${
				open ? "grid-rows-[1fr]" : "grid-rows-[0fr]"
			}`}
		>
			<ul
				className={`${mobile ? "ml-8" : "ml-7"} min-h-0 space-y-0.5 overflow-hidden border-l border-secondary-200 pl-2 pt-0.5 dark:border-secondary-700`}
			>
				{section.items.map((item) => {
					const active = item.href === settingsNav.activeHref;
					return (
						<li key={item.href}>
							<Link
								to={item.href}
								aria-current={active ? "page" : undefined}
								onClick={mobile ? () => setSidebarOpen(false) : undefined}
								className={navChildClass(active, mobile)}
							>
								<item.icon className="h-4 w-4 shrink-0" />
								<span>{item.name}</span>
								{item.lockedTier && <TierBadge tier={item.lockedTier} />}
							</Link>
						</li>
					);
				})}
			</ul>
		</div>
	);

	const renderDesktopSettingsNav = () => (
		<>
			<li className="mb-1">{renderMainMenuButton(sidebarCollapsed)}</li>
			<li>
				<ul className="space-y-0.5">
					{settingsNav.sections.map((section) => {
						const containsActive = section.section === activeSettingsSection;
						if (sidebarCollapsed) {
							const target =
								section.items.find((i) => i.href === settingsNav.activeHref) ??
								section.items[0];
							return (
								<li key={section.section}>
									<Link
										to={target.href}
										data-nav-active={containsActive || undefined}
										aria-current={containsActive ? "page" : undefined}
										aria-label={section.section}
										title={section.section}
										className={settingsRailLinkClass(containsActive)}
									>
										<section.icon className="mx-auto h-5 w-5 shrink-0" />
									</Link>
								</li>
							);
						}
						const open = isSettingsGroupOpen(section.section);
						return (
							<li key={section.section}>
								{renderSettingsGroupHeader(
									section,
									open,
									containsActive,
									false,
								)}
								{renderSettingsGroupItems(section, open, false)}
							</li>
						);
					})}
				</ul>
			</li>
		</>
	);

	const renderMobileSettingsNav = () => (
		<>
			{renderMainMenuButton(false, true)}
			<div className="space-y-1">
				{settingsNav.sections.map((section) => {
					const open = isSettingsGroupOpen(section.section);
					return (
						<div key={section.section}>
							{renderSettingsGroupHeader(
								section,
								open,
								section.section === activeSettingsSection,
								true,
							)}
							{renderSettingsGroupItems(section, open, true)}
						</div>
					);
				})}
			</div>
		</>
	);

	const renderMainMenuButton = (collapsed, mobile = false) => {
		const button = (
			<button
				type="button"
				onClick={() => {
					let target = "/";
					try {
						target = sessionStorage.getItem("lastMainPath") || "/";
					} catch {}
					navigate(target);
				}}
				aria-label={collapsed ? "Main Menu" : undefined}
				className={`flex w-full items-center gap-x-2.5 rounded-lg text-sm leading-6 font-medium text-secondary-700 hover:text-primary-700 hover:bg-secondary-50 dark:text-secondary-200 dark:hover:text-primary-300 dark:hover:bg-secondary-700 transition-colors ${
					mobile
						? "px-2 py-3 min-h-[44px]"
						: collapsed
							? "justify-center px-2 py-1.5 min-h-[36px]"
							: "px-2 py-2 min-h-[36px]"
				}`}
			>
				<ArrowLeft className="h-5 w-5 shrink-0" />
				{!collapsed && <span>Main Menu</span>}
			</button>
		);
		return collapsed ? (
			<Tooltip content="Main Menu" side="right" variant="label">
				{button}
			</Tooltip>
		) : (
			button
		);
	};

	const handleLogout = async () => {
		await logout();
	};

	const handleAddHost = () => {
		// Navigate to hosts page with add modal parameter
		navigate("/hosts?action=add");
	};

	// Short format for navigation area
	const formatRelativeTimeShort = (date) => {
		if (!date) return "Never";

		const now = new Date();
		const dateObj = new Date(date);

		// Check if date is valid
		if (Number.isNaN(dateObj.getTime())) return "Invalid date";

		const diff = now - dateObj;
		const seconds = Math.floor(diff / 1000);
		const minutes = Math.floor(seconds / 60);
		const hours = Math.floor(minutes / 60);
		const days = Math.floor(hours / 24);

		if (days > 0) return `${days}d ago`;
		if (hours > 0) return `${hours}h ago`;
		if (minutes > 0) return `${minutes}m ago`;
		return `${seconds}s ago`;
	};

	const isSettingsPage = location.pathname.startsWith("/settings");
	useScrollMore(
		desktopNavRef,
		`${isSettingsPage}-${sidebarCollapsed}-${expandedNav}`,
	);
	useScrollMore(
		mobileNavRef,
		`${isSettingsPage}-${sidebarOpen}-${expandedNav}`,
	);
	const menuIntentRef = useRef(0);
	const markMenuIntent = useCallback(() => {
		menuIntentRef.current = Date.now();
	}, []);
	// biome-ignore lint/correctness/useExhaustiveDependencies: runs when the sidebar switches between main and settings menus
	useEffect(() => {
		const intended = Date.now() - menuIntentRef.current < MENU_INTENT_WINDOW_MS;
		menuIntentRef.current = 0;
		if (!intended) return undefined;
		const current = document.activeElement;
		if (
			current &&
			current !== document.body &&
			current.isConnected &&
			!current.closest(".app-sidebar")
		)
			return undefined;
		const timer = setTimeout(() => {
			const scopes = [...document.querySelectorAll(".app-sidebar")].filter(
				(el) => el.getClientRects().length > 0,
			);
			for (const scope of scopes) {
				const target =
					scope.querySelector(
						'nav [aria-current="page"]:not([inert] *), nav [data-nav-active="true"]:not([inert] *)',
					) ?? scope.querySelector("nav a:not([inert] *)");
				if (target) {
					target.focus();
					break;
				}
			}
		}, MENU_SWAP_MS + 20);
		return () => clearTimeout(timer);
	}, [isSettingsPage]);
	useEffect(() => {
		if (isSettingsPage || SETTINGS_ALIAS_PATHS.includes(location.pathname))
			return;
		try {
			sessionStorage.setItem(
				"lastMainPath",
				location.pathname + location.search,
			);
		} catch {}
	}, [isSettingsPage, location.pathname, location.search]);

	useEffect(() => {
		localStorage.setItem("sidebarCollapsed", JSON.stringify(pinnedCollapsed));
	}, [pinnedCollapsed]);

	// Set CSS custom properties for glassmorphism and theme colors in dark mode
	useEffect(() => {
		const updateThemeStyles = () => {
			const isDark = document.documentElement.classList.contains("dark");
			const root = document.documentElement;

			if (isGlass) {
				for (const [name, value] of Object.entries(
					glassShellVars(isDark, themeConfig?.app),
				)) {
					root.style.setProperty(name, value);
				}
				return;
			}
			for (const name of GLASS_ONLY_VARS) root.style.removeProperty(name);

			if (isDark && themeConfig?.app) {
				// App background tracks the active dark theme preset.
				root.style.setProperty("--app-bg-primary", themeConfig.app.bgPrimary);

				// Glass navigation bars - very light for pattern visibility
				root.style.setProperty("--sidebar-bg", "rgba(0, 0, 0, 0.15)");
				root.style.setProperty("--sidebar-blur", "blur(12px)");
				root.style.setProperty("--topbar-bg", "rgba(0, 0, 0, 0.15)");
				root.style.setProperty("--topbar-blur", "blur(12px)");
				root.style.setProperty("--button-bg", "rgba(255, 255, 255, 0.15)");
				root.style.setProperty("--button-blur", "blur(8px)");

				// Theme-colored cards and buttons - darker to stand out
				root.style.setProperty("--card-bg", themeConfig.app.cardBg);
				root.style.setProperty("--card-border", themeConfig.app.cardBorder);
				root.style.setProperty("--card-bg-hover", themeConfig.app.bgTertiary);
				root.style.setProperty("--theme-button-bg", themeConfig.app.buttonBg);
				root.style.setProperty(
					"--theme-button-hover",
					themeConfig.app.buttonHover,
				);
			} else {
				// Light mode - standard colors
				root.style.setProperty("--app-bg-primary", "#f8fafc");
				root.style.setProperty("--sidebar-bg", "white");
				root.style.setProperty("--sidebar-blur", "none");
				root.style.setProperty("--topbar-bg", "white");
				root.style.setProperty("--topbar-blur", "none");
				root.style.setProperty("--button-bg", "white");
				root.style.setProperty("--button-blur", "none");
				root.style.setProperty("--card-bg", "white");
				root.style.setProperty("--card-border", "#e5e7eb");
				root.style.setProperty("--card-bg-hover", "#f9fafb");
				root.style.setProperty("--theme-button-bg", "#f3f4f6");
				root.style.setProperty("--theme-button-hover", "#e5e7eb");
			}
		};

		updateThemeStyles();

		// Watch for dark mode changes
		const observer = new MutationObserver(() => {
			updateThemeStyles();
		});

		observer.observe(document.documentElement, {
			attributes: true,
			attributeFilter: ["class"],
		});

		return () => observer.disconnect();
	}, [themeConfig, isGlass]);

	const menuMode = isSettingsPage ? "settings" : "main";
	const desktopMainNav = (
		<>
			{/* Show message for users with very limited permissions */}
			{navigation.length === 0 && (
				<li className="px-2 py-4 text-center">
					<div className="text-sm text-secondary-500 dark:text-white/70">
						<p className="mb-2">Limited access</p>
						<p className="text-xs">
							Contact your administrator for additional permissions
						</p>
					</div>
				</li>
			)}
			{canSearch && !hasDashboardItem && (
				<li className="mb-1">{renderSidebarSearch(sidebarCollapsed, true)}</li>
			)}
			{navigation.map((item) => {
				if (item.name) {
					// Single item (Dashboard)
					return (
						<li
							key={item.name}
							className={`mb-1 flex gap-1 ${sidebarCollapsed ? "flex-col" : "items-center"}`}
						>
							<Link
								to={item.href}
								data-nav-active={isActive(item.href) || undefined}
								className={`group flex flex-1 min-w-0 items-center gap-x-2.5 rounded-lg text-sm leading-6 font-medium transition-all duration-200 min-h-[36px] ${
									isActive(item.href)
										? "bg-primary-100 dark:bg-primary-600 text-primary-900 dark:text-white"
										: "text-secondary-700 dark:text-secondary-200 hover:text-primary-700 dark:hover:text-primary-300 hover:bg-secondary-50 dark:hover:bg-secondary-700"
								} ${sidebarCollapsed ? "justify-center px-2 py-1.5" : "px-2 py-2"}`}
								onMouseEnter={() => prefetchRoute(item.href)}
								title={sidebarCollapsed ? item.name : ""}
							>
								<item.icon
									className={`h-5 w-5 shrink-0 ${sidebarCollapsed ? "mx-auto" : ""}`}
								/>
								{!sidebarCollapsed && (
									<span className="truncate">{item.name}</span>
								)}
							</Link>
							{canSearch && renderSidebarSearch(sidebarCollapsed)}
						</li>
					);
				} else if (item.section) {
					// Section with items
					return (
						<li
							key={item.section}
							className="mt-2 pt-2 border-t border-secondary-100 dark:border-white/5 first:mt-0 first:pt-0 first:border-t-0"
						>
							{!sidebarCollapsed && (
								<h3 className="text-[11px] font-medium text-secondary-400 dark:text-white/50 uppercase tracking-widest mb-1.5 px-2">
									{item.section}
								</h3>
							)}
							<ul className="space-y-0.5">
								{item.items.map((subItem) => {
									return (
										<li key={subItem.name}>
											{subItem.name === "Hosts" && canManageHosts() ? (
												// Special handling for Hosts item with integrated + button
												<div className="flex items-center gap-1">
													<Link
														to={subItem.href}
														data-nav-active={
															isActive(subItem.href) || undefined
														}
														className={`group flex items-center gap-x-2.5 rounded-lg text-sm leading-6 font-medium transition-all duration-200 flex-1 min-h-[36px] ${
															isActive(subItem.href)
																? "bg-primary-100 dark:bg-primary-600 text-primary-900 dark:text-white"
																: "text-secondary-700 dark:text-secondary-200 hover:text-primary-700 dark:hover:text-primary-300 hover:bg-secondary-50 dark:hover:bg-secondary-700"
														} ${sidebarCollapsed ? "justify-center px-2 py-1.5" : "px-2 py-2"}`}
														onMouseEnter={() => prefetchRoute(subItem.href)}
														title={sidebarCollapsed ? subItem.name : ""}
													>
														<subItem.icon
															className={`h-5 w-5 shrink-0 ${sidebarCollapsed ? "mx-auto" : ""}`}
														/>
														{!sidebarCollapsed && (
															<span className="truncate flex items-center gap-2 flex-1">
																{subItem.name}
																{subItem.name === "Hosts" && (
																	<HostsNavBadge
																		total={hostsBadgeTotal}
																		connected={hostsConnected}
																	/>
																)}
																{/* {subItem.name === "Packages" &&
																				stats?.cards?.totalOutdatedPackages !==
																					undefined && (
																					<span className="ml-2 inline-flex items-center justify-center px-1.5 py-0.5 text-xs rounded bg-secondary-100 text-secondary-700">
																						{stats.cards.totalOutdatedPackages}
																					</span>
																				)} */}
																{/* {subItem.name === "Repos" &&
																				stats?.cards?.totalRepos !==
																					undefined && (
																					<span className="ml-2 inline-flex items-center justify-center px-1.5 py-0.5 text-xs rounded bg-secondary-100 text-secondary-700">
																						{stats.cards.totalRepos}
																					</span>
																				)} */}
															</span>
														)}
														{!sidebarCollapsed && (
															<button
																type="button"
																onClick={(e) => {
																	e.preventDefault();
																	handleAddHost();
																}}
																className="ml-auto flex items-center justify-center w-5 h-5 rounded-full border-2 border-current opacity-60 hover:opacity-100 transition-all duration-200 self-center"
																title="Add Host"
															>
																<Plus className="h-3 w-3" />
															</button>
														)}
													</Link>
												</div>
											) : (
												// Standard navigation item
												<>
													<Link
														to={subItem.href}
														data-nav-active={
															isActive(subItem.href) || undefined
														}
														className={`group flex items-center gap-x-2.5 rounded-lg text-sm leading-6 font-medium transition-all duration-200 min-h-[36px] ${
															isActive(subItem.href)
																? "bg-primary-100 dark:bg-primary-600 text-primary-900 dark:text-white"
																: "text-secondary-700 dark:text-secondary-200 hover:text-primary-700 dark:hover:text-primary-300 hover:bg-secondary-50 dark:hover:bg-secondary-700"
														} ${sidebarCollapsed ? "justify-center px-2 py-1.5 relative" : "px-2 py-2"} ${
															subItem.comingSoon
																? "opacity-50 cursor-not-allowed"
																: ""
														}`}
														title={sidebarCollapsed ? subItem.name : ""}
														onMouseEnter={() =>
															!subItem.comingSoon && prefetchRoute(subItem.href)
														}
														onClick={(e) => {
															if (subItem.comingSoon) {
																e.preventDefault();
																return;
															}
															if (subItem.children) {
																if (subItem.href.startsWith("#")) {
																	e.preventDefault();
																}
																setExpandedNav(
																	expandedNav === subItem.name
																		? null
																		: subItem.name,
																);
															}
														}}
													>
														<div
															className={`flex items-center ${sidebarCollapsed ? "justify-center" : ""}`}
														>
															<subItem.icon
																className={`h-5 w-5 shrink-0 ${sidebarCollapsed ? "mx-auto" : ""}`}
															/>
															{sidebarCollapsed && subItem.showUpgradeIcon && (
																<UpgradeNotificationIcon className="h-3 w-3 absolute -top-1 -right-1" />
															)}
														</div>
														{!sidebarCollapsed && (
															<span className="truncate flex items-center gap-2 flex-1">
																{subItem.name}
																{subItem.name === "Hosts" && (
																	<HostsNavBadge
																		total={hostsBadgeTotal}
																		connected={hostsConnected}
																	/>
																)}
																{subItem.name === "Reporting" && alertStats && (
																	<div className="ml-2 flex items-center gap-0.5">
																		{(alertStats.informational || 0) > 0 && (
																			<span className="inline-flex items-center justify-center px-1.5 py-0.5 text-xs rounded bg-blue-100 text-blue-700 dark:bg-blue-900 dark:text-blue-200">
																				{alertStats.informational}
																			</span>
																		)}
																		{(alertStats.warning || 0) > 0 && (
																			<span className="inline-flex items-center justify-center px-1.5 py-0.5 text-xs rounded bg-yellow-100 text-yellow-700 dark:bg-yellow-900 dark:text-yellow-200">
																				{alertStats.warning}
																			</span>
																		)}
																		{(alertStats.error || 0) > 0 && (
																			<span className="inline-flex items-center justify-center px-1.5 py-0.5 text-xs rounded bg-orange-100 text-orange-700 dark:bg-orange-900 dark:text-orange-200">
																				{alertStats.error}
																			</span>
																		)}
																		{(alertStats.critical || 0) > 0 && (
																			<span className="inline-flex items-center justify-center px-1.5 py-0.5 text-xs rounded bg-red-100 text-red-700 dark:bg-red-900 dark:text-red-200">
																				{alertStats.critical}
																			</span>
																		)}
																	</div>
																)}
																{subItem.comingSoon && (
																	<span className="text-xs bg-secondary-100 text-secondary-600 px-1.5 py-0.5 rounded">
																		Soon
																	</span>
																)}
																{subItem.alpha && (
																	<span className="text-[10px] bg-purple-50 dark:bg-purple-900/50 text-purple-600 dark:text-purple-300 px-1 py-px rounded font-medium leading-tight">
																		Alpha
																	</span>
																)}
																{subItem.beta && (
																	<span className="text-[10px] bg-blue-50 dark:bg-blue-900/50 text-blue-600 dark:text-blue-300 px-1 py-px rounded font-medium leading-tight">
																		Beta
																	</span>
																)}
																{subItem.new && (
																	<span className="text-[10px] bg-green-50 dark:bg-green-900/50 text-green-600 dark:text-green-300 px-1 py-px rounded font-medium leading-tight">
																		New
																	</span>
																)}
																{subItem.lockedTier && (
																	<TierBadge tier={subItem.lockedTier} />
																)}
																{subItem.showUpgradeIcon && (
																	<UpgradeNotificationIcon className="h-3 w-3" />
																)}
																{subItem.children && !sidebarCollapsed && (
																	<ChevronDown
																		className={`ml-auto h-4 w-4 shrink-0 text-secondary-400 transition-transform duration-200 ${
																			expandedNav === subItem.name
																				? "rotate-180"
																				: ""
																		}`}
																	/>
																)}
															</span>
														)}
													</Link>
													{/* Expandable children */}
													{subItem.children &&
														!sidebarCollapsed &&
														expandedNav === subItem.name && (
															<ul className="ml-7 mt-0.5 space-y-0.5 border-l border-secondary-200 dark:border-secondary-700 pl-2">
																{subItem.children.map((child) => (
																	<li key={child.name}>
																		{child.external ? (
																			<a
																				href={child.href}
																				target={
																					child.href.startsWith("mailto:")
																						? undefined
																						: "_blank"
																				}
																				rel="noopener noreferrer"
																				className="block text-[13px] py-1 px-2 rounded transition-colors text-secondary-500 dark:text-white hover:text-secondary-900 dark:hover:text-primary-400"
																			>
																				{child.name}
																			</a>
																		) : (
																			<Link
																				to={child.href}
																				className={navChildClass(
																					isNavChildActive(
																						location,
																						subItem,
																						child,
																					),
																					false,
																				)}
																			>
																				{child.icon && (
																					<child.icon className="h-4 w-4 shrink-0" />
																				)}
																				<span>{child.name}</span>
																				{child.lockedTier && (
																					<TierBadge tier={child.lockedTier} />
																				)}
																			</Link>
																		)}
																	</li>
																))}
															</ul>
														)}
												</>
											)}
										</li>
									);
								})}
							</ul>
						</li>
					);
				}
				return null;
			})}
		</>
	);
	const mobileMainNav = (
		<>
			{/* Show message for users with very limited permissions */}
			{navigation.length === 0 && (
				<div className="px-2 py-4 text-center">
					<div className="text-sm text-secondary-500 dark:text-white/70">
						<p className="mb-2">Limited access</p>
						<p className="text-xs">
							Contact your administrator for additional permissions
						</p>
					</div>
				</div>
			)}
			{canSearch && !hasDashboardItem && renderMobileSearch(true)}
			{navigation.map((item) => {
				if (item.name) {
					// Single item (Dashboard)
					return (
						<div key={item.name} className="flex items-center gap-1">
							<Link
								to={item.href}
								className={`group flex flex-1 min-w-0 items-center px-2 py-3 text-sm font-medium rounded-md min-h-[44px] ${
									isActive(item.href)
										? "bg-primary-100 dark:bg-primary-600 text-primary-900 dark:text-white"
										: "text-secondary-600 dark:text-white hover:bg-secondary-50 dark:hover:bg-secondary-700 hover:text-secondary-900 dark:hover:text-white"
								}`}
								onMouseEnter={() => prefetchRoute(item.href)}
								onClick={() => setSidebarOpen(false)}
							>
								<item.icon className="mr-3 h-5 w-5" />
								{item.name}
							</Link>
							{canSearch && renderMobileSearch(false)}
						</div>
					);
				} else if (item.section) {
					// Section with items
					return (
						<div key={item.section}>
							<h3 className="text-xs font-semibold text-secondary-500 dark:text-white uppercase tracking-wider mb-2">
								{item.section}
							</h3>
							<div className="space-y-1">
								{item.items
									.filter((subItem) => !subItem.comingSoon)
									.map((subItem) => (
										<div key={subItem.name}>
											{subItem.name === "Hosts" && canManageHosts() ? (
												// Special handling for Hosts item with integrated + button (mobile)
												<Link
													to={subItem.href}
													className={`group flex items-center px-2 py-3 text-sm font-medium rounded-md min-h-[44px] ${
														isActive(subItem.href)
															? "bg-primary-100 dark:bg-primary-600 text-primary-900 dark:text-white"
															: "text-secondary-600 dark:text-white hover:bg-secondary-50 dark:hover:bg-secondary-700 hover:text-secondary-900 dark:hover:text-white"
													}`}
													onMouseEnter={() => prefetchRoute(subItem.href)}
													onClick={() => setSidebarOpen(false)}
												>
													<subItem.icon className="mr-3 h-5 w-5" />
													<span className="flex items-center gap-2 flex-1">
														{subItem.name}
														{subItem.name === "Hosts" && (
															<HostsNavBadge
																total={hostsBadgeTotal}
																connected={hostsConnected}
															/>
														)}
													</span>
													<button
														type="button"
														onClick={(e) => {
															e.preventDefault();
															setSidebarOpen(false);
															handleAddHost();
														}}
														className="ml-auto flex items-center justify-center w-5 h-5 rounded-full border-2 border-current opacity-60 hover:opacity-100 transition-all duration-200 self-center"
														title="Add Host"
													>
														<Plus className="h-3 w-3" />
													</button>
												</Link>
											) : (
												// Standard navigation item (mobile)
												<>
													<Link
														to={subItem.href}
														className={`group flex items-center px-2 py-2 text-sm font-medium rounded-md ${
															isActive(subItem.href)
																? "bg-primary-100 dark:bg-primary-600 text-primary-900 dark:text-white"
																: "text-secondary-600 dark:text-white hover:bg-secondary-50 dark:hover:bg-secondary-700 hover:text-secondary-900 dark:hover:text-white"
														} ${subItem.comingSoon ? "opacity-50 cursor-not-allowed" : ""}`}
														onMouseEnter={() =>
															!subItem.comingSoon && prefetchRoute(subItem.href)
														}
														onClick={(e) => {
															if (subItem.comingSoon) {
																e.preventDefault();
																return;
															}
															if (subItem.children) {
																if (subItem.href.startsWith("#")) {
																	e.preventDefault();
																}
																setExpandedNav(
																	expandedNav === subItem.name
																		? null
																		: subItem.name,
																);
															} else if (
																!subItem.href.startsWith("/settings")
															) {
																setSidebarOpen(false);
															}
														}}
													>
														<subItem.icon className="mr-3 h-5 w-5" />
														<span className="flex items-center gap-2 flex-1">
															{subItem.name}
															{subItem.name === "Hosts" && (
																<HostsNavBadge
																	total={hostsBadgeTotal}
																	connected={hostsConnected}
																/>
															)}
															{subItem.name === "Reporting" && alertStats && (
																<div className="ml-2 flex items-center gap-0.5">
																	{(alertStats.informational || 0) > 0 && (
																		<span className="inline-flex items-center justify-center px-1.5 py-0.5 text-xs rounded bg-blue-100 text-blue-700 dark:bg-blue-900 dark:text-blue-200">
																			{alertStats.informational}
																		</span>
																	)}
																	{(alertStats.warning || 0) > 0 && (
																		<span className="inline-flex items-center justify-center px-1.5 py-0.5 text-xs rounded bg-yellow-100 text-yellow-700 dark:bg-yellow-900 dark:text-yellow-200">
																			{alertStats.warning}
																		</span>
																	)}
																	{(alertStats.error || 0) > 0 && (
																		<span className="inline-flex items-center justify-center px-1.5 py-0.5 text-xs rounded bg-orange-100 text-orange-700 dark:bg-orange-900 dark:text-orange-200">
																			{alertStats.error}
																		</span>
																	)}
																	{(alertStats.critical || 0) > 0 && (
																		<span className="inline-flex items-center justify-center px-1.5 py-0.5 text-xs rounded bg-red-100 text-red-700 dark:bg-red-900 dark:text-red-200">
																			{alertStats.critical}
																		</span>
																	)}
																</div>
															)}
															{subItem.comingSoon && (
																<span className="text-xs bg-secondary-100 dark:bg-secondary-600 text-secondary-600 dark:text-secondary-200 px-1.5 py-0.5 rounded">
																	Soon
																</span>
															)}
															{subItem.alpha && (
																<span className="text-[10px] bg-purple-50 dark:bg-purple-900/50 text-purple-600 dark:text-purple-300 px-1 py-px rounded font-medium leading-tight">
																	Alpha
																</span>
															)}
															{subItem.beta && (
																<span className="text-[10px] bg-blue-50 dark:bg-blue-900/50 text-blue-600 dark:text-blue-300 px-1 py-px rounded font-medium leading-tight">
																	Beta
																</span>
															)}
															{subItem.new && (
																<span className="text-[10px] bg-green-50 dark:bg-green-900/50 text-green-600 dark:text-green-300 px-1 py-px rounded font-medium leading-tight">
																	New
																</span>
															)}
															{subItem.lockedTier && (
																<TierBadge tier={subItem.lockedTier} />
															)}
															{subItem.children && (
																<ChevronDown
																	className={`ml-auto h-4 w-4 shrink-0 text-secondary-400 transition-transform duration-200 ${
																		expandedNav === subItem.name
																			? "rotate-180"
																			: ""
																	}`}
																/>
															)}
														</span>
													</Link>
													{/* Expandable children (mobile) */}
													{subItem.children && expandedNav === subItem.name && (
														<ul className="ml-8 mt-0.5 space-y-0.5 border-l border-secondary-200 dark:border-secondary-700 pl-2">
															{subItem.children.map((child) => (
																<li key={child.name}>
																	{child.external ? (
																		<a
																			href={child.href}
																			target={
																				child.href.startsWith("mailto:")
																					? undefined
																					: "_blank"
																			}
																			rel="noopener noreferrer"
																			className="block text-sm py-2 px-2 rounded transition-colors min-h-[44px] flex items-center text-secondary-500 dark:text-white hover:text-secondary-900 dark:hover:text-primary-400"
																			onClick={() => setSidebarOpen(false)}
																		>
																			{child.name}
																		</a>
																	) : (
																		<Link
																			to={child.href}
																			className={navChildClass(
																				isNavChildActive(
																					location,
																					subItem,
																					child,
																				),
																				true,
																			)}
																			onClick={() => setSidebarOpen(false)}
																		>
																			{child.icon && (
																				<child.icon className="h-4 w-4 shrink-0" />
																			)}
																			<span>{child.name}</span>
																			{child.lockedTier && (
																				<TierBadge tier={child.lockedTier} />
																			)}
																		</Link>
																	)}
																</li>
															))}
														</ul>
													)}
												</>
											)}
										</div>
									))}
							</div>
						</div>
					);
				}
				return null;
			})}
		</>
	);

	return (
		<SidebarContext.Provider
			value={{
				setSidebarCollapsed,
				sidebarCollapsed,
			}}
		>
			<PageHeaderContext.Provider value={pageHeaderSlots}>
				<div
					className="min-h-screen relative overflow-hidden"
					data-shell-enter={entering && motionAllowed ? "" : undefined}
					style={{ backgroundColor: "var(--app-bg-primary)" }}
				>
					{isGlass ? (
						<AmbientBackground />
					) : (
						<>
							{/* Static triangle mesh background. Dark mode only on the authenticated app. */}
							<div
								aria-hidden="true"
								className="patchmon-mesh-bg fixed inset-0 w-full h-full pointer-events-none hidden dark:block"
								style={{ zIndex: 0 }}
							/>
							{/* Subtle dark vignette — only in dark mode, where the base bg is black. */}
							<div
								aria-hidden="true"
								className="fixed inset-0 bg-gradient-to-br from-black/10 to-black/20 hidden dark:block pointer-events-none"
								style={{ zIndex: 2 }}
							/>
						</>
					)}
					{/* Mobile sidebar */}
					<div
						className={`fixed inset-0 z-[60] lg:hidden ${sidebarOpen ? "block" : "hidden"}`}
					>
						<button
							type="button"
							className="fixed inset-0 bg-secondary-600 bg-opacity-75 cursor-default"
							onClick={() => setSidebarOpen(false)}
							aria-label="Close sidebar"
						/>
						<div
							className="app-sidebar relative flex h-full w-full max-w-[280px] flex-col bg-white dark:border-r dark:border-white/10 pb-4 pt-5 shadow-xl"
							onClickCapture={markMenuIntent}
							style={{
								backgroundColor: "var(--sidebar-bg, white)",
								backdropFilter: "var(--sidebar-blur, none)",
								WebkitBackdropFilter: "var(--sidebar-blur, none)",
							}}
						>
							<div className="absolute right-0 top-0 -mr-12 pt-2">
								<button
									type="button"
									className="ml-1 flex h-11 w-11 min-w-[44px] min-h-[44px] items-center justify-center rounded-full bg-secondary-600/90 hover:bg-secondary-600 focus:outline-none focus:ring-2 focus:ring-inset focus:ring-white transition-colors"
									onClick={() => setSidebarOpen(false)}
									aria-label="Close sidebar"
								>
									<X className="h-6 w-6 text-white" />
								</button>
							</div>
							<div className="flex flex-shrink-0 items-center justify-center px-4">
								<Link to="/" className="flex items-center">
									<Logo className="h-10 w-auto" alt="PatchMon Logo" />
								</Link>
							</div>
							<nav
								ref={mobileNavRef}
								className="sidebar-scroll mt-8 min-h-0 flex-1 space-y-6 overflow-y-auto px-2"
							>
								<MenuSwap
									mode={menuMode}
									depth={menuDepth}
									panelClassName="space-y-6"
									renderPanel={(m) =>
										m === "settings" ? renderMobileSettingsNav() : mobileMainNav
									}
								/>

								{/* Mobile Logout Section */}
								<div className="mt-8 pt-4 border-t border-secondary-200 dark:border-secondary-700">
									<div className="px-2 space-y-1">
										<button
											type="button"
											onClick={() => {
												setLinksOpen(true);
												setSidebarOpen(false);
											}}
											className="w-full group flex items-center px-2 py-2 text-sm font-medium rounded-md text-secondary-600 dark:text-white hover:bg-secondary-50 dark:hover:bg-secondary-700 hover:text-secondary-900 dark:hover:text-white min-h-[44px]"
										>
											<Link2 className="mr-3 h-5 w-5" />
											Links
										</button>
										<Link
											to="/settings/profile"
											className={`group flex items-center px-2 py-2 text-sm font-medium rounded-md ${
												isActive("/settings/profile")
													? "bg-primary-100 dark:bg-primary-600 text-primary-900 dark:text-white"
													: "text-secondary-600 dark:text-white hover:bg-secondary-50 dark:hover:bg-secondary-700 hover:text-secondary-900 dark:hover:text-white"
											}`}
											onClick={() => setSidebarOpen(false)}
										>
											{isRenderableAvatarSrc(user?.avatar_url) ? (
												<img
													src={user.avatar_url}
													alt={user.username}
													className="mr-3 h-5 w-5 rounded-full object-cover"
												/>
											) : (
												<UserCircle className="mr-3 h-5 w-5" />
											)}
											<span className="flex items-center gap-2">
												{user?.first_name || user?.username}
											</span>
										</Link>
										<button
											type="button"
											onClick={() => {
												handleLogout();
												setSidebarOpen(false);
											}}
											className="w-full group flex items-center px-2 py-3 text-sm font-medium rounded-md text-secondary-600 dark:text-white hover:bg-secondary-50 dark:hover:bg-secondary-700 hover:text-secondary-900 dark:hover:text-white min-h-[44px]"
										>
											<LogOut className="mr-3 h-5 w-5" />
											Sign out
										</button>
									</div>
								</div>
							</nav>
						</div>
					</div>

					{/* Desktop sidebar */}
					<div
						onClickCapture={markMenuIntent}
						className={`app-sidebar-shell hidden lg:fixed lg:inset-y-0 z-[100] lg:flex lg:flex-col transition-all duration-300 relative ${
							sidebarCollapsed ? "lg:w-16" : "lg:w-[13.5rem]"
						} bg-white dark:bg-transparent`}
						onMouseEnter={() => setIsSidebarHovered(true)}
						onMouseLeave={() => setIsSidebarHovered(false)}
					>
						{/* Pin/unpin button: toggles the persisted pinned state. When pinned-expanded
					    the sidebar stays static; when pinned-collapsed, hover temporarily expands it. */}
						<button
							type="button"
							onClick={() => setPinnedCollapsed(!pinnedCollapsed)}
							className="absolute top-5 -right-3 z-[200] flex items-center justify-center w-6 h-6 rounded-full bg-white border border-secondary-300 dark:border-white/20 shadow-md hover:bg-secondary-50 transition-colors"
							style={{
								backgroundColor: "var(--button-bg, white)",
								backdropFilter: "var(--button-blur, none)",
								WebkitBackdropFilter: "var(--button-blur, none)",
							}}
							title={
								pinnedCollapsed
									? "Pin sidebar expanded"
									: "Collapse sidebar (hover to peek)"
							}
						>
							{pinnedCollapsed ? (
								<ChevronRight className="h-4 w-4 text-secondary-700 dark:text-white" />
							) : (
								<ChevronLeft className="h-4 w-4 text-secondary-700 dark:text-white" />
							)}
						</button>

						<div
							className={`app-sidebar flex grow flex-col gap-y-5 border-r border-secondary-200 dark:border-white/10 bg-white ${
								sidebarCollapsed ? "px-2 shadow-lg" : "px-2"
							}`}
							style={{
								backgroundColor: "var(--sidebar-bg, white)",
								backdropFilter: "var(--sidebar-blur, none)",
								WebkitBackdropFilter: "var(--sidebar-blur, none)",
								overflowY: "auto",
								overflowX: "visible",
							}}
						>
							<div
								className={`flex h-14 shrink-0 items-center border-b border-secondary-200 dark:border-white/10 ${
									sidebarCollapsed ? "justify-center" : "justify-center"
								}`}
							>
								{sidebarCollapsed ? (
									<Link to="/" className="flex items-center">
										<img
											src={`${resolveLogoPath(settings?.favicon, "favicon")}?v=${
												settings?.updated_at
													? new Date(settings.updated_at).getTime()
													: Date.now()
											}`}
											alt="PatchMon"
											className="h-12 w-12 object-contain"
											onError={(e) => {
												e.target.src = `/assets/logo_square_default.svg?v=${Date.now()}`;
											}}
										/>
									</Link>
								) : (
									<Link to="/" className="flex items-center">
										<Logo className="h-10 w-auto" alt="PatchMon Logo" />
									</Link>
								)}
							</div>
							<nav
								ref={desktopNavRef}
								className={`sidebar-scroll flex-1 flex flex-col overflow-y-auto overflow-x-hidden min-h-0${
									isGlass ? " relative glass-nav" : ""
								}`}
							>
								{isGlass && (
									<span
										aria-hidden="true"
										className="glass-nav-indicator"
										style={
											navIndicator
												? {
														width: navIndicator.width,
														height: navIndicator.height,
														transform: `translate3d(${navIndicator.left}px, ${navIndicator.top}px, 0)`,
													}
												: { opacity: 0 }
										}
									/>
								)}
								<MenuSwap
									mode={menuMode}
									depth={menuDepth}
									as="ul"
									panelClassName="flex flex-col space-y-1"
									renderPanel={(m) =>
										m === "settings"
											? renderDesktopSettingsNav()
											: desktopMainNav
									}
								/>
							</nav>

							{/* Profile - Bottom of Sidebar */}
							<div className="flex-shrink-0 px-2 pb-1">
								{!sidebarCollapsed ? (
									<div>
										<button
											type="button"
											onClick={() => setLinksOpen(true)}
											className="mb-1 flex w-full items-center gap-x-3 rounded-md px-2 py-1.5 text-left transition-all duration-200 hover:bg-secondary-50 dark:hover:bg-secondary-700"
										>
											<Link2 className="h-5 w-5 shrink-0 text-secondary-500 dark:text-white" />
											<span className="text-sm leading-6 font-semibold truncate text-secondary-700 dark:text-secondary-200">
												Links
											</span>
										</button>
										<div className="flex items-center justify-between">
											<Link
												to="/settings/profile"
												className={`flex-1 min-w-0 rounded-md px-2 py-1.5 transition-all duration-200 ${
													isActive("/settings/profile")
														? "bg-primary-50 dark:bg-primary-600"
														: "hover:bg-secondary-50 dark:hover:bg-secondary-700"
												}`}
											>
												<div className="flex items-center gap-x-3">
													{isRenderableAvatarSrc(user?.avatar_url) ? (
														<img
															src={user.avatar_url}
															alt={user.username}
															className="h-5 w-5 shrink-0 rounded-full object-cover"
														/>
													) : (
														<UserCircle
															className={`h-5 w-5 shrink-0 ${
																isActive("/settings/profile")
																	? "text-primary-700 dark:text-white"
																	: "text-secondary-500 dark:text-white"
															}`}
														/>
													)}
													<div className="flex flex-col min-w-0">
														<span
															className={`text-sm leading-6 font-semibold truncate ${
																isActive("/settings/profile")
																	? "text-primary-700 dark:text-white"
																	: "text-secondary-700 dark:text-secondary-200"
															}`}
														>
															{user?.first_name || user?.username}
														</span>
													</div>
												</div>
											</Link>
											<button
												type="button"
												onClick={handleLogout}
												className="ml-2 p-2 text-secondary-400 hover:text-secondary-600 dark:hover:text-secondary-300 hover:bg-secondary-100 dark:hover:bg-secondary-700 rounded-md transition-colors"
												title="Sign out"
											>
												<LogOut className="h-4 w-4" />
											</button>
										</div>
										{stats && (
											<div className="px-2">
												<div className="flex items-center gap-x-1 text-[11px] text-secondary-400 dark:text-white/50">
													<Clock className="h-3 w-3 flex-shrink-0" />
													<span className="truncate">
														Updated:{" "}
														{formatRelativeTimeShort(stats.lastUpdated)}
													</span>
													<button
														type="button"
														onClick={() => refreshAll()}
														disabled={isRefreshing}
														className="p-1 hover:bg-secondary-100 dark:hover:bg-secondary-700 rounded flex-shrink-0 disabled:opacity-50"
														title="Refresh all data"
													>
														<RefreshCw
															className={`h-3 w-3 ${isRefreshing ? "animate-spin" : ""}`}
														/>
													</button>
												</div>
											</div>
										)}
									</div>
								) : (
									<div className="space-y-1">
										<Tooltip content="Links" side="right" variant="label">
											<button
												type="button"
												onClick={() => setLinksOpen(true)}
												aria-label="Links"
												className="flex items-center justify-center w-full p-2 rounded-md transition-colors text-secondary-700 dark:text-secondary-200 hover:bg-secondary-50 dark:hover:bg-secondary-700"
											>
												<Link2 className="h-5 w-5" />
											</button>
										</Tooltip>
										<Link
											to="/settings/profile"
											className={`flex items-center justify-center p-2 rounded-md transition-colors ${
												isActive("/settings/profile")
													? "bg-primary-50 dark:bg-primary-600 text-primary-700 dark:text-white"
													: "text-secondary-700 dark:text-secondary-200 hover:bg-secondary-50 dark:hover:bg-secondary-700"
											}`}
											title={`My Profile (${user?.username})`}
										>
											{isRenderableAvatarSrc(user?.avatar_url) ? (
												<img
													src={user.avatar_url}
													alt={user.username}
													className="h-5 w-5 rounded-full object-cover"
												/>
											) : (
												<UserCircle className="h-5 w-5" />
											)}
										</Link>
										<button
											type="button"
											onClick={handleLogout}
											className="flex items-center justify-center w-full p-2 text-secondary-400 hover:text-secondary-600 hover:bg-secondary-100 dark:hover:bg-secondary-700 rounded-md transition-colors"
											title="Sign out"
										>
											<LogOut className="h-4 w-4" />
										</button>
										{/* Updated info for collapsed sidebar */}
										{stats && (
											<div className="flex flex-col items-center py-1 border-t border-secondary-200 dark:border-secondary-700">
												<button
													type="button"
													onClick={() => refreshAll()}
													disabled={isRefreshing}
													className="p-1 hover:bg-secondary-100 dark:hover:bg-secondary-700 rounded disabled:opacity-50"
													title={`Refresh all data - Updated: ${formatRelativeTimeShort(stats.lastUpdated)}`}
												>
													<RefreshCw
														className={`h-3 w-3 ${isRefreshing ? "animate-spin" : ""}`}
													/>
												</button>
											</div>
										)}
									</div>
								)}
							</div>
						</div>
					</div>

					{/* Main content — tracks the effective sidebar state (including hover
				    expansion) so the page reflows instead of being overlapped by the sidebar. */}
					<div
						className={`flex flex-col min-h-screen transition-all duration-300 relative z-10 ${
							sidebarCollapsed ? "lg:pl-16" : "lg:pl-[13.5rem]"
						}`}
					>
						<div
							ref={headerRef}
							className={`app-topbar fixed top-0 z-[90] border-b border-secondary-200 dark:border-white/10 bg-white shadow-sm transition-all duration-300 ${
								sidebarCollapsed
									? "lg:left-16 lg:right-0"
									: "lg:left-[13.5rem] lg:right-0"
							} left-0 right-0`}
							style={{
								backgroundColor: "var(--topbar-bg, white)",
								backdropFilter: "var(--topbar-blur, none)",
								WebkitBackdropFilter: "var(--topbar-blur, none)",
							}}
						>
							<div className="flex min-h-14 flex-wrap items-center gap-x-2 px-4 sm:gap-x-3 sm:px-6 lg:px-8">
								<button
									type="button"
									className="-ml-1 flex min-h-[44px] min-w-[44px] items-center justify-center text-secondary-700 dark:text-white lg:hidden"
									onClick={() => setSidebarOpen(true)}
									aria-label="Open menu"
								>
									<Menu className="h-6 w-6" />
								</button>
								{pageHasHeading ? (
									<p
										aria-hidden="true"
										className="min-w-0 flex-1 truncate text-base font-semibold text-secondary-900 dark:text-white md:flex-none lg:hidden"
									>
										{pageTitle}
									</p>
								) : (
									<h1 className="min-w-0 flex-1 truncate text-base font-semibold text-secondary-900 dark:text-white md:flex-none lg:sr-only">
										{pageTitle}
									</h1>
								)}
								<div
									ref={setHeaderToolbarEl}
									className="order-last flex w-full min-w-0 items-center pb-2 empty:hidden md:order-none md:w-auto md:flex-1 md:pb-0"
								/>
								<div className="ml-auto flex h-14 flex-shrink-0 items-center gap-2">
									<div
										ref={setHeaderActionsEl}
										className="flex items-center empty:hidden"
									/>
								</div>
							</div>
						</div>

						<main
							ref={mainRef}
							className="app-main flex-1 pt-[var(--app-main-pt)] pb-[var(--app-main-pb)] bg-secondary-50 dark:bg-transparent"
						>
							<div className="px-4 sm:px-6 lg:px-8">
								<div ref={setSubheaderEl} className="flow-root">
									<div ref={setHeaderStatsEl} className="mb-4 empty:hidden" />
									<div
										ref={setHeaderTabsEl}
										className="mb-4 flex min-w-0 items-center empty:hidden"
									/>
								</div>
								{content}
							</div>
						</main>
					</div>

					{/* Release Notes Modal */}
					<ReleaseNotesModal
						isOpen={showReleaseNotes}
						onAccept={() => setShowReleaseNotes(false)}
					/>

					<LinksModal
						isOpen={linksOpen}
						onClose={closeLinks}
						onDonate={openDonate}
					/>
					<SearchModal isOpen={searchOpen} onClose={closeSearch} />

					{/* Donate Modal */}
					<DonateModal
						isOpen={showDonateModal}
						onClose={() => setShowDonateModal(false)}
					/>
				</div>
			</PageHeaderContext.Provider>
		</SidebarContext.Provider>
	);
};

export default Layout;

import {
	BadgeCheck,
	BellRing,
	Bot,
	Boxes,
	CalendarDays,
	CalendarPlus,
	Container,
	CreditCard,
	Crown,
	Download,
	Eye,
	FileBarChart,
	LayoutDashboard,
	LifeBuoy,
	MailCheck,
	Network,
	Package,
	PackageSearch,
	PencilRuler,
	RotateCcw,
	ScrollText,
	Send,
	Server,
	Settings,
	ShieldCheck,
	Terminal,
	UserCheck,
	UserCog,
	Users,
	Wrench,
} from "lucide-react";

export const RISK_LEVELS = {
	LOW: "low",
	MEDIUM: "medium",
	MEDIUM_HIGH: "medium-high",
	HIGH: "high",
};

export const PERMISSION_GROUPS = [
	{
		id: "monitoring",
		name: "Monitoring & Visibility",
		description:
			"Read-only access to dashboards, hosts, packages, reports, and logs, and the Support page",
		riskLevel: RISK_LEVELS.LOW,
		icon: Eye,
		permissions: [
			{
				key: "can_view_dashboard",
				label: "View Dashboard",
				description: "View dashboard statistics and overview panels",
				icon: LayoutDashboard,
			},
			{
				key: "can_view_hosts",
				label: "View Hosts",
				description: "View host list, details, and connection status",
				icon: Server,
			},
			{
				key: "can_view_packages",
				label: "View Packages",
				description: "View package inventory across all hosts",
				icon: Package,
			},
			{
				key: "can_view_reports",
				label: "View Reports",
				description: "View compliance scans and alert reports",
				icon: FileBarChart,
			},
			{
				key: "can_view_calendar",
				label: "View Calendar",
				description:
					"Open the calendar. Each type of event still needs its own view permission",
				icon: CalendarDays,
			},
			{
				key: "can_view_notification_logs",
				label: "View Notification Logs",
				description: "View notification delivery history and status",
				icon: MailCheck,
			},
			{
				key: "can_use_support",
				label: "Use Support",
				description: "Open the Support page and raise support requests",
				icon: LifeBuoy,
				defaultOn: true,
			},
		],
	},
	{
		id: "infrastructure",
		name: "Host & Infrastructure",
		description:
			"Create, modify, and delete hosts, packages, and containers, and copy calendar events to outside calendar apps",
		riskLevel: RISK_LEVELS.MEDIUM,
		icon: PencilRuler,
		permissions: [
			{
				key: "can_manage_hosts",
				label: "Manage Hosts",
				description:
					"Create, edit, delete hosts, host groups, repositories, and integrations",
				icon: Boxes,
			},
			{
				key: "can_manage_packages",
				label: "Manage Packages",
				description: "Manage package inventory and metadata",
				icon: PackageSearch,
			},
			{
				key: "can_manage_docker",
				label: "Manage Docker",
				description: "Delete Docker containers, images, volumes, and networks",
				icon: Container,
			},
			{
				key: "can_subscribe_calendar",
				label: "Subscribe to Calendar",
				description:
					"Create calendar subscriptions that copy events to an outside calendar app. Needs View Calendar",
				icon: CalendarPlus,
			},
		],
	},
	{
		id: "operations",
		name: "Operations",
		description:
			"Day-to-day NOC tasks: patching, compliance, alerts, automation, remote access",
		riskLevel: RISK_LEVELS.MEDIUM_HIGH,
		icon: Wrench,
		permissions: [
			{
				key: "can_manage_patching",
				label: "Manage Patching",
				description:
					"Trigger patches, approve runs, set automatic patching in host policies",
				icon: Wrench,
			},
			{
				key: "can_manage_policies",
				label: "Manage Policies",
				description:
					"Create, edit, reorder and assign host policies, and set per-host overrides",
				icon: ScrollText,
			},
			{
				key: "can_manage_approval_rules",
				label: "Manage Approval Rules",
				description:
					"Turn off four-eyes approval (a second approver) on hosts that have it",
				icon: UserCheck,
			},
			{
				key: "can_reboot_hosts",
				label: "Reboot Hosts",
				description:
					"Reboot hosts on demand and choose to reboot after patching",
				icon: RotateCcw,
			},
			{
				key: "can_manage_compliance",
				label: "Manage Compliance",
				description:
					"Trigger compliance scans, remediate findings, install scanners",
				icon: ShieldCheck,
			},
			{
				key: "can_manage_alerts",
				label: "Manage Alerts",
				description: "Alert actions, assign, delete, and bulk operations",
				icon: BellRing,
			},
			{
				key: "can_manage_automation",
				label: "Manage Automation",
				description: "Trigger and manage automation jobs",
				icon: Bot,
			},
			{
				key: "can_use_remote_access",
				label: "Remote Access",
				description: "SSH terminal access to managed hosts",
				icon: Terminal,
			},
		],
	},
	{
		id: "administration",
		name: "Administration",
		description:
			"Organisation-level control: users, settings, licence, billing, notifications, fleet, data export",
		riskLevel: RISK_LEVELS.HIGH,
		icon: Crown,
		permissions: [
			{
				key: "can_view_users",
				label: "View Users",
				description: "View user list and account details",
				icon: Users,
			},
			{
				key: "can_manage_users",
				label: "Manage Users",
				description: "Create, edit, and delete user accounts",
				icon: UserCog,
			},
			{
				key: "can_manage_superusers",
				label: "Manage Superusers",
				description: "Manage superadmin accounts and elevated privileges",
				icon: Crown,
			},
			{
				key: "can_manage_settings",
				label: "Manage Settings",
				description:
					"System configuration, OIDC, AI, alert config, enrollment tokens",
				icon: Settings,
			},
			{
				key: "can_manage_notifications",
				label: "Manage Notifications",
				description: "Configure notification destinations and routing rules",
				icon: Send,
			},
			{
				key: "can_manage_license",
				label: "Manage licence",
				description: "Activate, upload, refresh and remove the licence",
				icon: BadgeCheck,
			},
			{
				key: "can_manage_billing",
				label: "Manage billing",
				description:
					"Open Settings > Billing. On PatchMon Cloud, also see the billing summary and payment details",
				icon: CreditCard,
			},
			{
				key: "can_view_fleet",
				label: "View Fleet",
				description:
					"Open the Fleet page: every client's name, address, status and counts",
				icon: Network,
			},
			{
				key: "can_manage_fleet",
				label: "Manage Fleet",
				description:
					"Add clients to the fleet, confirm the servers that join, and remove them",
				icon: Network,
			},
			{
				key: "can_export_data",
				label: "Export Data",
				description: "Download and export data and reports",
				icon: Download,
			},
		],
	},
];

const DEFAULT_ON_PERMISSIONS = Object.fromEntries(
	PERMISSION_GROUPS.flatMap((g) => g.permissions)
		.filter((p) => p.defaultOn)
		.map((p) => [p.key, true]),
);

export const withPermissionDefaults = (roleObj) => {
	const role = { ...roleObj };
	for (const key of Object.keys(DEFAULT_ON_PERMISSIONS)) role[key] ??= true;
	return role;
};

export const countPermissions = (roleObj, groups = PERMISSION_GROUPS) => {
	let enabled = 0;
	let total = 0;
	for (const group of groups) {
		for (const perm of group.permissions) {
			total++;
			if (roleObj[perm.key]) enabled++;
		}
	}
	return { enabled, total };
};

export const riskBorderColor = (level) =>
	({
		[RISK_LEVELS.LOW]: "border-l-green-500",
		[RISK_LEVELS.MEDIUM]: "border-l-blue-500",
		[RISK_LEVELS.MEDIUM_HIGH]: "border-l-yellow-500",
		[RISK_LEVELS.HIGH]: "border-l-red-500",
	})[level] || "border-l-gray-500";

export const riskBadgeClasses = (level) =>
	({
		[RISK_LEVELS.LOW]:
			"bg-green-100 text-green-700 dark:bg-green-900/30 dark:text-green-400",
		[RISK_LEVELS.MEDIUM]:
			"bg-blue-100 text-blue-700 dark:bg-blue-900/30 dark:text-blue-400",
		[RISK_LEVELS.MEDIUM_HIGH]:
			"bg-yellow-100 text-yellow-700 dark:bg-yellow-900/30 dark:text-yellow-400",
		[RISK_LEVELS.HIGH]:
			"bg-red-100 text-red-700 dark:bg-red-900/30 dark:text-red-400",
	})[level] || "bg-gray-100 text-gray-700";

export const riskGroupBg = (level) =>
	({
		[RISK_LEVELS.LOW]: "bg-green-50/60 dark:bg-green-900/10",
		[RISK_LEVELS.MEDIUM]: "bg-blue-50/60 dark:bg-blue-900/10",
		[RISK_LEVELS.MEDIUM_HIGH]: "bg-yellow-50/60 dark:bg-yellow-900/10",
		[RISK_LEVELS.HIGH]: "bg-red-50/60 dark:bg-red-900/10",
	})[level] || "bg-gray-50";

export const riskLabel = (level) =>
	({
		[RISK_LEVELS.LOW]: "Low Risk",
		[RISK_LEVELS.MEDIUM]: "Medium",
		[RISK_LEVELS.MEDIUM_HIGH]: "Medium-High",
		[RISK_LEVELS.HIGH]: "High Risk",
	})[level] || "Unknown";

const buildPreset = (predicate) => {
	const data = {};
	for (const g of PERMISSION_GROUPS) {
		for (const p of g.permissions) {
			data[p.key] = predicate(g, p);
		}
	}
	return data;
};

export const ROLE_PRESETS = {
	readonly: buildPreset((g) => g.id === "monitoring"),
	operator: buildPreset(
		(g, p) =>
			g.id !== "administration" && p.key !== "can_manage_approval_rules",
	),
	admin: buildPreset(() => true),
	clear: buildPreset(() => false),
};

export const NEW_ROLE_PERMISSIONS = {
	...ROLE_PRESETS.clear,
	...DEFAULT_ON_PERMISSIONS,
};

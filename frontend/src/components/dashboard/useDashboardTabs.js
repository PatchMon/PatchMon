import {
	AlertTriangle,
	CalendarDays,
	LayoutDashboard,
	Lock,
	Shield,
	ShieldAlert,
	Wrench,
} from "lucide-react";
import { useAuth } from "../../contexts/AuthContext";
import { useSettings } from "../../contexts/SettingsContext";

export const DASHBOARD_PERMISSIONS = [
	"can_view_dashboard",
	"can_view_hosts",
	"can_view_reports",
];

export const CALENDAR_TAB_ID = "calendar";

const CALENDAR_TAB = {
	id: CALENDAR_TAB_ID,
	label: "Calendar",
	icon: CalendarDays,
	iconOnly: true,
};

export const canSeeCalendar = ({
	canViewHosts,
	canViewReports,
	canViewDashboard,
}) => canViewHosts() || canViewReports() || canViewDashboard();

export const useDashboardTabs = () => {
	const auth = useAuth();
	const { canViewDashboard, canViewHosts, canViewReports, hasModule } = auth;
	const { settings, error } = useSettings();
	const ready = settings !== undefined || Boolean(error);
	const alertsEnabled = settings?.alerts_enabled !== false;

	const tabs = [
		{
			id: "overview",
			label: "Overview",
			icon: LayoutDashboard,
			visible: canViewDashboard(),
		},
		{
			id: "patching",
			label: "Patching",
			icon: Wrench,
			visible: canViewHosts(),
		},
		{
			id: "compliance",
			label: "Compliance",
			icon: Shield,
			visible: canViewReports(),
		},
		{
			id: "vulnerabilities",
			label: "Vulnerabilities",
			icon: hasModule("pmvas") ? ShieldAlert : Lock,
			visible: canViewHosts(),
		},
		{
			id: "alerts",
			label: "Alerts",
			icon: AlertTriangle,
			visible: canViewReports() && alertsEnabled,
		},
	]
		.filter((tab) => tab.visible)
		.map(({ visible: _visible, ...tab }) => tab);

	const showCalendar = canSeeCalendar(auth);
	const stripTabs = showCalendar ? [...tabs, CALENDAR_TAB] : tabs;

	return { tabs, stripTabs, showCalendar, ready };
};

export const resolveDashboardTab = (tabs, requested) =>
	tabs.some((tab) => tab.id === requested)
		? requested
		: (tabs[0]?.id ?? "overview");

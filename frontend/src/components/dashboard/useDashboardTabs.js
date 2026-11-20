import {
	AlertTriangle,
	LayoutDashboard,
	Lock,
	Shield,
	ShieldAlert,
	Wrench,
} from "lucide-react";
import { useAuth } from "../../contexts/AuthContext";
import { useSettings } from "../../contexts/SettingsContext";

const DEFAULT_DASHBOARD_TAB = "overview";

export const useDashboardTabs = () => {
	const { canViewHosts, canViewReports, hasModule } = useAuth();
	const { settings, error } = useSettings();
	const ready = settings !== undefined || Boolean(error);
	const alertsEnabled = settings?.alerts_enabled !== false;

	const tabs = [
		{ id: "overview", label: "Overview", icon: LayoutDashboard, visible: true },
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

	return { tabs, ready };
};

export const resolveDashboardTab = (tabs, requested) =>
	tabs.some((tab) => tab.id === requested) ? requested : DEFAULT_DASHBOARD_TAB;

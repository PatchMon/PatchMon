import { useQuery } from "@tanstack/react-query";
import { AlertTriangle } from "lucide-react";
import { Link } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { alertsAPI, settingsAPI } from "../../utils/api";

const HostDownOffNotice = () => {
	const { canManageSettings, canViewReports } = useAuth();
	const mayOpen = canManageSettings() && canViewReports();
	const { data: settings } = useQuery({
		queryKey: ["settings", "public"],
		queryFn: () => settingsAPI.getPublic().then((res) => res.data),
		staleTime: 5 * 60 * 1000,
	});
	const { data: type } = useQuery({
		queryKey: ["alert-config", "host_down", "enabled"],
		queryFn: () => alertsAPI.getHostDownEnabled().then((res) => res.data),
		staleTime: 5 * 60 * 1000,
	});
	const alertsOff = settings?.alerts_enabled === false;
	if (!alertsOff && type?.enabled !== false) return null;
	return (
		<div
			role="status"
			className="md:col-span-2 flex items-start gap-2 rounded-lg border border-warning-300 dark:border-warning-600 bg-warning-50 dark:bg-warning-900/20 p-3 text-sm text-warning-800 dark:text-warning-200"
		>
			<AlertTriangle
				className="h-4 w-4 mt-0.5 flex-shrink-0"
				aria-hidden="true"
			/>
			<p>
				Host agent down alerts are off for the whole server
				{alertsOff ? ", because alerts are turned off" : ""}. No host raises
				them, whatever its policy says.{" "}
				{mayOpen && (
					<Link
						to="/reporting?tab=alert-settings"
						className="font-medium underline"
					>
						Open Alert Lifecycle
					</Link>
				)}
			</p>
		</div>
	);
};

export default HostDownOffNotice;

import {
	AlertTriangle,
	ShieldAlert,
	ShieldCheck,
	ShieldOff,
} from "lucide-react";
import StatTileGrid from "./StatTileGrid";

const HostComplianceStatusBar = ({ data, onTabChange }) => {
	const summary = data?.summary || {};
	const compliant = summary.hosts_compliant ?? 0;
	const warning = summary.hosts_warning ?? 0;
	const critical = summary.hosts_critical ?? 0;
	const unscanned = summary.unscanned ?? 0;

	const boxes = [
		{
			label: "Compliant",
			value: compliant,
			Icon: ShieldCheck,
			icon_class: "text-green-600",
			to: "/compliance",
		},
		{
			label: "Warning",
			value: warning,
			Icon: AlertTriangle,
			icon_class: "text-yellow-600",
			to: "/compliance",
		},
		{
			label: "Critical",
			value: critical,
			Icon: ShieldAlert,
			icon_class: "text-red-600",
			to: "/compliance",
		},
		{
			label: "Never scanned",
			short: "Unscanned",
			value: unscanned,
			Icon: ShieldOff,
			icon_class: "text-secondary-600 dark:text-white",
			to: "/compliance",
		},
	];

	return (
		<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
			<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-4 flex-shrink-0">
				Host Compliance Status
			</h3>
			<StatTileGrid
				boxes={boxes.map((box) =>
					onTabChange
						? { ...box, onClick: () => onTabChange("hosts") }
						: { ...box, state: { complianceTab: "hosts" } },
				)}
				tileClassName="hover:bg-secondary-50 dark:hover:bg-secondary-700/50 transition-colors"
			/>
		</div>
	);
};

export default HostComplianceStatusBar;

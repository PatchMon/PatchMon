import { AlertTriangle, CheckCircle, Info, XCircle } from "lucide-react";
import CountUp from "../glass/CountUp";
import PageStats from "../layout/PageStats";
import StatPill from "../ui/StatPill";

const AlertStats = ({
	stats = {},
	loading,
	failed = false,
	selectedFilter,
	onSelect,
}) => (
	<PageStats count={5}>
		{[
			{
				label: "Informational",
				short: "Info",
				icon: Info,
				color: "text-blue-600",
				value: stats.informational || 0,
				filter: "informational",
			},
			{
				label: "Warning",
				icon: AlertTriangle,
				color: "text-yellow-600",
				value: stats.warning || 0,
				filter: "warning",
			},
			{
				label: "Error",
				icon: XCircle,
				color: "text-orange-600",
				value: stats.error || 0,
				filter: "error",
			},
			{
				label: "Critical",
				icon: AlertTriangle,
				color: "text-red-600",
				value: stats.critical || 0,
				filter: "critical",
			},
			{
				label: "Total Active",
				short: "Total",
				icon: CheckCircle,
				color: "text-secondary-600",
				value:
					(stats.informational || 0) +
					(stats.warning || 0) +
					(stats.error || 0) +
					(stats.critical || 0),
				filter: "all",
			},
		].map((card) => {
			const selected = selectedFilter === card.filter;
			return (
				<StatPill
					key={card.label}
					icon={card.icon}
					iconClass={card.color}
					label={card.label}
					short={card.short}
					value={
						loading ? "..." : <CountUp value={failed ? "-" : card.value} />
					}
					aria-pressed={selected}
					className={selected ? "ring-2 ring-primary-500" : ""}
					onClick={() => onSelect(card.filter)}
				/>
			);
		})}
	</PageStats>
);

export default AlertStats;

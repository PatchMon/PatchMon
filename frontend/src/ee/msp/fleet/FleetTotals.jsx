import {
	BellRing,
	CalendarClock,
	Package,
	Server,
	Shield,
	WifiOff,
} from "lucide-react";
import CountUp from "../../../components/glass/CountUp";
import StatPill, {
	statPillGridClass,
	statTone,
} from "../../../components/ui/StatPill";
import { ACTIVE_HOSTS_TEXT } from "./fleetText";

const FleetTotals = ({ totals }) => {
	const pills = [
		{
			icon: BellRing,
			label: "Need attention",
			short: "Attention",
			value: totals.needs_attention,
			suffix: `of ${totals.clients}`,
			...statTone(totals.needs_attention > 0),
		},
		{ icon: Server, label: "Hosts", value: totals.hosts },
		{
			icon: CalendarClock,
			label: "Hosts, 30 days",
			short: "30 days",
			value: totals.hosts_active_30d,
		},
		{
			icon: Package,
			label: "Outdated hosts",
			short: "Outdated",
			value: totals.outdated,
			...statTone(totals.outdated > 0),
		},
		{
			icon: Shield,
			label: "Hosts needing security updates",
			short: "Security",
			value: totals.security,
			...statTone(totals.security > 0, "danger"),
		},
		{
			icon: WifiOff,
			label: "Not answering",
			short: "No answer",
			value: totals.not_answering,
			...statTone(totals.not_answering > 0, "danger"),
		},
	];

	return (
		<div className="flex flex-col gap-2">
			<div className={statPillGridClass(pills.length)}>
				{pills.map(({ value, ...pill }) => (
					<StatPill
						key={pill.label}
						{...pill}
						value={<CountUp value={value} />}
					/>
				))}
			</div>
			<p className="text-xs text-secondary-600 dark:text-secondary-300">
				Host totals cover confirmed clients. Licences use the number for the
				last 30 days. {ACTIVE_HOSTS_TEXT}
			</p>
		</div>
	);
};

export default FleetTotals;

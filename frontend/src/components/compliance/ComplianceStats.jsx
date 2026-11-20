import {
	AlertTriangle,
	Server,
	ShieldAlert,
	ShieldCheck,
	ShieldOff,
} from "lucide-react";
import CountUp from "../glass/CountUp";
import PageStats from "../layout/PageStats";
import StatPill from "../ui/StatPill";

const ComplianceStats = ({ summary, neverScannedActive, onNeverScanned }) => (
	<PageStats count={5}>
		<StatPill
			icon={Server}
			iconClass="text-primary-600"
			label="Total hosts"
			short="Hosts"
			value={
				<CountUp
					value={(summary?.total_hosts ?? 0) + (summary?.unscanned ?? 0) || 0}
				/>
			}
		/>
		<StatPill
			icon={ShieldCheck}
			iconClass="text-green-600"
			label="Compliant"
			value={<CountUp value={summary?.hosts_compliant ?? 0} />}
		/>
		<StatPill
			icon={AlertTriangle}
			iconClass="text-yellow-600"
			label="Warning"
			value={<CountUp value={summary?.hosts_warning ?? 0} />}
		/>
		<StatPill
			icon={ShieldAlert}
			iconClass="text-red-600"
			label="Critical"
			value={<CountUp value={summary?.hosts_critical ?? 0} />}
		/>
		<StatPill
			icon={ShieldOff}
			iconClass="text-secondary-600"
			label="Never scanned"
			short="Unscanned"
			value={<CountUp value={summary?.unscanned ?? 0} />}
			suffix={neverScannedActive ? "Filtered" : undefined}
			aria-pressed={neverScannedActive}
			className={
				neverScannedActive
					? "ring-2 ring-primary-500 dark:ring-primary-400 bg-primary-50 dark:bg-primary-900/20"
					: ""
			}
			onClick={onNeverScanned}
		/>
	</PageStats>
);

export default ComplianceStats;

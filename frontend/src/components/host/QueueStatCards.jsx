import { AlertCircle, Clock, Clock3, Server } from "lucide-react";
import StatPill, { statPillGridClass } from "../ui/StatPill";

const QueueStatCards = ({ stats, failed = false }) => (
	<div className="mb-6">
		<p className="text-xs text-secondary-500 dark:text-secondary-400 mb-2">
			Jobs in the server's queue for this host.
		</p>
		<div className={statPillGridClass(4)}>
			<StatPill
				icon={Server}
				iconClass="text-blue-600"
				label="Waiting"
				value={failed ? "-" : (stats?.waiting ?? 0)}
			/>
			<StatPill
				icon={Clock3}
				iconClass="text-warning-600"
				label="Active"
				value={failed ? "-" : (stats?.active ?? 0)}
			/>
			<StatPill
				icon={Clock}
				iconClass="text-primary-600"
				label="Delayed"
				value={failed ? "-" : (stats?.delayed ?? 0)}
			/>
			<StatPill
				icon={AlertCircle}
				iconClass="text-danger-600"
				label="Failed"
				value={failed ? "-" : (stats?.failed ?? 0)}
			/>
		</div>
	</div>
);

export default QueueStatCards;

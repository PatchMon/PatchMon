import { AlertCircle, Clock, Clock3, Server } from "lucide-react";
import StatPill, { statPillGridClass } from "../ui/StatPill";

const QueueStatCards = ({ stats }) => (
	<div className={`mb-6 ${statPillGridClass(4)}`}>
		<StatPill
			icon={Server}
			iconClass="text-blue-600"
			label="Waiting"
			value={stats?.waiting ?? 0}
		/>
		<StatPill
			icon={Clock3}
			iconClass="text-warning-600"
			label="Active"
			value={stats?.active ?? 0}
		/>
		<StatPill
			icon={Clock}
			iconClass="text-primary-600"
			label="Delayed"
			value={stats?.delayed ?? 0}
		/>
		<StatPill
			icon={AlertCircle}
			iconClass="text-danger-600"
			label="Failed"
			value={stats?.failed ?? 0}
		/>
	</div>
);

export default QueueStatCards;

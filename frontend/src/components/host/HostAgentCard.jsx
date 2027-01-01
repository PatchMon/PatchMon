import { AlertTriangle, RefreshCw } from "lucide-react";
import InlineMultiGroupEdit from "../InlineMultiGroupEdit";
import CutText, { ONE_LINE } from "../ui/CutText";
import Toggle from "../ui/Toggle";
import { AgentVersionIndicators, ConfigVersionValue } from "./HostIdentity";
import OverviewCard, { Field } from "./OverviewCard";

const HostAgentCard = ({
	host,
	hostGroups,
	canManage,
	connected,
	globalAutoUpdate,
	onGroupsChange,
	onToggleAutoUpdate,
	togglingAutoUpdate,
	onForceUpdate,
	forcingUpdate,
	message,
}) => {
	const groupIds =
		host.host_group_memberships?.map((m) => m.host_groups.id) || [];
	return (
		<OverviewCard
			title="Agent information"
			bodyClassName="grid grid-cols-2 content-start gap-x-4 gap-y-3 lg:gap-y-2"
		>
			<Field label="Host Groups">
				<InlineMultiGroupEdit
					key={`${host.id}-${groupIds.join(",")}`}
					value={groupIds}
					onSave={onGroupsChange}
					options={hostGroups}
					placeholder="Select groups..."
					disabled={!canManage}
					oneLine
					className="w-full"
				/>
			</Field>
			{host.machine_id && (
				<Field label="Machine ID">
					<CutText
						text={host.machine_id}
						className={`font-mono text-xs ${ONE_LINE}`}
					/>
				</Field>
			)}
			<Field label="Agent Version">
				<span className="flex items-center gap-1.5">
					{host.agent_version || "Unknown"}
					<AgentVersionIndicators host={host} />
				</span>
			</Field>
			<Field label="Config Version">
				<ConfigVersionValue host={host} />
			</Field>
			<Field label="Agent Auto-update">
				<span className="flex items-center gap-2">
					<Toggle
						size="sm"
						checked={Boolean(host.auto_update)}
						onChange={onToggleAutoUpdate}
						disabled={!canManage}
						loading={togglingAutoUpdate}
						ariaLabel="Agent auto-update"
					/>
					{!globalAutoUpdate && host.auto_update && (
						<span
							className="text-amber-500 dark:text-amber-400"
							title="Global auto-updates disabled in Settings > Agent Updates"
						>
							<AlertTriangle className="h-4 w-4" />
						</span>
					)}
				</span>
			</Field>
			{canManage && (
				<Field label="Force Agent Update">
					<button
						type="button"
						onClick={onForceUpdate}
						disabled={forcingUpdate || !connected}
						title={
							connected ? "Force agent to update now" : "Agent is not connected"
						}
						className="btn-outline gap-1.5 px-3 text-xs md:py-1 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
					>
						<RefreshCw
							className={`h-3 w-3 ${forcingUpdate ? "animate-spin" : ""}`}
						/>
						{forcingUpdate
							? "Updating..."
							: connected
								? "Update Now"
								: "Offline"}
					</button>
				</Field>
			)}
			{message.text && (
				<p
					role="status"
					className="col-span-2 text-xs text-secondary-600 dark:text-white"
				>
					{message.text}
					{message.jobId && (
						<span className="ml-1 font-mono text-secondary-500">
							(Job #{message.jobId})
						</span>
					)}
				</p>
			)}
		</OverviewCard>
	);
};

export default HostAgentCard;

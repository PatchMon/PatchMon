import { ExternalLink } from "lucide-react";
import { useAuthOptional } from "../../contexts/AuthContext";
import { useHypervisorPlatform } from "../../hooks/useHypervisorPlatform";
import {
	entryInfo,
	groupByOutcome,
	HIDDEN_HOST,
} from "../../utils/hypervisorText";

const fixTarget = (entry) => {
	const hostId = entry.fix?.host_id;
	if (!hostId) return null;
	const isNode = hostId !== entry.host_id;
	return {
		to: `/hosts/${encodeURIComponent(hostId)}${isNode ? "?tab=guests" : ""}`,
		label: isNode
			? `Open ${entry.params?.node || "the hypervisor"}`
			: `Open ${entry.host_name || "the host"}`,
	};
};

export const NotReadyReason = ({ entry }) => {
	const canViewHosts = useAuthOptional()?.canViewHosts?.() === true;
	const platform = useHypervisorPlatform(entry.fix?.host_id);
	const { text, fix, line } = entryInfo(entry, platform);
	const target = canViewHosts ? fixTarget(entry) : null;
	return (
		<div className="text-sm text-secondary-700 dark:text-secondary-200 [overflow-wrap:anywhere]">
			<p>{text}</p>
			{fix && (
				<p className="mt-0.5">
					<span className="font-medium">What to do: </span>
					{fix}
				</p>
			)}
			{line && (
				<code className="mt-1 block w-fit rounded bg-secondary-100 dark:bg-secondary-900/60 px-2 py-1 font-mono text-xs text-secondary-900 dark:text-white">
					{line}
				</code>
			)}
			{entry.waits && (
				<p className="mt-0.5 text-xs text-secondary-600 dark:text-secondary-300">
					This can clear by itself.
				</p>
			)}
			{target && (
				<a
					href={target.to}
					target="_blank"
					rel="noopener noreferrer"
					className="mt-1 flex w-fit items-center gap-1 min-h-[44px] md:min-h-0 font-medium text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 hover:underline"
				>
					{target.label}
					<ExternalLink className="h-3.5 w-3.5 flex-shrink-0" />
					<span className="sr-only">(opens in a new tab)</span>
				</a>
			)}
		</div>
	);
};

const HostList = ({ hosts, renderChoice, newIds, label }) => (
	<ul
		aria-label={label}
		data-glass-table
		className="divide-y divide-secondary-200 dark:divide-secondary-600 rounded-md border border-secondary-200 dark:border-secondary-600"
	>
		{hosts.map((entry) => (
			<li key={entry.host_id} className="px-3 py-3 flex flex-col gap-1.5">
				<div className="flex flex-wrap items-center gap-2">
					<bdi className="text-sm font-semibold text-secondary-900 dark:text-white [overflow-wrap:anywhere]">
						{entry.host_name || HIDDEN_HOST}
					</bdi>
					{newIds?.has(entry.host_id) && (
						<span className="badge-warning w-fit">New in this list</span>
					)}
				</div>
				<NotReadyReason entry={entry} />
				{renderChoice?.(entry)}
			</li>
		))}
	</ul>
);

const NotReadyList = ({ hosts, renderChoice, newIds }) => (
	<div className="flex flex-col gap-4">
		{groupByOutcome(hosts).map((group) => (
			<div key={group.outcome} className="flex flex-col gap-1.5">
				<p
					aria-hidden="true"
					className="text-sm font-medium text-secondary-700 dark:text-secondary-200"
				>
					{group.title} ({group.hosts.length})
				</p>
				<HostList
					label={group.title}
					hosts={group.hosts}
					newIds={newIds}
					renderChoice={renderChoice}
				/>
			</div>
		))}
	</div>
);

export default NotReadyList;

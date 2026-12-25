import { ExternalLink } from "lucide-react";
import { useAuthOptional } from "../../contexts/AuthContext";
import {
	entryInfo,
	HIDDEN_HOST,
	PATCHED_WITHOUT,
} from "../../utils/hypervisorText";

const fixTarget = (entry) => {
	const hostId = entry.fix?.host_id;
	if (!hostId) return null;
	const isNode = hostId !== entry.host_id;
	return {
		to: `/hosts/${encodeURIComponent(hostId)}${isNode ? "?tab=guests" : ""}`,
		label: isNode
			? `Open ${entry.details?.node || "the hypervisor"}`
			: `Open ${entry.host_name || "the host"}`,
	};
};

export const NotReadyReason = ({ entry }) => {
	const canViewHosts = useAuthOptional()?.canViewHosts?.() === true;
	const { text, fix, line } = entryInfo(entry);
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

const NotReadyList = ({ hosts, renderChoice, newIds, label }) => (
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
					{entry.outcome === PATCHED_WITHOUT && (
						<span className="badge-warning w-fit">
							Patched without a snapshot
						</span>
					)}
				</div>
				<NotReadyReason entry={entry} />
				{renderChoice?.(entry)}
			</li>
		))}
	</ul>
);

export default NotReadyList;

import { useQueries, useQuery } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react";
import { hostFilterOptionsQuery } from "../../queries/pageQueries";
import { openSnapshotsQuery } from "../../utils/hypervisorApi";
import { failedUnknown, isUnknown } from "../../utils/loadErrors";

const checkFailed = (query) =>
	query.isError && query.error?.response?.status !== 403;

const OpenSnapshotsWarning = ({ hostIds }) => {
	const optionsQuery = useQuery(hostFilterOptionsQuery);
	const selected = new Set(hostIds);
	const nodes = (optionsQuery.data?.hypervisors ?? []).filter((h) =>
		selected.has(h.node_host_id),
	);
	const answers = useQueries({
		queries: nodes.map((h) => openSnapshotsQuery(h.node_host_id)),
	});
	const open = answers.flatMap((a) => a.data ?? []);
	const failed = nodes.filter((_n, i) => checkFailed(answers[i]));
	const unchecked = [
		...(failedUnknown(optionsQuery) ? [optionsQuery] : []),
		...answers.filter(checkFailed),
	];
	const checking =
		(isUnknown(optionsQuery) && !optionsQuery.isError) ||
		answers.some((a) => a.isFetching);
	return (
		<>
			{(open.length > 0 || unchecked.length > 0) && (
				<div
					role="alert"
					className="my-3 space-y-1 rounded-md border border-warning-300 dark:border-warning-600 bg-warning-50 dark:bg-warning-900/20 p-3 text-sm text-warning-800 dark:text-warning-200 [overflow-wrap:anywhere]"
				>
					<ul className="max-h-40 overflow-y-auto space-y-1">
						{failed.map((n) => (
							<li key={n.node_host_id}>
								PatchMon could not check whether it has snapshots on{" "}
								{n.node_name || "this node"}. They would stay there.
							</li>
						))}
						{failedUnknown(optionsQuery) && (
							<li>
								PatchMon could not check whether it has snapshots on{" "}
								{hostIds.length === 1 ? "this host" : "these hosts"}. They would
								stay there.
							</li>
						)}
						{open.map((s) => (
							<li key={s.id}>
								PatchMon has a snapshot of {s.host_name || "a deleted host"} on{" "}
								{nodes.length > 1 && s.node_name ? s.node_name : "this node"}.
								It stays there and has to be deleted by hand.
							</li>
						))}
					</ul>
					{unchecked.length > 0 && (
						<button
							type="button"
							onClick={() => {
								for (const q of unchecked) q.refetch();
							}}
							className="min-h-[44px] md:min-h-0 font-medium underline"
						>
							Try again
						</button>
					)}
				</div>
			)}
			{checking && (
				<p
					role="status"
					className="my-3 flex items-center gap-2 text-sm text-secondary-600 dark:text-secondary-300"
				>
					<RefreshCw className="h-4 w-4 animate-spin" />
					Checking whether PatchMon has snapshots there
				</p>
			)}
		</>
	);
};

export default OpenSnapshotsWarning;

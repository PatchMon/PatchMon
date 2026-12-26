import { useQueries, useQuery } from "@tanstack/react-query";
import { hostFilterOptionsQuery } from "../../queries/pageQueries";
import { openSnapshotsQuery } from "../../utils/hypervisorApi";

const OpenSnapshotsWarning = ({ hostIds }) => {
	const { data: options } = useQuery(hostFilterOptionsQuery);
	const selected = new Set(hostIds);
	const nodes = (options?.hypervisors ?? []).filter((h) =>
		selected.has(h.node_host_id),
	);
	const answers = useQueries({
		queries: nodes.map((h) => openSnapshotsQuery(h.node_host_id)),
	});
	const open = answers.flatMap((a) => a.data ?? []);
	const failed = nodes.filter((_n, i) => answers[i].isError);
	if (open.length === 0 && failed.length === 0) return null;
	return (
		<ul
			role="alert"
			className="my-3 max-h-40 overflow-y-auto space-y-1 rounded-md border border-warning-300 dark:border-warning-600 bg-warning-50 dark:bg-warning-900/20 p-3 text-sm text-warning-800 dark:text-warning-200 [overflow-wrap:anywhere]"
		>
			{open.map((s) => (
				<li key={s.id}>
					PatchMon has a snapshot of {s.host_name || "a deleted host"} on{" "}
					{nodes.length > 1 && s.node_name ? s.node_name : "this node"}. It
					stays there and has to be deleted by hand.
				</li>
			))}
			{failed.map((n) => (
				<li key={n.node_host_id}>
					PatchMon could not check whether it has snapshots on{" "}
					{n.node_name || "this node"}. They would stay there.
				</li>
			))}
		</ul>
	);
};

export default OpenSnapshotsWarning;

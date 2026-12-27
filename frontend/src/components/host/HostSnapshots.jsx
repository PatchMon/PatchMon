import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { hypervisorAPI, hypervisorKeys } from "../../utils/hypervisorApi";
import { nodeIsGone } from "../../utils/hypervisorText";
import { failedUnknown } from "../../utils/loadErrors";
import LoadError from "../LoadError";
import { SnapshotDetails, useDeleteSnapshot } from "../patching/RunSteps";

const SHOWN = new Set(["creating", "present", "deleting"]);

const HostSnapshots = ({ hostId, ofDeletedHosts = false }) => {
	const { canManagePatching } = useAuth();
	const { ask, pending } = useDeleteSnapshot();
	const query = useQuery({
		queryKey: hypervisorKeys.snapshots(hostId),
		queryFn: () => hypervisorAPI.listSnapshots(hostId),
		staleTime: 30 * 1000,
		refetchInterval: ({ state }) =>
			state.data?.some(
				(s) => s.state !== "present" && SHOWN.has(s.state) && !nodeIsGone(s),
			)
				? 5000
				: false,
	});
	const loadError = (
		<LoadError
			query={query}
			what={
				ofDeletedHosts
					? "the snapshots of deleted hosts"
					: "this host's snapshots"
			}
			compact
		/>
	);
	if (failedUnknown(query)) return loadError;
	const current = (query.data ?? []).filter(
		(s) => SHOWN.has(s.state) && (s.host_id === null) === ofDeletedHosts,
	);
	if (current.length === 0) return null;
	return (
		<div className="mt-2 pt-4 border-t border-secondary-200 dark:border-secondary-600 flex flex-col gap-4">
			<h4 className="text-sm font-medium text-secondary-900 dark:text-white">
				{ofDeletedHosts
					? "Snapshots of hosts that were deleted from PatchMon"
					: "PatchMon snapshot of this host"}
			</h4>
			{loadError}
			{current.map((snapshot) => (
				<div key={snapshot.id} className="flex flex-col gap-3">
					{ofDeletedHosts && snapshot.host_name && (
						<bdi className="text-sm font-semibold text-secondary-900 dark:text-white [overflow-wrap:anywhere]">
							{snapshot.host_name}
						</bdi>
					)}
					<SnapshotDetails
						snapshot={snapshot}
						canManage={canManagePatching()}
						onDelete={ask}
						deleting={pending}
						outdated={query.isError}
					/>
					{snapshot.patch_run_id && (
						<Link
							to={`/patching/runs/${encodeURIComponent(snapshot.patch_run_id)}`}
							className="inline-flex w-fit items-center min-h-[44px] md:min-h-0 text-sm font-medium text-primary-600 dark:text-primary-400 hover:underline"
						>
							See the patch run
						</Link>
					)}
				</div>
			))}
		</div>
	);
};

export default HostSnapshots;

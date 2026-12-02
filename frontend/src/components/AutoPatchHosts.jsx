import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useToast } from "../contexts/ToastContext";
import { patchingAPI } from "../utils/patchingApi";

const STATE_LABELS = {
	included: "Patched automatically",
	not_allowed: "Not allowed",
	excluded: "Excluded from this policy",
	unsupported: "Windows is not supported",
	not_effective: "Another policy applies",
};

/** Which hosts of a policy may be patched without an operator. */
export default function AutoPatchHosts({ policy }) {
	const queryClient = useQueryClient();
	const toast = useToast();
	const queryKey = ["patching-policy", policy.id, "auto-patch-hosts"];
	const {
		data: hosts = [],
		isPending,
		isError,
	} = useQuery({
		queryKey,
		queryFn: () => patchingAPI.getAutoPatchHosts(policy.id),
	});
	const mutation = useMutation({
		mutationFn: ({ id, enabled }) => patchingAPI.setHostAutoPatch(id, enabled),
		// The permission belongs to the host, so other policies show it too.
		onSettled: () =>
			queryClient.invalidateQueries({ queryKey: ["patching-policy"] }),
		onError: (err) => toast.error(err.response?.data?.error || err.message),
	});

	return (
		<fieldset className="space-y-2 pt-2 border-t border-secondary-200 dark:border-secondary-600">
			<legend className="text-sm font-medium text-secondary-700 dark:text-secondary-300">
				Automated patching
			</legend>
			<p className="text-sm text-secondary-500 dark:text-secondary-400">
				{policy.auto_patch_enabled
					? "Only the hosts ticked here are patched on schedule."
					: "Off for this policy. Nothing is patched on schedule."}{" "}
				A tick belongs to the host and stays when its policy changes.
			</p>
			{isPending ? (
				<p className="text-sm text-secondary-500">Loading hosts...</p>
			) : isError ? (
				<p className="text-sm text-danger-600 dark:text-danger-400">
					Could not load the hosts of this policy.
				</p>
			) : hosts.length === 0 ? (
				<p className="text-sm text-secondary-500">No hosts.</p>
			) : (
				<ul className="space-y-1">
					{hosts.map((host) => (
						<li key={host.id}>
							<label className="inline-flex items-center gap-2 text-sm text-secondary-700 dark:text-secondary-300">
								<input
									type="checkbox"
									checked={host.allowed}
									disabled={
										mutation.isPending ||
										(host.state === "unsupported" && !host.allowed)
									}
									onChange={(e) =>
										mutation.mutate({ id: host.id, enabled: e.target.checked })
									}
								/>
								{host.friendly_name || host.hostname || host.id}
								<span className="text-xs text-secondary-500 dark:text-secondary-400">
									{policy.auto_patch_enabled || host.state !== "included"
										? STATE_LABELS[host.state] || host.state
										: "Allowed"}
								</span>
							</label>
						</li>
					))}
				</ul>
			)}
		</fieldset>
	);
}

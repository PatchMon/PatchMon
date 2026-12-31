import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Clock, Send } from "lucide-react";
import { useToast } from "../../contexts/ToastContext";
import { effectivePolicyQueryKey } from "../../utils/hostPolicy";
import { pendingConfigAPI } from "../../utils/pendingConfig";
import { formatMinutes } from "../../utils/policySettings";

const ScanIntervalNotice = ({ hostId, state, minutes, canManageHosts }) => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const send = useMutation({
		mutationFn: () => pendingConfigAPI.applyHost(hostId),
		onSuccess: (data) => toast.success(data?.message || "Sent to the agent"),
		onError: (error) =>
			toast.error(
				error.response?.data?.error || "Could not send the scan interval",
			),
		onSettled: () =>
			queryClient.invalidateQueries({
				queryKey: effectivePolicyQueryKey(hostId),
			}),
	});
	if (!state || state.state === "sent") return null;
	const wanted = formatMinutes(minutes ?? 1440);
	const waiting = state.state === "waiting";
	return (
		<div className="rounded-lg border p-3 flex gap-2 border-secondary-200 dark:border-secondary-600 bg-secondary-50 dark:bg-secondary-700 text-secondary-800 dark:text-secondary-100">
			<Clock className="h-4 w-4 mt-0.5 flex-shrink-0" aria-hidden="true" />
			<div className="min-w-0 text-sm">
				<p className="font-medium">
					{waiting
						? "The agent does not have the policy's scan interval yet"
						: "The agent may use another scan interval than the policy's"}
				</p>
				<p className="mt-1 text-xs">
					{waiting
						? `It is told ${wanted} within the hour, or after it next connects.${
								state.agent_minutes
									? ` Until then it scans every ${formatMinutes(state.agent_minutes)}.`
									: ""
							}`
						: `The policy says ${wanted}, but PatchMon has no record of telling this agent. It keeps the interval in its own config.yml until the policy's interval changes, or until you send it.`}
				</p>
				{canManageHosts && (
					<>
						<button
							type="button"
							onClick={() => send.mutate()}
							disabled={send.isPending}
							className="btn-outline mt-2 flex items-center gap-1.5 px-3 min-h-[44px] md:min-h-0 text-xs disabled:opacity-50 disabled:cursor-not-allowed"
						>
							<Send className="h-3.5 w-3.5" aria-hidden="true" />
							{send.isPending ? "Sending" : "Send now"}
						</button>
						<p className="mt-1 text-xs">
							The agent's next scan then comes one interval later. This also
							applies other pending changes of this host.
						</p>
					</>
				)}
			</div>
		</div>
	);
};

export default ScanIntervalNotice;

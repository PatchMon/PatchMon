import { useMutation, useQueryClient } from "@tanstack/react-query";
import Toggle from "../../../components/ui/Toggle";
import { useToast } from "../../../contexts/ToastContext";
import FleetNotice from "./FleetNotice";
import { fleetMembershipQuery, membershipAPI } from "./fleetApi";
import { clientTotalsProblem, joinErrorText } from "./fleetText";

const ShareClientTotals = ({ membership }) => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const { client_totals: totals, home } = membership;
	const { queryKey } = fleetMembershipQuery;
	const save = useMutation({
		mutationFn: membershipAPI.shareClientTotals,
		onMutate: () => queryClient.cancelQueries({ queryKey }),
		onSuccess: (next) => queryClient.setQueryData(queryKey, next),
		onError: (failure) => {
			toast.error(joinErrorText(failure, "Could not change what is shared."));
			queryClient.invalidateQueries({ queryKey });
		},
	});
	if (!totals || (!totals.enabled && totals.clients === 0)) return null;

	return (
		<div className="flex flex-col gap-3 border-t border-secondary-200 pt-3 dark:border-secondary-600">
			<Toggle
				checked={save.isPending ? save.variables : totals.enabled}
				loading={save.isPending}
				onChange={save.mutate}
				label="Share totals per client"
				description={
					<span className="[overflow-wrap:anywhere]">
						Sends {home.host} the names of your clients and how many hosts and
						updates each has. No host names.
					</span>
				}
			/>
			{totals.problem && (
				<FleetNotice>{clientTotalsProblem(totals)}</FleetNotice>
			)}
		</div>
	);
};

export default ShareClientTotals;

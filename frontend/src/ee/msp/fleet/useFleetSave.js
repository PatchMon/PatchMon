import { useMutation, useQueryClient } from "@tanstack/react-query";
import { fleetClientsQuery } from "./fleetApi";

export const useFleetSave = (save, options) => {
	const queryClient = useQueryClient();
	return useMutation({
		mutationFn: save,
		gcTime: 0,
		...options,
		onSettled: () => {
			queryClient.invalidateQueries({ queryKey: fleetClientsQuery.queryKey });
		},
	});
};

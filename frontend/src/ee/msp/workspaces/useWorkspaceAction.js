import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useToast } from "../../../contexts/ToastContext";
import { workspacesQuery } from "./workspacesApi";

// Returns nothing on purpose: an answer can hold a first password, and the mutation cache keeps what is returned.
export const useWorkspaceAction = ({ run, done, onDone }) => {
	const queryClient = useQueryClient();
	const toast = useToast();
	return useMutation({
		mutationFn: async (input) => {
			const answer = await run(input);
			if (done) toast.success(done);
			onDone?.(answer);
		},
		onSettled: () =>
			queryClient.invalidateQueries({ queryKey: workspacesQuery.queryKey }),
	});
};

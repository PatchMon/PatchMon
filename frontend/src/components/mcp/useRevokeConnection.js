import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useConfirm } from "../../contexts/ConfirmContext";
import { useToast } from "../../contexts/ToastContext";
import { apiErrorMessage } from "../../utils/mcpApi";

export const useRevokeConnection = ({ queryKey, revoke, whose }) => {
	const queryClient = useQueryClient();
	const confirm = useConfirm();
	const toast = useToast();

	const mutation = useMutation({
		mutationFn: (connection) => revoke(connection.id),
		onMutate: async (connection) => {
			await queryClient.cancelQueries({ queryKey });
			const previous = queryClient.getQueryData(queryKey);
			queryClient.setQueryData(queryKey, (old) =>
				Array.isArray(old) ? old.filter((c) => c.id !== connection.id) : old,
			);
			return { previous };
		},
		onError: (err, _connection, context) => {
			queryClient.setQueryData(queryKey, context?.previous);
			toast.error(apiErrorMessage(err, "Failed to revoke the connection"));
		},
		onSuccess: (_data, connection) => {
			toast.success(
				`Revoked access for ${connection.client_name || connection.client_id}`,
			);
		},
		onSettled: () => queryClient.invalidateQueries({ queryKey }),
	});

	return async (connection) => {
		const name = connection.client_name || connection.client_id;
		const ok = await confirm({
			title: "Revoke application access",
			subtitle: null,
			message: `${name} will no longer be able to use PatchMon ${whose}. Connecting it again needs a new approval.`,
			confirmLabel: "Revoke access",
		});
		if (ok) mutation.mutate(connection);
	};
};

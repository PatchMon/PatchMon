import { useMutation, useQueryClient } from "@tanstack/react-query";
import Toggle from "../../../components/ui/Toggle";
import { useToast } from "../../../contexts/ToastContext";
import { mspAPI, mspClientUsersQuery } from "../mspApi";
import { MAY_ACT_LABEL } from "./MayActField";
import { mspErrorText } from "./useMspSave";

const MayActSwitch = ({ user, clientId }) => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const { queryKey } = mspClientUsersQuery;
	const save = useMutation({
		mutationFn: (mayAct) =>
			mspAPI.setClientUser(user.id, {
				client_id: clientId,
				role: user.clientRole,
				may_act: mayAct,
			}),
		onMutate: () => queryClient.cancelQueries({ queryKey }),
		onSuccess: (_data, mayAct) => {
			queryClient.setQueryData(queryKey, (entries) =>
				entries?.map((entry) =>
					entry.user_id === user.id ? { ...entry, may_act: mayAct } : entry,
				),
			);
			toast.success(`${user.username} saved`);
		},
		onError: (error) =>
			toast.error(mspErrorText(error, "Could not save the user")),
		onSettled: () => queryClient.invalidateQueries({ queryKey: ["users"] }),
	});

	return (
		<div className="flex items-center gap-2">
			<span
				aria-hidden="true"
				className="text-xs text-secondary-600 dark:text-secondary-300"
			>
				{MAY_ACT_LABEL}
			</span>
			<Toggle
				size="sm"
				checked={save.isPending ? save.variables : user.mayAct}
				loading={save.isPending}
				onChange={save.mutate}
				ariaLabel={`${MAY_ACT_LABEL}: ${user.username}`}
			/>
		</div>
	);
};

export default MayActSwitch;

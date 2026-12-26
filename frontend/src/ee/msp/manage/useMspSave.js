import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useToast } from "../../../contexts/ToastContext";

export const mspErrorText = (error, fallback) =>
	error?.response?.data?.error || fallback;

export const useMspSave = ({ save, done, onSaved }) => {
	const queryClient = useQueryClient();
	const toast = useToast();
	return useMutation({
		mutationFn: save,
		onSuccess: () => {
			toast.success(done);
			onSaved?.();
		},
		onSettled: () => {
			queryClient.invalidateQueries({ queryKey: ["msp"] });
			queryClient.invalidateQueries({ queryKey: ["users"] });
		},
	});
};

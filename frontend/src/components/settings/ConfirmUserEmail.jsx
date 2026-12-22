import { useMutation, useQueryClient } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react";
import { useConfirm } from "../../contexts/ConfirmContext";
import { useToast } from "../../contexts/ToastContext";
import { adminUsersAPI } from "../../utils/api";

const EFFECT =
	"This only lets them join for support tickets with an emailed code, normally without waiting for your company's main contact. It does not show them billing, and does not change how they sign in.";

const ConfirmUserEmail = ({ user, onStale }) => {
	const confirm = useConfirm();
	const toast = useToast();
	const queryClient = useQueryClient();
	const { username, email } = user;
	const save = useMutation({
		mutationFn: () => adminUsersAPI.confirmEmail(user.id, email),
		onSettled: () => queryClient.invalidateQueries({ queryKey: ["users"] }),
		onSuccess: () => {
			toast.success(`Email confirmed for "${username}"`);
		},
		onError: (error) => {
			if (error.response?.status === 409) {
				toast.error(
					`"${username}" was changed in the meantime, so nothing was confirmed. Open the user again to see the current email.`,
				);
				onStale();
				return;
			}
			toast.error(
				error.response?.status === 401
					? "PatchMon could not confirm your session. Try again."
					: error.response?.data?.error || "The email could not be confirmed",
			);
		},
	});
	const ask = async () => {
		const agreed = await confirm({
			title: "Confirm this email",
			subtitle: null,
			message: `Does ${email} belong to "${username}"? ${EFFECT}`,
			warning:
				"Confirm it only if you know that this person reads this mailbox.",
			confirmLabel: "Confirm this email",
		});
		if (agreed) save.mutate();
	};
	if (save.isSuccess) return null;
	return (
		<div className="border-t border-secondary-200 pt-4 dark:border-secondary-600">
			<p className="text-sm font-medium text-secondary-700 dark:text-secondary-200">
				Email for support tickets
			</p>
			<p className="mt-1 break-words text-sm text-secondary-500 dark:text-secondary-400">
				PatchMon has no record of who set {email}. You can confirm that it
				belongs to this user. {EFFECT}
			</p>
			<button
				type="button"
				onClick={ask}
				disabled={save.isPending}
				className="btn-outline mt-3 inline-flex min-h-[44px] items-center gap-2 md:min-h-0"
			>
				{save.isPending && (
					<RefreshCw className="h-4 w-4 animate-spin" aria-hidden="true" />
				)}
				Confirm this email
			</button>
		</div>
	);
};

export default ConfirmUserEmail;

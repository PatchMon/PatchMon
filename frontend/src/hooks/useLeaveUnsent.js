import { useConfirm } from "../contexts/ConfirmContext";
import { unsentDrafts } from "../utils/ticketDrafts";

export const LEAVE_LABELS = {
	title: "Leave without sending?",
	confirmLabel: "Leave without sending",
};

// For ways out that end the page's memory: signing out, or going to the portal in this tab.
export const useLeaveUnsent = () => {
	const confirm = useConfirm();
	return async () => {
		const unsent = unsentDrafts();
		if (unsent.length === 0) return true;
		const sending = unsent.some(({ draft }) => draft.sending);
		return confirm({
			...LEAVE_LABELS,
			...(sending && { title: "Leave now?", confirmLabel: "Leave" }),
			subtitle: null,
			message: sending
				? "A ticket or reply is still being sent. If you leave now, it may not arrive."
				: "You have written a ticket or reply that PatchMon has not confirmed as sent. Its text will be lost.",
			cancelLabel: "Stay",
		});
	};
};

import { useQuery } from "@tanstack/react-query";
import { Copy, X } from "lucide-react";
import { useSyncExternalStore } from "react";
import { useToast } from "../../contexts/ToastContext";
import { fetchProfile } from "../../utils/api";
import { copyText } from "../../utils/clipboard";
import { ACCOUNT_LINK_QUERY_KEY } from "../../utils/license";
import { storedUserId } from "../../utils/storedUser";
import { safeFileName } from "../../utils/supportTickets";
import {
	draftVersion,
	dropDraft,
	subscribeDrafts,
	unsentDrafts,
} from "../../utils/ticketDrafts";
import { mustLookFirst } from "../../utils/ticketSends";

const howItEnded = ({ attempt, failure }) => {
	if (mustLookFirst(attempt) === "idempotency_conflict") {
		return "An earlier version was already sent. The changes made since then have not been sent.";
	}
	if (attempt?.unknown === true) {
		return "It may have been sent already. Look in the portal before you send it again.";
	}
	return failure ? "It was not sent." : "It has not been sent.";
};

const plainText = ({ subject, description, body }) =>
	[subject, description, body].filter((part) => part?.trim()).join("\n\n");

const Notice = ({ id, draft }) => {
	const toast = useToast();
	const { content, meta } = draft;
	const text = plainText(content);
	const title = meta.reference
		? `Your reply to ticket ${meta.reference}`
		: "Your ticket";
	const copy = async () => {
		if (await copyText(text)) toast.success("Text copied");
		else toast.error("The text could not be copied");
	};
	return (
		<section
			aria-label={title}
			className="flex flex-col gap-3 rounded-md border border-warning-200 bg-warning-50 p-4 text-sm text-warning-800 dark:border-warning-700 dark:bg-warning-900/30 dark:text-warning-200"
		>
			<div role="status">
				<p className="font-medium">{`PatchMon kept the text of ${title.replace("Your", "your")}`}</p>
				<p>{howItEnded(draft)} Copy the text to use it in the portal.</p>
			</div>
			{content.files.length > 0 && (
				<p className="break-words">
					Files:{" "}
					{content.files.map((file, index) => (
						// biome-ignore lint/suspicious/noArrayIndexKey: the same file can be attached twice
						<span key={`${index}-${file.name}`}>
							{index > 0 && ", "}
							<bdi>{safeFileName(file.name)}</bdi>
						</span>
					))}
				</p>
			)}
			<div className="flex flex-wrap gap-2">
				{text && (
					<button
						type="button"
						onClick={copy}
						className="btn-outline inline-flex min-h-[44px] items-center gap-2"
					>
						<Copy className="h-4 w-4" aria-hidden="true" />
						Copy text
					</button>
				)}
				<button
					type="button"
					onClick={() => dropDraft(id)}
					className="btn-outline inline-flex min-h-[44px] items-center gap-2"
				>
					<X className="h-4 w-4" aria-hidden="true" />
					Dismiss
				</button>
			</div>
		</section>
	);
};

// Text the form can no longer hold. It is shown only to the person who wrote it, checked in three places, and never sent from here.
const UnsentNotice = ({ userId, isReachable }) => {
	useSyncExternalStore(subscribeDrafts, draftVersion);
	const left = unsentDrafts().filter(
		({ id, draft }) =>
			!draft.sending &&
			Boolean(userId) &&
			draft.meta?.userId === userId &&
			!isReachable(id, draft),
	);
	const profile = useQuery({
		queryKey: [...ACCOUNT_LINK_QUERY_KEY, userId, "profile"],
		queryFn: fetchProfile,
		enabled: left.length > 0,
		staleTime: 0,
		gcTime: 0,
		retry: false,
	});
	const certain =
		profile.isSuccess &&
		profile.data?.id === userId &&
		storedUserId() === userId;
	if (left.length === 0 || !certain) return null;
	return left.map(({ id, draft }) => <Notice key={id} id={id} draft={draft} />);
};

export default UnsentNotice;

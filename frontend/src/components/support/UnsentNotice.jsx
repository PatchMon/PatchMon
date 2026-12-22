import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Copy, X } from "lucide-react";
import { useSyncExternalStore } from "react";
import { Link, useLocation } from "react-router-dom";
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
		return "It may have been sent already.";
	}
	return failure ? "It was not sent." : "It has not been sent.";
};

const plainText = ({ subject, description, body }) =>
	[subject, description, body].filter((part) => part?.trim()).join("\n\n");

// While the user is checked again everything stays mounted, so focus is kept, but nothing private is in the page.
const Notice = ({ id, draft, to, checking, isCertain, beforePortal }) => {
	const toast = useToast();
	const { search } = useLocation();
	const { content, meta, attempt } = draft;
	const text = plainText(content);
	const kind = meta.reference ? "reply" : "ticket";
	const what =
		meta.reference && !checking ? `reply to ticket ${meta.reference}` : kind;
	const guarded = (action) => (event) => {
		if (!checking && isCertain()) action(event);
		else event.preventDefault();
	};
	const copy = async () => {
		if (await copyText(text)) toast.success("Text copied");
		else toast.error("The text could not be copied");
	};
	const hint =
		attempt?.unknown === true
			? "Look in the portal before you send it again."
			: beforePortal
				? "Copy the text before you continue to the portal, so that you can paste it when you come back."
				: "Copy the text to use it in the portal.";
	const button =
		"btn-outline inline-flex min-h-[44px] items-center gap-2 aria-disabled:cursor-not-allowed aria-disabled:opacity-50";
	return (
		<section
			aria-label={`Your ${what}`}
			aria-busy={checking}
			className="flex flex-col gap-3 rounded-md border border-warning-200 bg-warning-50 p-4 text-sm text-warning-800 dark:border-warning-700 dark:bg-warning-900/30 dark:text-warning-200"
		>
			<div>
				<p className="font-medium">PatchMon kept the text of your {what}</p>
				<p role="status">
					{howItEnded(draft)} {!to && hint}
				</p>
			</div>
			{!to && content.files.length > 0 && (
				<p className="break-words">
					Files:{" "}
					{checking
						? content.files.length
						: content.files.map((file, index) => (
								// biome-ignore lint/suspicious/noArrayIndexKey: the same file can be attached twice
								<span key={`${index}-${file.name}`}>
									{index > 0 && ", "}
									<bdi>{safeFileName(file.name)}</bdi>
								</span>
							))}
				</p>
			)}
			<div className="flex flex-wrap gap-2">
				{to && (
					<Link
						to={checking ? { search } : to}
						onClick={guarded(() => {})}
						aria-disabled={checking}
						className={button}
					>
						{!meta.reference && "Open New ticket"}
						{meta.reference &&
							(checking ? "Open ticket" : `Open ticket ${meta.reference}`)}
					</Link>
				)}
				{!to && text && (
					<button
						type="button"
						onClick={guarded(copy)}
						aria-disabled={checking}
						className={button}
					>
						<Copy className="h-4 w-4" aria-hidden="true" />
						Copy text
					</button>
				)}
				{!to && (
					<button
						type="button"
						onClick={guarded(() => dropDraft(id))}
						aria-disabled={checking}
						className={button}
					>
						<X className="h-4 w-4" aria-hidden="true" />
						Dismiss
					</button>
				)}
			</div>
		</section>
	);
};

// Unsent text whose form is not open. It is shown only to the person who wrote it, checked in three places, and never sent from here.
const UnsentNotice = ({ userId, isOpen, hasForm, beforePortal }) => {
	useSyncExternalStore(subscribeDrafts, draftVersion);
	const left = unsentDrafts().filter(
		({ id, draft }) =>
			!draft.sending &&
			Boolean(userId) &&
			draft.meta?.userId === userId &&
			!isOpen(id),
	);
	const queryClient = useQueryClient();
	const queryKey = [...ACCOUNT_LINK_QUERY_KEY, userId, "profile"];
	const profile = useQuery({
		queryKey,
		queryFn: fetchProfile,
		enabled: left.length > 0,
		staleTime: 0,
		gcTime: 0,
		retry: false,
	});
	const isUser = ({ status, data }) =>
		status === "success" && data?.id === userId && storedUserId() === userId;
	const isCertain = () => {
		const now = queryClient.getQueryState(queryKey);
		return now?.fetchStatus === "idle" && isUser(now);
	};
	if (left.length === 0 || !isUser(profile)) return null;
	return left.map(({ id, draft }) => {
		const { reference } = draft.meta;
		const form = reference ? `?ticket=${reference}` : "?new=1";
		return (
			<Notice
				key={id}
				id={id}
				draft={draft}
				checking={profile.isFetching}
				isCertain={isCertain}
				beforePortal={beforePortal}
				to={hasForm(id, draft) ? { search: form } : null}
			/>
		);
	});
};

export default UnsentNotice;

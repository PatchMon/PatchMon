import { useEffect, useRef, useSyncExternalStore } from "react";
import {
	hasContent,
	readDraft,
	subscribeDrafts,
	writeDraft,
} from "../utils/ticketDrafts";
import {
	keyExpiresAt,
	mustLookFirst,
	sendDraft,
	watchDraft,
} from "../utils/ticketSends";
import { useDeadline } from "./useDeadline";

export const useDraft = (id) =>
	useSyncExternalStore(subscribeDrafts, () => readDraft(id));

export const useTicketSend = ({
	draftId,
	empty,
	meta,
	validate,
	onViewed,
	...sender
}) => {
	const draft = useDraft(draftId);
	const {
		content = empty,
		problems = {},
		sending = false,
		progress = null,
		failure,
		attempt,
		sendNow = false,
	} = draft;
	const waitMs = useDeadline(failure?.until ?? 0);
	useDeadline(keyExpiresAt(attempt));
	const lookFirst = sending ? null : mustLookFirst(attempt);

	const refresh = useRef(sender.refresh);
	refresh.current = sender.refresh;
	const expired = lookFirst === "key_expired";
	useEffect(() => {
		if (expired) refresh.current();
	}, [expired]);

	const viewed = useRef(onViewed);
	viewed.current = onViewed;
	useEffect(
		() => watchDraft(draftId, (data) => viewed.current?.(data)),
		[draftId],
	);

	const change = (part) =>
		writeDraft(draftId, {
			meta,
			content: { ...content, ...part },
			problems: Object.fromEntries(
				Object.entries(problems).filter(([name]) => !Object.hasOwn(part, name)),
			),
		});

	const submit = ({ asNew = false } = {}) => {
		if (sending || waitMs > 0 || (lookFirst && !asNew)) return;
		const found = validate(content);
		if (Object.keys(found).length > 0) {
			writeDraft(draftId, { problems: found });
			return;
		}
		sendDraft(draftId, { ...sender, content, asNew });
	};

	const submitNow = useRef(submit);
	submitNow.current = submit;
	useEffect(() => {
		if (!sendNow) return;
		writeDraft(draftId, { sendNow: false });
		submitNow.current();
	}, [sendNow, draftId]);

	return {
		content,
		change,
		problems,
		sending,
		progress,
		error: lookFirst
			? { response: { data: { code: lookFirst } } }
			: (failure?.error ?? null),
		lookFirst: Boolean(lookFirst),
		unsure: attempt?.unknown === true,
		waitMs,
		dirty: hasContent(content),
		submit,
	};
};

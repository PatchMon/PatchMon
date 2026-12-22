import { useEffect, useRef, useState } from "react";
import { errorCode, retryWaitMs } from "../utils/accountLink";
import {
	newIdempotencyKey,
	refusedFields,
	sameContent,
	toFormData,
} from "../utils/supportTickets";
import { dropDraft, readDraft, writeDraft } from "../utils/ticketDrafts";
import { useDeadline } from "./useDeadline";

export const useTicketSend = ({
	draftId,
	empty,
	validate,
	send,
	accepted,
	onSent,
}) => {
	const [content, setContent] = useState(
		() => readDraft(draftId).content ?? empty,
	);
	const [problems, setProblems] = useState({});
	const [sending, setSending] = useState(false);
	const [progress, setProgress] = useState(null);
	const [failure, setFailure] = useState(null);
	const waitMs = useDeadline(failure?.until ?? 0);
	const mounted = useRef(false);
	const busy = useRef(false);

	useEffect(() => {
		mounted.current = true;
		return () => {
			mounted.current = false;
		};
	}, []);

	const change = (part) => {
		const next = { ...content, ...part };
		setContent(next);
		writeDraft(draftId, { content: next });
		setProblems((old) =>
			Object.fromEntries(
				Object.entries(old).filter(([name]) => !Object.hasOwn(part, name)),
			),
		);
	};

	const submit = async () => {
		if (busy.current || waitMs > 0) return null;
		const found = validate(content);
		setProblems(found);
		if (Object.keys(found).length > 0) return found;

		busy.current = true;
		const { attempt } = readDraft(draftId);
		const key = sameContent(attempt?.content, content)
			? attempt.key
			: newIdempotencyKey();
		writeDraft(draftId, { content, attempt: { key, content } });
		setSending(true);
		setProgress(0);
		setFailure(null);
		try {
			const { data } = await send(toFormData(content), {
				idempotencyKey: key,
				onProgress: (part) => mounted.current && setProgress(part),
			});
			if (!accepted(data)) throw new Error("The answer is not complete");
			dropDraft(draftId);
			if (mounted.current) {
				setContent(empty);
				onSent(data);
			}
		} catch (error) {
			if (errorCode(error) === "idempotency_conflict") {
				writeDraft(draftId, { attempt: null });
			}
			if (mounted.current) {
				const wait = retryWaitMs(error);
				setFailure({ error, until: wait ? Date.now() + wait : 0 });
				setProblems(refusedFields(error));
			}
		} finally {
			busy.current = false;
			if (mounted.current) setSending(false);
		}
		return null;
	};

	const dirty = Object.entries(content).some(([, value]) =>
		Array.isArray(value) ? value.length > 0 : value.trim() !== "",
	);

	return {
		content,
		change,
		problems,
		sending,
		progress,
		error: failure?.error ?? null,
		waitMs,
		dirty,
		submit,
	};
};

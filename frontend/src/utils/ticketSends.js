import {
	errorCode,
	FALLBACK_CODES,
	isBrowserCode,
	isTransferBusy,
	retryWaitMs,
} from "./accountLink";
import {
	newIdempotencyKey,
	refusedFields,
	sameContent,
	toFormData,
} from "./supportTickets";
import {
	BROWSER_LOST,
	draftGeneration,
	dropDraft,
	readDraft,
	writeDraft,
} from "./ticketDrafts";

// The portal keeps a key for 24 hours. Stop earlier, so that a slow upload cannot outlast it.
const KEY_LIFE_MS = (24 * 60 - 10) * 60 * 1000;

const viewers = new Map();

export const watchDraft = (id, onSent) => {
	viewers.set(id, onSent);
	return () => {
		if (viewers.get(id) === onSent) viewers.delete(id);
	};
};

const localError = (code) => ({ response: { data: { code } } });

export const keyExpiresAt = (attempt) =>
	attempt?.unknown === true ? attempt.startedAt + KEY_LIFE_MS : 0;

const keyExpired = (attempt) =>
	attempt?.unknown === true && Date.now() >= keyExpiresAt(attempt);

// The same key can no longer settle these, so the user has to look before a new one is made.
export const mustLookFirst = (attempt) => {
	if (attempt?.conflict === true) return "idempotency_conflict";
	return keyExpired(attempt) ? "key_expired" : null;
};

const isKnownRefusal = (error) => {
	const status = error?.response?.status;
	const code = errorCode(error);
	if (code === "cover_unknown") return true;
	return status >= 400 && status < 500 && status !== 408;
};

const needsRecheck = (error) =>
	errorCode(error) === "support_not_included" ||
	[401, 404].includes(error?.response?.status) ||
	FALLBACK_CODES.includes(errorCode(error));

// Runs outside the page's components: it goes on when the user opens another view, and one draft never has two at once.
export const sendDraft = async (
	id,
	{
		content,
		asNew = false,
		userId,
		confirmOwner,
		userChanged,
		send,
		accepted,
		refresh,
		recheck,
		browserLost,
		onSent,
		onAway,
	},
) => {
	const { sending, attempt: previous } = readDraft(id);
	if (sending) return;

	const abort = new AbortController();
	const started = draftGeneration();
	const live = () => draftGeneration() === started;
	const browserStopped = () => abort.signal.reason === BROWSER_LOST;
	const stoppedError = () =>
		localError(browserStopped() ? "browser_unknown" : "session_expired");
	const fail = (error, change = {}) => {
		if (!live()) return;
		const wait = retryWaitMs(error);
		writeDraft(id, {
			...change,
			sending: false,
			progress: null,
			abort: null,
			failure: { error, until: wait ? Date.now() + wait : 0 },
			problems: refusedFields(error),
			gone: error?.response?.status === 404,
		});
		if (!viewers.has(id) && (!abort.signal.aborted || browserStopped()))
			onAway(readDraft(id).attempt?.unknown === true);
	};
	const look = async () => {
		try {
			await refresh();
		} catch {}
	};

	writeDraft(id, {
		content,
		sending: true,
		progress: 0,
		failure: null,
		problems: {},
		abort,
	});

	if (!asNew && mustLookFirst(previous)) {
		await look();
		fail(localError(mustLookFirst(previous)));
		return;
	}

	let same = false;
	try {
		same = await confirmOwner();
	} catch (error) {
		if (isBrowserCode(errorCode(error))) {
			fail(error);
			browserLost(errorCode(error));
			return;
		}
		fail(abort.signal.aborted ? stoppedError() : localError("owner_unchecked"));
		return;
	}
	if (!live()) return;
	if (abort.signal.aborted) {
		fail(stoppedError());
		return;
	}
	if (!same) {
		fail(localError("owner_changed"));
		return;
	}

	// A lost answer leaves its key in place even for changed text: with a new key both versions could exist.
	const reuse =
		!asNew &&
		Boolean(previous) &&
		(previous.unknown ||
			previous.busy ||
			sameContent(previous.content, content));
	const attempt = {
		key: reuse ? previous.key : newIdempotencyKey(),
		startedAt: reuse ? previous.startedAt : Date.now(),
		content,
	};
	const wasUnknown = reuse && previous.unknown === true;
	writeDraft(id, { attempt: { ...attempt, unknown: true } });

	try {
		const { data } = await send(toFormData(content), {
			idempotencyKey: attempt.key,
			expectedUser: userId,
			signal: abort.signal,
			onProgress: (part) => {
				if (live() && readDraft(id).abort === abort) {
					writeDraft(id, { progress: part });
				}
			},
		});
		if (!accepted(data)) throw new Error("The answer is not complete");
		if (!live()) return;
		const seenBy = viewers.get(id);
		dropDraft(id);
		onSent(data);
		seenBy?.(data);
	} catch (error) {
		if (!live()) return;
		if (errorCode(error) === "user_changed") {
			userChanged();
			return;
		}
		if (errorCode(error) === "idempotency_conflict") {
			await look();
			fail(error, { attempt: { ...attempt, unknown: true, conflict: true } });
			return;
		}
		fail(error, {
			attempt: {
				...attempt,
				unknown: wasUnknown || !isKnownRefusal(error),
				busy: error?.response?.status === 503 || isTransferBusy(error),
			},
		});
		if (isBrowserCode(errorCode(error))) browserLost(errorCode(error));
		else if (needsRecheck(error)) recheck();
	}
};

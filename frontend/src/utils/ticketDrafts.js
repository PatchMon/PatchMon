// In memory only, so unsent text survives a wrong click or an ended session but is never written to disk.
const drafts = new Map();
const listeners = new Set();
const NONE = Object.freeze({});
let generation = 0;

const warn = (event) => {
	event.preventDefault();
	event.returnValue = "";
};

const changed = () => {
	const sending = [...drafts.values()].some((draft) => draft.sending);
	window[sending ? "addEventListener" : "removeEventListener"](
		"beforeunload",
		warn,
	);
	for (const listener of [...listeners]) listener();
};

export const draftKey = (owner, target) => `${owner}|${target}`;

export const readDraft = (key) => drafts.get(key) ?? NONE;

export const writeDraft = (key, change) => {
	drafts.set(key, { ...readDraft(key), ...change });
	changed();
};

export const dropDraft = (key) => {
	drafts.delete(key);
	changed();
};

export const hasContent = (content) =>
	Object.values(content ?? {}).some((value) =>
		Array.isArray(value) ? value.length > 0 : value.trim() !== "",
	);

export const isUnsent = (draft) =>
	draft.sending === true || hasContent(draft.content);

export const unsentDrafts = () => [...drafts.values()].filter(isUnsent);

export const draftGeneration = () => generation;

export const subscribeDrafts = (listener) => {
	listeners.add(listener);
	return () => listeners.delete(listener);
};

// Stops what is being sent too: a retry inside the request could otherwise run in the next person's session.
export const clearTicketDrafts = () => {
	const running = [...drafts.values()].map((draft) => draft.abort);
	drafts.clear();
	generation += 1;
	for (const abort of running) abort?.abort();
	changed();
};

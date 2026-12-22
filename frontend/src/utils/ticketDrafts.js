// In memory only, so unsent text survives a wrong click or an ended session but is never written to disk.
const drafts = new Map();
const listeners = new Set();
const NONE = Object.freeze({});
export const BROWSER_LOST = "browser_lost";
let generation = 0;
let version = 0;

const warn = (event) => {
	event.preventDefault();
	event.returnValue = "";
};

const changed = () => {
	version += 1;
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

export const moveDraft = (from, to, change) => {
	if (!drafts.has(from) || isUnsent(readDraft(to))) return false;
	drafts.set(to, { ...readDraft(from), ...change });
	drafts.delete(from);
	changed();
	return true;
};

export const hasContent = (content) =>
	Object.values(content ?? {}).some((value) =>
		Array.isArray(value) ? value.length > 0 : value.trim() !== "",
	);

export const isUnsent = (draft) =>
	draft.sending === true || hasContent(draft.content);

export const unsentDrafts = () =>
	[...drafts]
		.map(([id, draft]) => ({ id, draft }))
		.filter(({ draft }) => isUnsent(draft));

export const draftVersion = () => version;

export const draftGeneration = () => generation;

export const subscribeDrafts = (listener) => {
	listeners.add(listener);
	return () => listeners.delete(listener);
};

export const cancelSendNow = () => {
	for (const [key, draft] of [...drafts]) {
		if (draft.sendNow) writeDraft(key, { sendNow: false });
	}
};

// The drafts stay for the person who wrote them.
export const stopSends = (reason) => {
	cancelSendNow();
	for (const { abort } of [...drafts.values()]) abort?.abort(reason);
};

export const clearTicketDrafts = () => {
	const running = [...drafts.values()];
	drafts.clear();
	generation += 1;
	for (const { abort } of running) abort?.abort();
	changed();
};

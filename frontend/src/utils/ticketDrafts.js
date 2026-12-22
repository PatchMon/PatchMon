// In memory only, so unsent text survives a wrong click or an ended session but is never written to disk.
const drafts = new Map();

export const draftKey = (owner, target) => `${owner}|${target}`;

export const readDraft = (key) => drafts.get(key) ?? {};

export const writeDraft = (key, change) =>
	drafts.set(key, { ...readDraft(key), ...change });

export const dropDraft = (key) => drafts.delete(key);

export const clearTicketDrafts = () => drafts.clear();

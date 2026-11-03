export const PRELOAD_RELOAD_KEY = "patchmon:preload-error-reload-at";
export const PRELOAD_RELOAD_WINDOW_MS = 10_000;

export const handlePreloadError = (
	event,
	{
		storage = window.sessionStorage,
		now = Date.now,
		reload = () => window.location.reload(),
	} = {},
) => {
	let last = 0;
	try {
		last = Number(storage.getItem(PRELOAD_RELOAD_KEY)) || 0;
	} catch {
		last = 0;
	}
	const current = now();
	if (current - last < PRELOAD_RELOAD_WINDOW_MS) return false;
	try {
		storage.setItem(PRELOAD_RELOAD_KEY, String(current));
	} catch {
		return false;
	}
	event.preventDefault();
	reload();
	return true;
};

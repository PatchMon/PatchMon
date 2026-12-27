export const loadErrorText = (error) => {
	const data = error?.response?.data;
	if (typeof data?.error === "string" && data.error) return data.error;
	const status = error?.response?.status;
	if (status === 503) return "The server is busy. Try again in a moment.";
	if (status) return `The server answered with an error (${status}).`;
	if (error?.isAxiosError || error?.code === "ERR_NETWORK")
		return "The server did not answer. Check your connection.";
	return error?.message || "Unknown error";
};

const BUSY_RETRIES = 2;
const LONGEST_WAIT_MS = 15 * 1000;

const isBusy = (error) => error?.response?.status === 503;

export const shouldRetryLoad = (failureCount, error) => {
	if (isBusy(error)) return failureCount < BUSY_RETRIES;
	return error?.response?.status !== 413 && failureCount < 1;
};

export const loadRetryDelay = (failureCount, error) => {
	const seconds = Number(error?.response?.headers?.["retry-after"]);
	if (!isBusy(error) || !(seconds > 0))
		return Math.min(1000 * 2 ** failureCount, 30000);
	return Math.min(seconds * 1000, LONGEST_WAIT_MS) + Math.random() * 1000;
};

export const failedToLoad = (...queries) =>
	queries.some((q) => q.isError && q.data === undefined);

export const loadState = (query) => {
	if (query.data !== undefined) return "ready";
	return query.isEnabled === false || query.error?.response?.status === 403
		? "forbidden"
		: "unknown";
};

export const isUnknown = (...queries) =>
	queries.some((q) => loadState(q) === "unknown");

export const failedUnknown = (...queries) =>
	queries.some((q) => q.isError && isUnknown(q));

export const nullWhenMissing = (error) => {
	if (error?.response?.status === 404) return null;
	throw error;
};

// The same shape as an axios error, for a request made with fetch.
export const fetchError = async (response) =>
	Object.assign(new Error(`HTTP ${response.status}`), {
		response: {
			status: response.status,
			headers: { "retry-after": response.headers?.get?.("Retry-After") },
			data: await response.json().catch(() => null),
		},
	});

export const largestEntries = (error) => {
	const data = error?.response?.data;
	return data?.code === "list_too_large" && Array.isArray(data.largest)
		? data.largest
		: [];
};

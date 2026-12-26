const TRIES = 10;
const LONGEST_MS = 10 * 1000;

// The server refuses before it does anything, so repeating is safe for writes too.
const waitMs = (status, data, tried) =>
	status === 429 && data?.code === "client_busy" && tried < TRIES
		? 1000 + Math.random() * Math.min(1000 * 2 ** tried, LONGEST_MS)
		: null;

const pause = (ms) => new Promise((done) => setTimeout(done, ms));

export const repeatWhenFree = async (error, repeat) => {
	const { config, response } = error;
	const tried = config?._clientBusyTries ?? 0;
	const ms = config ? waitMs(response?.status, response?.data, tried) : null;
	if (ms === null) return null;
	config._clientBusyTries = tried + 1;
	await pause(ms);
	return repeat(config);
};

export const fetchWhenFree = async (request) => {
	for (let tried = 0; ; tried++) {
		const response = await request();
		if (response.status !== 429) return response;
		const data = await response
			.clone()
			.json()
			.catch(() => null);
		const ms = waitMs(response.status, data, tried);
		if (ms === null) return response;
		await pause(ms);
	}
};

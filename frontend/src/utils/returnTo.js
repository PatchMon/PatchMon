const PREFIX = "/oauth/authorize?";

export const safeReturnTo = (value) => {
	if (typeof value !== "string" || !value.startsWith(PREFIX)) return null;
	if (value.includes("\\")) return null;
	for (let i = 0; i < value.length; i++) {
		const code = value.charCodeAt(i);
		if (code < 0x20 || code === 0x7f) return null;
	}
	return value;
};

export const leaveForReturnTo = (url) => {
	window.location.assign(url);
};

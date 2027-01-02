const PREFIX = "/oauth/authorize?";
const MAX_LENGTH = 4096;

export const safeReturnTo = (value) => {
	if (typeof value !== "string" || !value.startsWith(PREFIX)) return null;
	if (value.length > MAX_LENGTH) return null;
	if (value.includes("\\")) return null;
	for (let i = 0; i < value.length; i++) {
		const code = value.charCodeAt(i);
		if (code < 0x20 || code === 0x7f) return null;
	}
	return value;
};

export const leaveForReturnTo = (url, { replace = false } = {}) => {
	if (replace) window.location.replace(url);
	else window.location.assign(url);
};

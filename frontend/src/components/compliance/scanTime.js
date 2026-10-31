import { formatDistanceToNow, formatDistanceToNowStrict } from "date-fns";

const toDate = (value) => {
	const d = value instanceof Date ? value : new Date(value);
	return Number.isNaN(d.getTime()) ? null : d;
};

export const compactScanTime = (value) => {
	const d = toDate(value);
	if (!d) return [];
	const fmt = (opts) => new Intl.DateTimeFormat("en-GB", opts).format(d);
	const time = fmt({ hour: "2-digit", minute: "2-digit", hour12: false });
	return [
		`${fmt({ day: "numeric", month: "short", year: "numeric" })}, ${time}`,
		`${fmt({ day: "numeric", month: "short" })}, ${time}`,
		fmt({ day: "numeric", month: "short" }),
	];
};

export const relativeScanTime = (value) => {
	const d = toDate(value);
	if (!d) return [];
	return [
		formatDistanceToNow(d, { addSuffix: true }),
		formatDistanceToNowStrict(d, { addSuffix: true }),
		formatDistanceToNowStrict(d),
	];
};

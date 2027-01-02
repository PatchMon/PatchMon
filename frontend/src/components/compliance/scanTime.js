import { formatDistanceToNow, formatDistanceToNowStrict } from "date-fns";
import { getGlobalTimezone } from "../../utils/api";

const toDate = (value) => {
	const d = value instanceof Date ? value : new Date(value);
	return Number.isNaN(d.getTime()) ? null : d;
};

export const compactScanTime = (value) => {
	const d = toDate(value);
	if (!d) return [];
	const timeZone = getGlobalTimezone() || undefined;
	const fmt = (opts) => {
		try {
			return new Intl.DateTimeFormat("en-GB", { ...opts, timeZone }).format(d);
		} catch {
			return new Intl.DateTimeFormat("en-GB", opts).format(d);
		}
	};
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

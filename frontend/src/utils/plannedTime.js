import { formatDate, getGlobalTimezone } from "./api";

const SHORT = { dateStyle: "short", timeStyle: "short" };

const zoneLabel = (zone) => {
	if (["UTC", "Etc/UTC", "GMT", "Etc/GMT"].includes(zone)) return "UTC";
	if (!zone.includes("/") || zone.startsWith("Etc/")) return zone;
	return `${zone.split("/").at(-1).replaceAll("_", " ")} time`;
};

export const timeInBothZones = (value) => {
	const at = new Date(value);
	const zone = getGlobalTimezone();
	if (!zone || Number.isNaN(at.getTime())) return null;
	const text = (options, timeZone) =>
		new Intl.DateTimeFormat(undefined, { ...options, timeZone }).format(at);
	try {
		const theirs = text(SHORT, zone);
		const yours = text(SHORT);
		if (theirs === yours) return null;
		const sameDay =
			text({ dateStyle: "short" }, zone) === text({ dateStyle: "short" });
		return `${theirs} ${zoneLabel(zone)} (${sameDay ? text({ timeStyle: "short" }) : yours} your time)`;
	} catch {
		return null;
	}
};

export const zoneWhereItDiffers = (value) =>
	value && timeInBothZones(value) ? zoneLabel(getGlobalTimezone()) : undefined;

const CLOCK = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}/;

// Written as the server writes a time in the text of an alert: "31 March 2027, 15:04 London time".
// The server has put the clock time of zone in value. The browser's own data for that zone can differ, so it is not asked.
export const formatAlertTime = (value, zone) => {
	const clock = zone && String(value).match(CLOCK)?.[0];
	const at = new Date(clock ? `${clock}Z` : value);
	if (Number.isNaN(at.getTime())) return String(value);
	const part = Object.fromEntries(
		new Intl.DateTimeFormat("en-GB", {
			day: "numeric",
			month: "long",
			year: "numeric",
			hour: "2-digit",
			minute: "2-digit",
			hourCycle: "h23",
			timeZone: "UTC",
		})
			.formatToParts(at)
			.map(({ type, value }) => [type, value]),
	);
	return `${part.day} ${part.month} ${part.year}, ${part.hour}:${part.minute} ${clock ? zoneLabel(zone) : "UTC"}`;
};

export const formatPlannedTime = (value) =>
	timeInBothZones(value) ?? formatDate(value);

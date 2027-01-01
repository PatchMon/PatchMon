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

export const formatPlannedTime = (value) =>
	timeInBothZones(value) ?? formatDate(value);

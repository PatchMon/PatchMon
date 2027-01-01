import { getGlobalTimezone } from "./api";

const format = (date, options, timeZone) => {
	try {
		return new Intl.DateTimeFormat("en-US", { ...options, timeZone }).format(
			date,
		);
	} catch {
		return new Intl.DateTimeFormat("en-US", options).format(date);
	}
};

// The server sends a whole day as "2027-01-03" and a moment as a full timestamp.
const labelText = (label, missing, momentOptions) => {
	if (label === "Now") return label;
	if (!label || typeof label !== "string") return missing;
	const date = new Date(label);
	if (Number.isNaN(date.getTime())) return label;
	return label.includes("T")
		? format(date, momentOptions, getGlobalTimezone() || undefined)
		: format(date, { month: "short", day: "numeric" }, "UTC");
};

export const trendTitle = (label) =>
	labelText(label, "Unknown Date", {
		month: "short",
		day: "numeric",
		hour: "numeric",
		minute: "2-digit",
		hour12: true,
	});

export const trendTick = (label) =>
	labelText(label, "Unknown", { hour: "numeric", hour12: true });

const HEADING = /^\s{0,3}#{1,6}\s/;
const SKIP = /^\s*(\|.*\||[-*_]{3,}|<!--.*-->)\s*$/;
const ISO_DATE = /^\d{4}-\d{2}-\d{2}T/;

const stripInline = (line) =>
	line
		.replace(/<[^>]+>/g, "")
		.replace(/!\[[^\]]*\]\([^)]*\)/g, "")
		.replace(/\[([^\]]+)\]\([^)]*\)/g, "$1")
		.replace(/`([^`]*)`/g, "$1")
		.replace(/(\*\*|__)(.+?)\1/g, "$2")
		.replace(/(^|[\s(])[*_](\S(?:.*?\S)?)[*_](?=[\s).,;:!?]|$)/g, "$1$2")
		.replace(/^\s{0,3}>\s?/, "")
		.replace(/^\s*(?:[-*+]|\d+[.)])\s+/, "")
		.replace(/\s+/g, " ")
		.trim();

export const releaseExcerpt = (body, maxLines = 3) => {
	if (!body) return "";
	const out = [];
	for (const raw of String(body).split(/\r?\n/)) {
		if (HEADING.test(raw)) {
			if (out.length > 0) break;
			continue;
		}
		if (SKIP.test(raw)) continue;
		const line = stripInline(raw);
		if (!line) continue;
		out.push(line);
		if (out.length >= maxLines) break;
	}
	return out.join(" ");
};

export const isIsoDate = (value) =>
	typeof value === "string" && ISO_DATE.test(value);

export const formatReleaseDate = (value, timeZone) => {
	if (!isIsoDate(value)) return value || "";
	const date = new Date(value);
	if (Number.isNaN(date.getTime())) return value;
	try {
		return date.toLocaleDateString("en-GB", {
			year: "numeric",
			month: "long",
			day: "numeric",
			timeZone: timeZone || undefined,
		});
	} catch {
		return date.toLocaleDateString("en-GB", {
			year: "numeric",
			month: "long",
			day: "numeric",
		});
	}
};

const bareVersion = (value) =>
	String(value || "")
		.trim()
		.toLowerCase()
		.replace(/^(?:patchmon\s+)?(?:version|release)\s*/, "")
		.replace(/^v(?=\d)/, "");

export const nameRepeatsVersion = (version, name) =>
	Boolean(version) &&
	Boolean(name) &&
	bareVersion(version) === bareVersion(name);

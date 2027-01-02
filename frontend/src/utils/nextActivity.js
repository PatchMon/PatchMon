import { formatPlannedTime } from "./plannedTime";

const LOCALE = "en-GB";

const YEAR_AFTER = 180 * 24 * 60 * 60 * 1000;

const isZone = (name) => {
	try {
		return Boolean(name && new Intl.DateTimeFormat(LOCALE, { timeZone: name }));
	} catch {
		return false;
	}
};

const zoneOf = (...names) =>
	names.find(isZone) ||
	new Intl.DateTimeFormat(LOCALE).resolvedOptions().timeZone;

const formatter = (timeZone, options) => {
	const format = new Intl.DateTimeFormat(LOCALE, { timeZone, ...options });
	return (at) => format.format(at).replace(/^(\w+), /, "$1 ");
};

const when = (startsAt, endsAt, timeZone, now) => {
	const start = new Date(startsAt);
	const end = endsAt ? new Date(endsAt) : null;
	const day = formatter(timeZone, {
		weekday: "long",
		day: "numeric",
		month: "long",
		...(start - now > YEAR_AFTER && { year: "numeric" }),
	});
	const time = formatter(timeZone, {
		hour: "2-digit",
		minute: "2-digit",
		hourCycle: "h23",
	});
	return {
		start: `${day(start)}, ${time(start)}`,
		end: end && (day(end) === day(start) ? "" : `${day(end)}, `) + time(end),
	};
};

const plannedStart = (next) =>
	next.starts_at
		? `${next.not_before ? "not before " : ""}${formatPlannedTime(next.starts_at)}`
		: "waiting to start";

export const nextActivityText = (next, { now = Date.now(), timezone } = {}) => {
	if (!next?.kind || next.kind === "unknown") return null;
	const zone = zoneOf(next.timezone, timezone);
	const policy = next.policy_name ? `policy ${next.policy_name}` : "";
	const place = `(${[zone, policy].filter(Boolean).join(", ")})`;
	const notes = [
		next.security_only && ", security updates only",
		next.needs_approval && ", runs need approval",
	]
		.filter(Boolean)
		.join("");
	const { start, end } = next.starts_at
		? when(next.starts_at, next.ends_at, zone, now)
		: {};
	switch (next.kind) {
		case "approval":
			return next.ends_at
				? `Next: patch run waiting for approval until ${formatPlannedTime(next.ends_at)}`
				: "Next: patch run waiting for approval";
		case "validation":
			return "Next: patch run being validated";
		case "run":
			return `Next: patch run ${plannedStart(next)}`;
		case "reboot":
			return `Next: reboot ${plannedStart(next)}`;
		case "window":
			if (next.ends_at && new Date(next.ends_at) <= now)
				return "Patch window closed";
			if (new Date(next.starts_at) <= now)
				return `Patch window open until ${end} ${place}${notes}`;
			return next.not_before
				? `Next: patching, not before ${start} ${place}${notes}`
				: `Next: patch window ${start} to ${end} ${place}${notes}`;
		case "available":
			return `Next: patching when updates are available${policy && ` (${policy})`}${notes}`;
		case "halted":
			return `Next: no patching until the halted rollout is resumed or cancelled${policy && ` (${policy})`}`;
		default:
			return "Next: nothing planned";
	}
};

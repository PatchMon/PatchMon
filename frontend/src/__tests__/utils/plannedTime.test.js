import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { compactScanTime } from "../../components/compliance/scanTime";
import { formatDate, setGlobalTimezone } from "../../utils/api";
import {
	formatPlannedTime,
	timeInBothZones,
	zoneWhereItDiffers,
} from "../../utils/plannedTime";
import { trendTick, trendTitle } from "../../utils/trendLabels";

const RealFormat = Intl.DateTimeFormat;
const WINTER = "2027-01-03T14:00:00Z";

const browserIn = (zone) => {
	vi.spyOn(Intl, "DateTimeFormat").mockImplementation(
		function Format(locale, options) {
			return new RealFormat(locale ?? "en-GB", {
				...options,
				timeZone: options?.timeZone ?? zone,
			});
		},
	);
};

beforeEach(() => browserIn("America/New_York"));
afterEach(() => {
	vi.restoreAllMocks();
	setGlobalTimezone(null);
});

describe("a planned time", () => {
	it.each([
		[
			"Europe/London",
			WINTER,
			"03/01/2027, 14:00 London time (09:00 your time)",
		],
		[
			"America/Argentina/Buenos_Aires",
			WINTER,
			"03/01/2027, 11:00 Buenos Aires time (09:00 your time)",
		],
		["UTC", WINTER, "03/01/2027, 14:00 UTC (09:00 your time)"],
		["Asia/Tokyo", WINTER, "03/01/2027, 23:00 Tokyo time (09:00 your time)"],
		[
			"Asia/Tokyo",
			"2027-01-03T16:00:00Z",
			"04/01/2027, 01:00 Tokyo time (03/01/2027, 11:00 your time)",
		],
		[
			"Europe/London",
			"2027-03-20T14:00:00Z",
			"20/03/2027, 14:00 London time (10:00 your time)",
		],
	])(
		"names the organisation's zone %s and gives the reader's time",
		(zone, at, text) => {
			setGlobalTimezone(zone);
			expect(formatPlannedTime(at)).toBe(text);
		},
	);

	it.each(["America/New_York", "America/Toronto", null, "Not/AZone"])(
		"has no extra text with %s, where the clock is the reader's own or unknown",
		(zone) => {
			setGlobalTimezone(zone);
			expect(timeInBothZones(WINTER)).toBeNull();
			expect(formatPlannedTime(WINTER)).toBe(formatDate(WINTER));
		},
	);

	it("names the zone alone only where the clocks differ", () => {
		setGlobalTimezone("Europe/London");
		expect(zoneWhereItDiffers(WINTER)).toBe("London time");
		expect(zoneWhereItDiffers(null)).toBeUndefined();
		setGlobalTimezone("America/Toronto");
		expect(zoneWhereItDiffers(WINTER)).toBeUndefined();
	});

	it("says nothing about a time that cannot be read", () => {
		setGlobalTimezone("Europe/London");
		expect(timeInBothZones("soon")).toBeNull();
	});
});

describe("the package trend and the last scan", () => {
	const plain = (text) => text.replace(/\s/g, " ");

	it("show a moment in the organisation's zone", () => {
		setGlobalTimezone("Asia/Tokyo");
		expect(plain(trendTitle("2027-01-03T16:30:00Z"))).toBe("Jan 4, 1:30 AM");
		expect(plain(trendTick("2027-01-03T16:30:00Z"))).toBe("1 AM");
		expect(compactScanTime("2027-01-03T16:30:00Z")[1]).toBe("4 Jan, 01:30");
	});

	it("show a whole day as the server counted it", () => {
		setGlobalTimezone("America/New_York");
		expect(trendTitle("2027-01-03")).toBe("Jan 3");
		expect(trendTick("2027-01-03")).toBe("Jan 3");
	});

	it("keep the other labels", () => {
		expect(trendTitle("Now")).toBe("Now");
		expect(trendTick("")).toBe("Unknown");
		expect(trendTitle(undefined)).toBe("Unknown Date");
		expect(trendTick("later")).toBe("later");
	});
});

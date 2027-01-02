import { describe, expect, it } from "vitest";
import {
	buildOsHostsHref,
	groupOsDistribution,
	segmentTone,
	topOsSlices,
	versionLabelFits,
} from "../../components/dashboard/osDistributionGroups";

const rows = [
	{ os_type: "Ubuntu", os_version: "22.04", count: 30 },
	{ os_type: "Ubuntu", os_version: "24.04", count: 50 },
	{ os_type: "Debian GNU/Linux", os_version: "12", count: 40 },
	{ os_type: "FreeBSD", os_version: "14.3", count: 5 },
	{ os_type: "Windows", os_version: "24H2", count: 3 },
	{ os_type: "Rocky", os_version: "9", count: 2 },
];

describe("groupOsDistribution", () => {
	it("totals families, orders them and splits versions by count", () => {
		const { rows: out, total, max } = groupOsDistribution(rows);
		expect(total).toBe(130);
		expect(max).toBe(80);
		expect(out.map((r) => [r.name, r.total])).toEqual([
			["Ubuntu", 80],
			["Debian GNU/Linux", 40],
			["FreeBSD", 5],
			["Windows", 3],
			["Rocky", 2],
		]);
		expect(out[0].segments.map((s) => [s.label, s.count])).toEqual([
			["24.04", 50],
			["22.04", 30],
		]);
	});

	it("merges case variants and duplicate versions", () => {
		const { rows: out } = groupOsDistribution([
			{ os_type: "Ubuntu", os_version: "24.04", count: 2 },
			{ os_type: "ubuntu", os_version: "24.04", count: 3 },
		]);
		expect(out).toHaveLength(1);
		expect(out[0].segments).toHaveLength(1);
		expect(out[0].total).toBe(5);
	});

	it("collapses the long tail into Other with one segment per family", () => {
		const { rows: out } = groupOsDistribution(rows, { maxFamilies: 2 });
		expect(out.map((r) => r.name)).toEqual([
			"Ubuntu",
			"Debian GNU/Linux",
			"Other",
		]);
		const other = out[2];
		expect(other.isOther).toBe(true);
		expect(other.total).toBe(10);
		expect(other.segments.map((s) => s.label)).toEqual([
			"FreeBSD",
			"Windows",
			"Rocky",
		]);
		expect(other.segments[0].href).toBe(
			"/hosts?osFilter=freebsd&showFilters=true",
		);
	});

	it("keeps a single leftover family as its own row", () => {
		const { rows: out } = groupOsDistribution(rows, { maxFamilies: 4 });
		expect(out.map((r) => r.name)).toContain("Rocky");
		expect(out.some((r) => r.isOther)).toBe(false);
	});

	it("ignores empty input and zero counts", () => {
		expect(groupOsDistribution(null).rows).toEqual([]);
		expect(groupOsDistribution([{ os_type: "x", count: 0 }]).rows).toEqual([]);
	});
});

describe("buildOsHostsHref", () => {
	it("lowercases the family and keeps the version verbatim", () => {
		expect(buildOsHostsHref("Debian GNU/Linux", "12")).toBe(
			"/hosts?osFilter=debian+gnu%2Flinux&osVersionFilter=12&showFilters=true",
		);
	});

	it("omits the version param when there is none", () => {
		expect(buildOsHostsHref("Ubuntu", "")).toBe(
			"/hosts?osFilter=ubuntu&showFilters=true",
		);
	});
});

describe("segmentTone and label fit", () => {
	it("gets lighter with rank and picks a readable text colour", () => {
		const a = segmentTone(20, 0, 4);
		const b = segmentTone(20, 3, 4);
		expect(a.background).not.toBe(b.background);
		expect(["#ffffff", "#0f172a"]).toContain(a.color);
		expect(segmentTone(20, 0, 1).background).toBe("hsl(20 62% 32%)");
	});

	it("only shows labels that fit", () => {
		expect(versionLabelFits(20, "24.04")).toBe(false);
		expect(versionLabelFits(120, "24.04")).toBe(true);
	});
});

describe("topOsSlices", () => {
	const items = [
		{ name: "Ubuntu 24.04", os_type: "Ubuntu", os_version: "24.04", count: 50 },
		{ name: "Debian 12", os_type: "Debian", os_version: "12", count: 40 },
		{ name: "Ubuntu 22.04", os_type: "Ubuntu", os_version: "22.04", count: 30 },
		{ name: "Rocky 9", os_type: "Rocky", os_version: "9", count: 8 },
		{ name: "FreeBSD 14.3", os_type: "FreeBSD", os_version: "14.3", count: 5 },
		{ name: "Alma 9", os_type: "Alma", os_version: "9", count: 4 },
		{ name: "Windows 24H2", os_type: "Windows", os_version: "24H2", count: 3 },
		{ name: "Empty", os_type: "Arch", os_version: "", count: 0 },
	];

	it("keeps the top five and groups the rest by count", () => {
		const { slices, others } = topOsSlices(items);
		expect(slices.map((s) => s.label)).toEqual([
			"Ubuntu 24.04",
			"Debian 12",
			"Ubuntu 22.04",
			"Rocky 9",
			"FreeBSD 14.3",
		]);
		expect(others.map((s) => [s.label, s.count])).toEqual([
			["Alma 9", 4],
			["Windows 24H2", 3],
		]);
		expect(others[0].href).toBe(buildOsHostsHref("Alma", "9"));
	});

	it("shows a single leftover as its own slice instead of a group", () => {
		const { slices, others } = topOsSlices(items.slice(0, 6));
		expect(slices).toHaveLength(6);
		expect(others).toEqual([]);
	});

	it("handles missing data", () => {
		expect(topOsSlices(undefined)).toEqual({ slices: [], others: [] });
	});
});

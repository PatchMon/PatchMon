import { describe, expect, it } from "vitest";
import {
	applyHostsFilterChanges,
	readHostsColumnFilters,
} from "../../hooks/useHostsUrlFilters";

describe("Hosts column filter URL params", () => {
	it("reads list filters as arrays and text filters as strings", () => {
		const params = new URLSearchParams(
			"fOs=ubuntu&fOs=debian&fGroup=~none&fName=%20web%20&fIp=&fNotes=~blank",
		);
		expect(readHostsColumnFilters(params)).toEqual({
			fOs: ["ubuntu", "debian"],
			fGroup: ["~none"],
			fName: "web",
			fNotes: "~blank",
		});
	});

	it("writes arrays as repeated params, dedupes them and resets paging", () => {
		const next = applyHostsFilterChanges(
			new URLSearchParams("page=3&fOs=centos"),
			{ fOs: ["ubuntu", "ubuntu", "debian"] },
		);
		expect(next.getAll("fOs")).toEqual(["ubuntu", "debian"]);
		expect(next.get("page")).toBeNull();
	});

	it("removes a column filter given an empty array or string", () => {
		const next = applyHostsFilterChanges(
			new URLSearchParams("fOs=ubuntu&fName=web&sort=ip"),
			{ fOs: [], fName: "" },
		);
		expect(next.toString()).toBe("sort=ip");
	});

	it("clears column filters with the other filters", () => {
		const next = applyHostsFilterChanges(
			new URLSearchParams("fOs=ubuntu&fHostname=web&group=g1&sort=ip"),
			{},
			{ clear: true },
		);
		expect(next.toString()).toBe("sort=ip");
	});
});

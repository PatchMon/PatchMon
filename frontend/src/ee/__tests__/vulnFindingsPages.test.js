import { beforeEach, expect, it, vi } from "vitest";
import api from "../../utils/api";
import { vulnAPI } from "../vulnerabilities/vulnApi";

vi.mock("../../utils/api", () => ({ default: { get: vi.fn() } }));

const row = (n) => ({ host_id: "h", kind: "port", ref: `r${n}` });

beforeEach(() => {
	api.get.mockReset();
});

it("follows next until the last page and keeps each finding once", async () => {
	api.get
		.mockResolvedValueOnce({ data: { items: [row(1), row(2)], next: "a" } })
		.mockResolvedValueOnce({ data: { items: [row(2), row(3)], next: null } });
	expect(await vulnAPI.getFindings("port")).toEqual([row(1), row(2), row(3)]);
	expect(api.get.mock.calls.map((c) => c[1].params.after)).toEqual([
		undefined,
		"a",
	]);
});

it("reads one page when there is no next", async () => {
	api.get.mockResolvedValue({ data: { items: [], total: 7 } });
	expect(await vulnAPI.getFindings("port")).toEqual([]);
	expect(api.get).toHaveBeenCalledTimes(1);
});

it("reads every page of the affected rows of a CVE", async () => {
	api.get
		.mockResolvedValueOnce({ data: { affected: [row(1), row(2)], total: 3 } })
		.mockResolvedValueOnce({ data: { affected: [row(3)], total: 3 } });
	expect(await vulnAPI.getAllAffected("CVE-1")).toEqual([
		row(1),
		row(2),
		row(3),
	]);
	expect(api.get.mock.calls.map((c) => c[1].params)).toEqual([
		{ page: 1, page_size: 500 },
		{ page: 2, page_size: 500 },
	]);
});

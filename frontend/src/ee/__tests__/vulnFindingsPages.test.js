import { beforeEach, expect, it, vi } from "vitest";
import api from "../../utils/api";
import { vulnAPI } from "../vulnerabilities/vulnApi";

vi.mock("../../utils/api", () => ({ default: { get: vi.fn() } }));

beforeEach(() => {
	api.get.mockReset();
});

it("loads every page of findings", async () => {
	const rows = Array.from({ length: 1200 }, (_, i) => ({ ref: `r${i}` }));
	api.get.mockImplementation(async (_url, { params }) => ({
		data: {
			items: rows.slice((params.page - 1) * 500, params.page * 500),
			total: rows.length,
		},
	}));
	expect(await vulnAPI.getFindings("port")).toEqual(rows);
	expect(api.get).toHaveBeenCalledTimes(3);
	expect(api.get.mock.calls[2][1].params).toMatchObject({
		kind: "port",
		page: 3,
	});
});

it("stops when a page is empty", async () => {
	api.get.mockResolvedValue({ data: { items: [], total: 7 } });
	expect(await vulnAPI.getFindings("port")).toEqual([]);
	expect(api.get).toHaveBeenCalledTimes(1);
});

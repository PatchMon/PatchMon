import { describe, expect, it, vi } from "vitest";
import {
	csvCell,
	fetchAllHostsForExport,
	HOSTS_EXPORT_PAGE_SIZE,
	hostsExportFilename,
	hostsToCsv,
} from "../../utils/hostsExport";

describe("csvCell", () => {
	it("quotes separators, quotes and line breaks", () => {
		expect(csvCell("plain")).toBe("plain");
		expect(csvCell("a,b")).toBe('"a,b"');
		expect(csvCell('say "hi"')).toBe('"say ""hi"""');
		expect(csvCell("two\nlines")).toBe('"two\nlines"');
		expect(csvCell(null)).toBe("");
		expect(csvCell(0)).toBe("0");
	});

	it("neutralises values a spreadsheet would run as a formula", () => {
		for (const value of ["=1+1", "+cmd", "-2+3", "@SUM(A1)", "\tx"]) {
			expect(csvCell(value).replace(/^"/, "").startsWith("'")).toBe(true);
		}
		expect(csvCell(-3)).toBe("-3");
	});
});

describe("hostsToCsv", () => {
	const columns = [
		{ id: "select", label: "Select" },
		{ id: "host", label: "Name" },
		{ id: "group", label: "Group" },
		{ id: "os", label: "OS" },
		{ id: "auto_update", label: "Auto-update" },
		{ id: "ws_status", label: "WebSocket" },
		{ id: "integrations", label: "Integrations" },
		{ id: "updates", label: "Updates" },
		{ id: "notes", label: "Notes" },
		{ id: "actions", label: "Actions" },
	];
	const host = {
		id: "h1",
		api_id: "a1",
		friendly_name: "web-01",
		os_type: "ubuntu",
		auto_update: true,
		docker_enabled: true,
		compliance_enabled: true,
		updatesCount: 4,
		notes: "=HYPERLINK(1)",
		host_group_memberships: [
			{ host_groups: { name: "Web" } },
			{ host_groups: { name: "Prod" } },
		],
	};

	it("writes a BOM, the visible exportable columns in order, and CRLF rows", () => {
		const csv = hostsToCsv([host], columns, {
			wsStatusMap: { a1: { connected: true } },
		});
		expect(csv.startsWith("﻿")).toBe(true);
		const [header, row] = csv.slice(1).split("\r\n");
		expect(header).toBe(
			"Name,Group,OS,Auto-update,WebSocket,Integrations,Updates,Notes",
		);
		expect(row).toBe(
			"web-01,Web; Prod,Ubuntu,Yes,Connected,Docker; Compliance,4,'=HYPERLINK(1)",
		);
	});

	it("reports an unknown connection when no live state was fetched", () => {
		const csv = hostsToCsv([host], [{ id: "ws_status", label: "WebSocket" }]);
		expect(csv.slice(1).split("\r\n")[1]).toBe("Unknown");
	});
});

describe("fetchAllHostsForExport", () => {
	it("pages through every matching host with the same filters", async () => {
		const total = HOSTS_EXPORT_PAGE_SIZE * 2 + 3;
		const fetchPage = vi.fn(async ({ offset, limit }) => ({
			items: Array.from(
				{ length: Math.min(limit, total - offset) },
				(_, i) => ({ id: `h${offset + i}` }),
			),
			total,
		}));
		const { items } = await fetchAllHostsForExport(fetchPage, {
			fOs: ["ubuntu"],
			sort: "hostname",
		});
		expect(items).toHaveLength(total);
		expect(fetchPage.mock.calls.map(([p]) => p.offset)).toEqual([
			0,
			HOSTS_EXPORT_PAGE_SIZE,
			HOSTS_EXPORT_PAGE_SIZE * 2,
		]);
		for (const [p] of fetchPage.mock.calls) {
			expect(p.fOs).toEqual(["ubuntu"]);
			expect(p.sort).toBe("hostname");
			expect(p.limit).toBe(HOSTS_EXPORT_PAGE_SIZE);
		}
	});

	it("stops when a page comes back empty", async () => {
		const fetchPage = vi.fn(async () => ({ items: [], total: 10 }));
		const { items, total } = await fetchAllHostsForExport(fetchPage, {});
		expect(items).toEqual([]);
		expect(total).toBe(10);
		expect(fetchPage).toHaveBeenCalledTimes(1);
	});
});

it("names the file after the export date", () => {
	expect(hostsExportFilename(new Date("2026-11-09T12:00:00Z"))).toBe(
		"patchmon-hosts-2026-11-09.csv",
	);
});

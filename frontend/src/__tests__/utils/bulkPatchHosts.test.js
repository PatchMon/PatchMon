import { describe, expect, it, vi } from "vitest";
import { resolvePatchHosts } from "../../utils/bulkPatchHosts";

const row = (id, extra = {}) => ({
	id,
	friendly_name: `name-${id}`,
	hostname: `${id}.lan`,
	os_type: "ubuntu",
	...extra,
});

const httpError = (status) =>
	Object.assign(new Error(`HTTP ${status}`), { response: { status } });

describe("resolvePatchHosts", () => {
	it("uses loaded rows and fetches only hosts on other pages, in selection order", async () => {
		const fetchHost = vi.fn(async (id) => row(id, { os_type: "Windows" }));
		const out = await resolvePatchHosts(
			["b", "a"],
			[row("a"), row("unselected")],
			fetchHost,
		);
		expect(fetchHost.mock.calls).toEqual([["b"]]);
		expect(out.hosts.map((h) => [h.id, h.os_type])).toEqual([
			["b", "Windows"],
			["a", "ubuntu"],
		]);
		expect(out.missing).toEqual([]);
	});

	it("falls back to the expected platform for hosts that have not reported", async () => {
		const out = await resolvePatchHosts(
			["a"],
			[row("a", { os_type: "", expected_platform: "windows" })],
			vi.fn(),
		);
		expect(out.hosts[0].os_type).toBe("windows");
	});

	it("reports hosts deleted since they were selected", async () => {
		const out = await resolvePatchHosts(["a", "gone"], [row("a")], () =>
			Promise.reject(httpError(404)),
		);
		expect(out.hosts.map((h) => h.id)).toEqual(["a"]);
		expect(out.missing).toEqual(["gone"]);
	});

	it.each([500, 403])(
		"rejects rather than dropping a host on %d",
		async (status) => {
			await expect(
				resolvePatchHosts(["a", "b"], [row("a")], () =>
					Promise.reject(httpError(status)),
				),
			).rejects.toThrow(`HTTP ${status}`);
		},
	);

	it("fetches every off-page host, at most ten at a time", async () => {
		let active = 0;
		let peak = 0;
		const ids = Array.from({ length: 23 }, (_, i) => `h${i}`);
		const out = await resolvePatchHosts(ids, [], async (id) => {
			active += 1;
			peak = Math.max(peak, active);
			await new Promise((r) => setTimeout(r, 1));
			active -= 1;
			return row(id);
		});
		expect(out.hosts.map((h) => h.id)).toEqual(ids);
		expect(peak).toBe(10);
	});
});

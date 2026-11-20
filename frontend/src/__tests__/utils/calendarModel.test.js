import { describe, expect, it } from "vitest";
import {
	addHidden,
	DEFAULT_KIND_IDS,
	EMPTY_FILTERS,
	eventQueryParams,
	filtersFromSaved,
	filtersFromSearchParams,
	filtersToPrefs,
	HIDDEN_LABEL_MAX,
	HIDDEN_MAX,
	hiddenFull,
	initialFilters,
	isHidden,
	removeHidden,
	sanitiseHidden,
	toCalendarEvent,
	toggleKind,
	viewRange,
	writeFiltersToSearchParams,
} from "../../components/calendar/calendarModel";

const range = {
	from: "2026-10-26T00:00:00.000Z",
	to: "2026-12-07T00:00:00.000Z",
};

describe("calendar filters", () => {
	it("leaves server jobs and alerts out of the default kinds", () => {
		expect(DEFAULT_KIND_IDS).not.toContain("alert");
		expect(DEFAULT_KIND_IDS).not.toContain("server_job");
		expect(DEFAULT_KIND_IDS).toContain("patch_run");
		expect(eventQueryParams(range, EMPTY_FILTERS)).toEqual({
			...range,
			kinds: DEFAULT_KIND_IDS.join(","),
		});
	});

	it("maps every filter to the API query params", () => {
		const params = eventQueryParams(range, {
			kinds: ["patch_run", "reboot"],
			hostGroupId: "g1",
			policyId: "p1",
			status: "failed",
		});
		expect(params).toEqual({
			...range,
			kinds: "patch_run,reboot",
			host_group_id: "g1",
			policy_id: "p1",
			status: "failed",
		});
	});

	it("round-trips filters through the URL", () => {
		const filters = {
			kinds: ["alert", "patch_run"],
			hostGroupId: "g1",
			policyId: "",
			status: "running",
		};
		const sp = writeFiltersToSearchParams(
			new URLSearchParams("view=week"),
			filters,
		);
		expect(sp.get("view")).toBe("week");
		expect(sp.get("kinds")).toBe("alert,patch_run");
		expect(sp.has("policy")).toBe(false);
		expect(filtersFromSearchParams(sp)).toEqual(filters);
	});

	it("writes nothing for the default filters", () => {
		expect(
			writeFiltersToSearchParams(
				new URLSearchParams(),
				EMPTY_FILTERS,
			).toString(),
		).toBe("");
	});

	it("drops unknown kinds and statuses from the URL", () => {
		const f = filtersFromSearchParams(
			new URLSearchParams("kinds=patch_run,bogus&status=nope"),
		);
		expect(f.kinds).toEqual(["patch_run"]);
		expect(f.status).toBe("");
	});

	it("prefers URL filters over the saved choice", () => {
		const saved = { kinds: ["reboot"], host_group_id: "g2" };
		expect(initialFilters(new URLSearchParams("status=done"), saved)).toEqual({
			...EMPTY_FILTERS,
			status: "done",
		});
		expect(initialFilters(new URLSearchParams(), saved)).toEqual({
			...EMPTY_FILTERS,
			kinds: ["reboot"],
			hostGroupId: "g2",
		});
	});

	it("round-trips the default through the server's saved shape", () => {
		const wire = filtersToPrefs(EMPTY_FILTERS);
		expect(wire).toEqual({
			kinds: null,
			host_group_id: null,
			policy_id: null,
			status: null,
		});
		expect(filtersFromSaved(wire)).toEqual(EMPTY_FILTERS);
		expect(
			filtersFromSaved(
				filtersToPrefs({ ...EMPTY_FILTERS, kinds: ["reboot"], policyId: "p1" }),
			),
		).toEqual({ ...EMPTY_FILTERS, kinds: ["reboot"], policyId: "p1" });
	});

	it("keeps every kind switched off across a reload", () => {
		const none = { ...EMPTY_FILTERS, kinds: [] };
		expect(filtersFromSaved(filtersToPrefs(none))).toEqual(none);
		expect(filtersFromSaved({ kinds: [] }).kinds).toEqual([]);
		expect(filtersFromSaved({}).kinds).toBeNull();
		expect(filtersFromSaved({ kinds: null }).kinds).toBeNull();
		const sp = writeFiltersToSearchParams(new URLSearchParams(), none);
		expect(sp.get("kinds")).toBe("");
		expect(filtersFromSearchParams(sp).kinds).toEqual([]);
		expect(filtersFromSearchParams(new URLSearchParams()).kinds).toBeNull();
	});

	it("falls back to the defaults when every saved kind is unknown", () => {
		expect(filtersFromSaved({ kinds: ["bogus"] }).kinds).toBeNull();
		expect(
			filtersFromSearchParams(new URLSearchParams("kinds=bogus")).kinds,
		).toBeNull();
	});

	it("toggles a kind on and off from the default set", () => {
		const on = toggleKind(EMPTY_FILTERS, "alert");
		expect(on.kinds).toContain("alert");
		const off = toggleKind(on, "patch_run");
		expect(off.kinds).not.toContain("patch_run");
	});
});

describe("calendar ranges", () => {
	it("starts a month grid on the Monday before the 1st and spans six weeks", () => {
		const { from, to } = viewRange("month", new Date(2026, 10, 20));
		const start = new Date(from);
		expect(start.getDay()).toBe(1);
		expect(start.getDate()).toBe(26);
		expect((new Date(to) - start) / 86400000).toBeCloseTo(42, 0);
	});

	it("covers a Monday-to-Monday week", () => {
		const { from, to } = viewRange("week", new Date(2026, 10, 20));
		expect(new Date(from).getDay()).toBe(1);
		expect((new Date(to) - new Date(from)) / 86400000).toBeCloseTo(7, 0);
	});
});

describe("hidden items", () => {
	const event = {
		uid: "patch_run-1@host",
		kind: "patch_run",
		refs: { policy_id: "p1" },
	};

	it("matches by event, kind and policy", () => {
		expect(isHidden(event, [{ type: "uid", value: event.uid }])).toBe(true);
		expect(isHidden(event, [{ type: "kind", value: "patch_run" }])).toBe(true);
		expect(isHidden(event, [{ type: "policy", value: "p1" }])).toBe(true);
		expect(isHidden(event, [{ type: "policy", value: "p2" }])).toBe(false);
		expect(
			isHidden({ ...event, refs: {} }, [{ type: "policy", value: "p1" }]),
		).toBe(false);
	});

	it("adds once and removes by type and value", () => {
		const item = { type: "kind", value: "reboot", label: "Reboots" };
		const once = addHidden(addHidden([], item), item);
		expect(once).toHaveLength(1);
		expect(removeHidden(once, { type: "kind", value: "reboot" })).toEqual([]);
	});

	it("truncates labels by code point, not UTF-16 unit", () => {
		const label = "\u{1F600}".repeat(HIDDEN_LABEL_MAX + 5);
		const [added] = addHidden([], { type: "uid", value: "u1", label });
		expect(Array.from(added.label)).toHaveLength(HIDDEN_LABEL_MAX);
		expect(added.label.length).toBe(HIDDEN_LABEL_MAX * 2);
	});

	it("stops adding at the server's limit", () => {
		const full = Array.from({ length: HIDDEN_MAX }, (_, i) => ({
			type: "uid",
			value: `u${i}`,
			label: "",
		}));
		const extra = { type: "uid", value: "new", label: "" };
		expect(hiddenFull(full, extra)).toBe(true);
		expect(addHidden(full, extra)).toBe(full);
		expect(hiddenFull(full, full[0])).toBe(false);
		expect(hiddenFull(full.slice(1), extra)).toBe(false);
	});

	it("discards malformed saved entries", () => {
		expect(
			sanitiseHidden([
				{ type: "kind", value: "reboot" },
				{ type: "host", value: "x" },
				{ type: "uid", value: "" },
				null,
			]),
		).toEqual([{ type: "kind", value: "reboot" }]);
		expect(sanitiseHidden(undefined)).toEqual([]);
	});
});

describe("toCalendarEvent", () => {
	it("keeps all-day events on their calendar date", () => {
		const out = toCalendarEvent({
			uid: "u",
			kind: "scheduled_report",
			title: "Weekly report",
			start: "2026-11-20T00:00:00Z",
			end: "2026-11-21T00:00:00Z",
			all_day: true,
			status: "scheduled",
		});
		expect(out.start).toBe("2026-11-20");
		expect(out.end).toBe("2026-11-21");
		expect(out.allDay).toBe(true);
		expect(out.className).toContain("pm-cal-status-scheduled");
	});
});

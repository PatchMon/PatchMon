import { fireEvent, render, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import PlanComparison, {
	currentPlan,
	PLAN_COLUMNS,
	PLAN_ROWS,
	planCells,
	planUsage,
} from "../../components/licence/PlanComparison";

describe("PlanComparison", () => {
	it("marks the current column and runs its actions", () => {
		const register = vi.fn();
		const { container } = render(
			<PlanComparison
				current="community"
				actions={{ registered: { label: "Register free", onClick: register } }}
			/>,
		);
		const table = container.querySelector("table");
		const headers = within(table)
			.getAllByRole("columnheader")
			.map((th) => th.textContent);
		expect(headers).toEqual([
			"Feature",
			"Community (you)",
			"Community Registered",
			"PRO",
		]);
		expect(within(table).getByText("Current")).toBeInTheDocument();
		fireEvent.click(
			within(table).getByRole("button", { name: "Register free" }),
		);
		expect(register).toHaveBeenCalled();
		expect(container.querySelector(".md\\:hidden")).not.toBeNull();
	});

	it("shows notes only in the current column", () => {
		const { container } = render(
			<PlanComparison
				current="pro"
				notes={{ cve: [{ text: "18 of 40 hosts used" }] }}
			/>,
		);
		const table = container.querySelector("table");
		expect(within(table).getAllByText("18 of 40 hosts used")).toHaveLength(1);
		const cell = within(table).getByText("18 of 40 hosts used").closest("td");
		expect(cell).toHaveTextContent("Packs of 10 hosts, unlimited scans");
	});

	it("uses plan cards and no table in the compact layout", () => {
		const { container } = render(
			<PlanComparison compact current="community" />,
		);
		expect(container.querySelector("table")).toBeNull();
		expect(container.querySelectorAll("[aria-current=true]")).toHaveLength(1);
		expect(
			within(container)
				.getAllByRole("heading", { level: 3 })
				.map((h) => h.textContent),
		).toEqual(["Community (you)", "Community Registered", "PRO"]);
	});

	it("is driven by one config and holds no prices", () => {
		expect(PLAN_COLUMNS.map((c) => c.key)).toEqual([
			"community",
			"registered",
			"pro",
		]);
		for (const row of PLAN_ROWS) {
			for (const column of PLAN_COLUMNS) {
				expect(row.cells[column.key]).toBeTruthy();
				expect(row.cells[column.key]).not.toMatch(/£|\$|€/);
			}
		}
	});
});

describe("plan helpers", () => {
	it("picks the current plan from the status", () => {
		expect(currentPlan({ state: "unlicensed" })).toBe("community");
		expect(
			currentPlan({ state: "active", licence: { plan: "community" } }),
		).toBe("registered");
		expect(currentPlan({ state: "active", licence: { plan: "pro" } })).toBe(
			"pro",
		);
	});

	it("reads usage from the visible limits, with the daily scans and the free note", () => {
		expect(
			planUsage({
				licence: { plan: "community" },
				limits: [
					{ key: "pmvas", label: "x", used: 18, limit: 25 },
					{ key: "pmvas_scans_day", label: "y", limit: 1 },
				],
			}),
		).toEqual({
			cve: [
				{ text: "18 of 25 hosts used", over: false },
				{ text: "Free: one scan per host a day", over: false },
			],
		});
		expect(
			planUsage({
				licence: { plan: "pro" },
				limits: [
					{ key: "pmvas", label: "x", used: 7, limit: null, over: false },
					{ key: "pmvas_scans_day", label: "y", limit: 2 },
				],
			}),
		).toEqual({
			cve: [
				{ text: "7 hosts used", over: false },
				{ text: "2 scans per host a day", over: false },
			],
		});
		expect(planUsage({ licence: { plan: "pro" }, limits: [] })).toEqual({});
	});
});

describe("planCells", () => {
	it("replaces the PRO CVE text with the licence's own numbers only when PRO is current", () => {
		const pro = (limits) => ({
			state: "active",
			licence: { plan: "pro" },
			limits,
		});
		expect(
			planCells(
				pro([
					{ key: "pmvas", label: "x", limit: 40 },
					{ key: "pmvas_scans_day", label: "y", limit: 1 },
				]),
			),
		).toMatchObject({ cve: "40 hosts including Macs, 1 scan per host a day" });
		expect(planCells(pro([]))).toMatchObject({
			cve: "Unlimited hosts, unlimited scans",
		});
		expect(
			planCells({
				state: "active",
				licence: { plan: "community" },
				limits: [],
			}).cve,
		).toBeUndefined();
	});

	it("shows the licence's live updates state and monthly lookups in the current column", () => {
		const status = (plan, limits, pools) => ({
			state: "active",
			licence: { plan },
			limits,
			pools,
		});
		const live = (limit) => ({
			key: "pmvas_live",
			label: "CVE live updates",
			limit,
			flag: true,
		});
		const lookups = {
			key: "pmvas_lookups_month",
			label: "CVE lookups a month",
			included: 100000,
			used: 0,
			over_by: 0,
		};
		expect(planCells(status("community", [live(0)], [lookups]))).toMatchObject({
			live: "Off",
			lookups: "100,000",
		});
		expect(
			planCells(
				status(
					"pro",
					[live(1)],
					[{ ...lookups, included: null, unlimited: true }],
				),
			),
		).toMatchObject({ live: "On", lookups: "No monthly limit" });
		expect(planCells({ state: "unlicensed", limits: [live(0)] })).toEqual({});
		expect(
			planUsage(
				status("community", [], [{ ...lookups, used: 120000, over_by: 20000 }]),
			),
		).toEqual({
			lookups: [
				{ text: "120,000 of 100,000 used", over: true },
				{ text: "Over by 20,000", over: true },
			],
		});
		const reset = planUsage(
			status(
				"pro",
				[],
				[{ ...lookups, used: 42, reset_at: "2026-12-01T00:00:00Z" }],
			),
		).lookups;
		expect(reset).toHaveLength(1);
		expect(reset[0].over).toBe(false);
		expect(reset[0].text).toMatch(/^42 of 100,000 used, resets \S/);
		expect(planUsage(status("pro", [], [{ ...lookups, used: null }]))).toEqual({
			lookups: [{ text: "No usage reported yet", over: false }],
		});
	});
});

describe("planCells for what the server has now", () => {
	const limit = (key, value) => ({ key, label: key, limit: value });
	const licensed = (plan, extra = {}) => ({
		state: "active",
		licence: { plan },
		limits: [limit("pmvas", 40)],
		modules: [
			{ key: "pmvas", state: "active" },
			{ key: "macos", state: "active" },
			{ key: "msp", state: "absent" },
		],
		support_tier: "community",
		...extra,
	});
	const MSP = [
		{ key: "pmvas", state: "active" },
		{ key: "macos", state: "active" },
		{ key: "msp", state: "active" },
	];

	it.each([
		[
			"trial",
			licensed("pro", { trial: true }),
			"Community support",
			"Not included",
		],
		[
			"PRO without support",
			licensed("pro"),
			"Community support",
			"Not included",
		],
		[
			"PRO with no tier",
			licensed("pro", { support_tier: null }),
			"Community support",
			"Not included",
		],
		[
			"PRO, Standard",
			licensed("pro", { support_tier: "standard" }),
			"Standard Support, 6 tickets a year",
			"Not included",
		],
		[
			"PRO, Priority",
			licensed("pro", { support_tier: "priority", modules: MSP }),
			"Priority Support, unlimited tickets, 4-hour response in business hours",
			"Included",
		],
		[
			"MSP",
			licensed("msp", { modules: MSP }),
			"Unlimited support tickets",
			"Included",
		],
	])("%s", (_name, status, support, msp) => {
		expect(planCells(status)).toMatchObject({
			cve: "40 hosts including Macs, unlimited scans",
			macos: "Counted in the same 40 hosts",
			support,
			msp,
		});
	});

	it("shows a Community Registered licence's own allowance", () => {
		expect(
			planCells(
				licensed("community", {
					limits: [limit("pmvas", 30), limit("pmvas_scans_day", 2)],
				}),
			),
		).toMatchObject({
			cve: "Unlocked on 30 hosts, 2 scans a day",
			macos: "Unlocked on the same 30 hosts",
			support: "Community support",
			msp: "Not included",
		});
	});

	it.each([
		[[limit("macos", 3)], "Up to 3 Macs"],
		[[], "Unlimited Macs"],
	])("counts Macs apart when there is no shared allowance", (limits, text) => {
		expect(planCells(licensed("pro", { limits })).macos).toBe(text);
	});

	it("does not list modules the licence leaves out", () => {
		const modules = ["pmvas", "macos", "msp"].map((key) => ({
			key,
			state: "absent",
		}));
		expect(planCells(licensed("pro", { modules, limits: [] }))).toMatchObject({
			cve: "Not included",
			live: "No",
			lookups: "None",
			macos: "Not included",
			msp: "Not included",
		});
	});

	it.each([
		[
			"pmvas",
			{
				cve: "Not included",
				live: "No",
				lookups: "None",
				macos: "Read-only, no patching or new Macs",
			},
		],
		["macos", { cve: "Read-only, no new scans", macos: "Not included" }],
	])(
		"does not call %s read-only when the ended licence never had it",
		(key, cells) => {
			const modules = ["pmvas", "macos", "msp"].map((k) => ({
				key: k,
				state: k === key ? "absent" : "read_only",
			}));
			expect(
				planCells(licensed("pro", { state: "read_only", modules })),
			).toMatchObject(cells);
		},
	);

	it("shows what is left once the licence is read-only, and nothing when it is not valid", () => {
		expect(planCells(licensed("pro", { state: "read_only" }))).toMatchObject({
			cve: "Read-only, no new scans",
			support: "Not active",
		});
		expect(planCells({ state: "invalid", licence: null })).toEqual({});
	});
});

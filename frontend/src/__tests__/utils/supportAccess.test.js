import { describe, expect, it } from "vitest";
import { supportAccess, supportPlanLabel } from "../../utils/supportAccess";

const PRIORITY =
	"Priority Support, unlimited tickets, 4-hour response in business hours";
const INCLUDED = "Support tickets are included in your plan";
const paid = { cloud: true, plan: "cloud_paid" };

describe("supportAccess", () => {
	it.each([
		["Unregistered", { state: "unlicensed" }, null, null],
		[
			"Community Registered",
			{ plan: "community" },
			"community",
			"Community support",
		],
		["PRO, community tier", { plan: "pro" }, "community", "Community support"],
		["PRO, no tier", { plan: "pro" }, null, null],
		["PRO, unknown tier", { plan: "pro" }, "gold", null],
		["Trial", { plan: "trial", trial: true }, "standard", null],
		["Trial, paid tier", { plan: "pro", trial: true }, "priority", null],
		["nothing known", undefined, undefined, null],
	])("locks %s", (_name, plan, tier, text) => {
		expect(supportAccess(plan, tier)).toEqual({ open: false, text });
	});

	it.each([
		[
			"Standard",
			{ plan: "pro" },
			"standard",
			"Standard Support, 6 tickets a year",
		],
		["Priority", { plan: "pro" }, "priority", PRIORITY],
		["MSP, priority", { plan: "msp" }, "priority", PRIORITY],
		["MSP, standard", { plan: "msp" }, "standard", "Unlimited support tickets"],
		["MSP, no tier", { plan: "msp" }, null, "Unlimited support tickets"],
		[
			"Cloud Free",
			{ cloud: true, plan: "cloud_free" },
			"community",
			"6 support tickets a year, best effort",
		],
		[
			"Cloud paid, standard",
			paid,
			"standard",
			"Unlimited support tickets, 1 business day response",
		],
		["Cloud paid, priority", paid, "priority", PRIORITY],
		["Cloud paid, community", paid, "community", "Unlimited support tickets"],
		["Cloud paid, no tier", paid, null, "Unlimited support tickets"],
		[
			"Cloud, unknown plan",
			{ cloud: true, plan: "other" },
			"priority",
			INCLUDED,
		],
		["Cloud, no plan", { cloud: true }, "standard", INCLUDED],
		[
			"Cloud trial",
			{ ...paid, trial: true },
			"community",
			"Unlimited support tickets",
		],
	])("opens %s", (_name, plan, tier, text) => {
		expect(supportAccess(plan, tier)).toEqual({ open: true, text });
	});
});

describe("supportAccess with an offline licence", () => {
	const offline = (over) => ({ plan: "pro", mode: "offline", ...over });

	it("says the plan is not in the file instead of guessing", () => {
		expect(supportAccess(offline(), null)).toEqual({
			open: false,
			unknown: true,
			text: "Your support plan is not named in an offline licence file",
		});
	});

	it.each([
		["Community Registered", offline({ plan: "community" })],
		["a trial", offline({ trial: true })],
		["an online licence", offline({ mode: "online" })],
		["no usable licence", offline({ plan: undefined })],
	])("leaves %s as it was", (_name, entitlements) => {
		expect(supportAccess(entitlements, null)).toEqual({
			open: false,
			text: null,
		});
	});
});

describe("supportPlanLabel", () => {
	it("offers plans to Community and an add-on to a paid licence", () => {
		expect(supportPlanLabel({ state: "unlicensed" })).toBe("See support plans");
		expect(supportPlanLabel({ plan: "community" })).toBe("See support plans");
		expect(supportPlanLabel({ plan: "pro" })).toBe("Add support");
	});
});

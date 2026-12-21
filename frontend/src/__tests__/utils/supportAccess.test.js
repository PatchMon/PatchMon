import { describe, expect, it } from "vitest";
import {
	supportAccess,
	supportAllowanceText,
	supportPlanLabel,
} from "../../utils/supportAccess";

const YEARLY = "Your plan includes 6 support requests a year.";
const UNLIMITED = "Your plan includes unlimited support requests.";

describe("supportAccess", () => {
	it.each([
		["Unregistered", { state: "unlicensed" }, null],
		["Community Registered", { plan: "community" }, "community"],
		["PRO with community support", { plan: "pro" }, "community"],
		["PRO with no tier", { plan: "pro" }, null],
		["PRO with an unknown tier", { plan: "pro" }, "gold"],
		["Trial", { plan: "trial", trial: true }, "community"],
		[
			"Trial that reports a paid tier",
			{ plan: "pro", trial: true },
			"priority",
		],
		["Enterprise with no tier", { plan: "enterprise" }, null],
		["nothing known", undefined, undefined],
	])("locks %s", (_name, entitlements, tier) => {
		expect(supportAccess(entitlements, tier).open).toBe(false);
	});

	it.each([
		["Standard", { plan: "pro" }, "standard", YEARLY],
		["Priority", { plan: "pro" }, "priority", UNLIMITED],
		["MSP", { plan: "msp" }, "priority", UNLIMITED],
		["MSP with no tier", { plan: "msp" }, null, UNLIMITED],
		[
			"Cloud Free, which reports tier community",
			{ cloud: true, plan: "cloud_free" },
			"community",
			"Your plan includes 6 support requests a year, answered on a best-effort basis.",
		],
		["Cloud paid", { cloud: true, plan: "cloud_paid" }, "standard", UNLIMITED],
		[
			"Cloud with an unknown plan",
			{ cloud: true, plan: "other" },
			"community",
			"Your plan includes support requests.",
		],
		[
			"Cloud with no plan",
			{ cloud: true },
			null,
			"Your plan includes support requests.",
		],
	])("opens %s", (_name, entitlements, tier, text) => {
		const access = supportAccess(entitlements, tier);
		expect(access.open).toBe(true);
		expect(supportAllowanceText(access)).toBe(text);
	});
});

describe("supportPlanLabel", () => {
	it("offers plans to Community and an add-on to a paid licence", () => {
		expect(supportPlanLabel({ state: "unlicensed" })).toBe("See support plans");
		expect(supportPlanLabel({ plan: "community" })).toBe("See support plans");
		expect(supportPlanLabel({ plan: "pro" })).toBe("Add support");
	});
});

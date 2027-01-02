import { describe, expect, it } from "vitest";
import { editionBadge, planName } from "../../utils/edition";

describe("editionBadge", () => {
	it("never gives a Cloud licence the Community tone", () => {
		expect(
			editionBadge({ cloud: true, plan: "community", label: "Cloud Free" })
				.community,
		).toBe(false);
		expect(editionBadge({ cloud: false, plan: "community" }).community).toBe(
			true,
		);
		expect(editionBadge({ cloud: false, edition: "ce" }).community).toBe(true);
	});

	it("names the edition from the licence, falling back by plan", () => {
		expect(editionBadge({ edition: "ce" }).label).toBe("Community");
		expect(editionBadge({ edition: "pro" }).label).toBe("PRO");
		expect(editionBadge({ plan: "community" }).label).toBe(
			"Community Registered",
		);
		expect(editionBadge({ cloud: true, label: "Cloud Pro" }).label).toBe(
			"Cloud Pro",
		);
		expect(editionBadge({ cloud: true }).label).toBe("Cloud");
		expect(editionBadge(undefined)).toBeNull();
	});
});

describe("planName", () => {
	it.each([
		["pro", "PRO"],
		["msp", "MSP"],
		["enterprise", "Enterprise"],
		["custom", "custom"],
		[undefined, undefined],
	])("names %s", (plan, name) => {
		expect(planName(plan)).toBe(name);
	});
});

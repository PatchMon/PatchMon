import { describe, expect, it } from "vitest";
import { compactBadgeLabel, editionBadge } from "../../utils/edition";

describe("compactBadgeLabel", () => {
	it("abbreviates the Community labels and shortens the rest", () => {
		expect(compactBadgeLabel("Community")).toBe("CE");
		expect(compactBadgeLabel("Community Registered")).toBe("CR");
		expect(compactBadgeLabel("PRO")).toBe("PRO");
		expect(compactBadgeLabel("Cloud Pro")).toBe("Cloud");
		expect(compactBadgeLabel("Cloud")).toBe("Cloud");
		expect(compactBadgeLabel("Enterprise Cloud Unlimited")).toBe("ECU");
		expect(compactBadgeLabel("Charity")).toBe("Cha");
		expect(compactBadgeLabel("")).toBe("");
	});

	it("never returns more than five characters", () => {
		for (const label of [
			"Community",
			"Community Registered",
			"Cloud Pro",
			"Enterprise Cloud Unlimited",
			"Supercalifragilistic",
			"A B C D E F",
		]) {
			expect(compactBadgeLabel(label).length).toBeLessThanOrEqual(5);
		}
	});

	it("does not split emoji or other surrogate pairs", () => {
		expect(compactBadgeLabel("🚀Rocketship")).toBe("🚀Ro");
		expect(compactBadgeLabel("🚀launch 😀smile")).toBe("🚀😀");
		expect(compactBadgeLabel("🚀🚀🚀🚀🚀")).toBe("🚀🚀🚀🚀🚀");
		for (const label of ["🚀Rocketship", "🚀launch 😀smile"]) {
			expect(compactBadgeLabel(label).isWellFormed()).toBe(true);
		}
	});
});

describe("editionBadge tone", () => {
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
});

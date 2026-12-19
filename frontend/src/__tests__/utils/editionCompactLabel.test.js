import { describe, expect, it } from "vitest";
import { compactBadgeLabel } from "../../utils/edition";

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
});

import { render, screen } from "@testing-library/react";
import { Shield } from "lucide-react";
import { describe, expect, it } from "vitest";
import StatPill, { statTone } from "../../components/ui/StatPill";

const securityPill = (count) => (
	<StatPill
		icon={Shield}
		label="Security"
		value={String(count)}
		{...statTone(count > 0, "danger")}
	/>
);

describe("statTone", () => {
	it("keeps a zero or healthy value neutral", () => {
		expect(statTone(false)).toEqual({
			iconClass: "text-secondary-500 dark:text-secondary-300",
			valueClass: "text-secondary-900 dark:text-white",
		});
		expect(statTone(false, "danger")).toEqual(statTone(false));
	});

	it("uses amber by default and red only when asked", () => {
		expect(statTone(true).iconClass).toBe(
			"text-warning-600 dark:text-warning-400",
		);
		expect(statTone(true, "danger").valueClass).toBe(
			"text-danger-600 dark:text-danger-400",
		);
	});

	it("renders a security pill with no updates in the neutral colour", () => {
		render(securityPill(0));
		expect(screen.getByText("0")).toHaveClass("text-secondary-900");
		expect(screen.getByText("0").className).not.toMatch(/danger/);
	});

	it("renders a security pill with updates in red", () => {
		render(securityPill(3));
		expect(screen.getByText("3")).toHaveClass("text-danger-600");
	});
});

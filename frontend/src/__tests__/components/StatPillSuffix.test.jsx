import { render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import StatPill from "../../components/ui/StatPill";

describe("StatPill suffix on a narrow card", () => {
	beforeEach(() => {
		vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(30);
	});
	afterEach(() => vi.restoreAllMocks());

	it("hides a plain suffix that does not fit", () => {
		render(
			<StatPill label="Security Updates" value="0" suffix="1 not reported" />,
		);
		expect(screen.getByText("1 not reported").className).toBe("sr-only");
	});

	it("wraps a suffix that must stay visible instead of hiding it", () => {
		render(
			<StatPill
				label="Security Updates"
				value="0"
				suffix="1 not reported"
				keepSuffix
			/>,
		);
		expect(screen.getByText("1 not reported").className).not.toBe("sr-only");
	});
});

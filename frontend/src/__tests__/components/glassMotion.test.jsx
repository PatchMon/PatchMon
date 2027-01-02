import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import CountUp from "../../components/glass/CountUp";
import {
	easeOutCubic,
	parseCountTarget,
} from "../../components/glass/useCountUp";
import { measureIndicator } from "../../hooks/useSlidingIndicator";

describe("parseCountTarget", () => {
	it.each([
		[5, { number: 5, prefix: "", suffix: "", decimals: 0 }],
		[12.5, { number: 12.5, prefix: "", suffix: "", decimals: 1 }],
		["80.0%", { number: 80, prefix: "", suffix: "%", decimals: 1 }],
		["~28 hosts", { number: 28, prefix: "~", suffix: " hosts", decimals: 0 }],
		["0/1 hosts", { number: 0, prefix: "", suffix: "/1 hosts", decimals: 0 }],
	])("parses %s", (value, expected) => {
		expect(parseCountTarget(value)).toEqual(expected);
	});

	it.each([["1,234"], ["1.2.3"], ["n/a"], [null], [Number.NaN]])(
		"leaves %s static",
		(value) => {
			expect(parseCountTarget(value)).toBeNull();
		},
	);
});

describe("easeOutCubic", () => {
	it("starts at 0 and ends at 1", () => {
		expect(easeOutCubic(0)).toBe(0);
		expect(easeOutCubic(1)).toBe(1);
		expect(easeOutCubic(0.5)).toBeGreaterThan(0.5);
	});
});

describe("CountUp outside glass", () => {
	it("renders the value untouched", () => {
		render(
			<span data-testid="n">
				<CountUp value="80.0%" />
			</span>,
		);
		expect(screen.getByTestId("n").textContent).toBe("80.0%");
	});
});

describe("measureIndicator", () => {
	it("returns null without an active child", () => {
		const div = document.createElement("div");
		expect(measureIndicator(div, '[data-active="true"]')).toBeNull();
	});
});

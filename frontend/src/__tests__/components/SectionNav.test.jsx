import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import SectionNav, {
	pickActive,
	scrollLeftFor,
	withoutTab,
} from "../../components/policies/SectionNav";
import { sectionHasError } from "../../utils/policySettings";

const SECTIONS = [
	{ id: "s-schedule", label: "Schedule" },
	{ id: "s-reboots", label: "Reboots", error: true },
	{ id: "s-rings", label: "Rings and rollouts" },
];

describe("SectionNav", () => {
	it("lists every section, marks the current one and flags errors", () => {
		render(
			<SectionNav
				sections={SECTIONS}
				active="s-reboots"
				onSelect={() => {}}
				label="Policy sections"
			/>,
		);
		const nav = screen.getByRole("navigation", { name: "Policy sections" });
		expect(nav).toBeTruthy();
		const buttons = screen.getAllByRole("button");
		expect(buttons).toHaveLength(3);
		expect(buttons[1].getAttribute("aria-current")).toBe("true");
		expect(buttons[0].getAttribute("aria-current")).toBeNull();
		expect(buttons[1].textContent).toContain("has errors");
	});

	it("jumps to a section on click", async () => {
		const onSelect = vi.fn();
		render(
			<SectionNav
				sections={SECTIONS}
				active="s-schedule"
				onSelect={onSelect}
			/>,
		);
		await userEvent.click(
			screen.getByRole("button", { name: "Rings and rollouts" }),
		);
		expect(onSelect).toHaveBeenCalledWith("s-rings");
	});

	it("picks the last section whose top has passed the offset", () => {
		const positions = [
			{ id: "a", top: -400 },
			{ id: "b", top: 100 },
			{ id: "c", top: 600 },
		];
		expect(pickActive(positions, 140)).toBe("b");
		expect(pickActive(positions, 50)).toBe("a");
		expect(pickActive([{ id: "a", top: 300 }], 140)).toBe("a");
	});

	it("flags a section with a settings error", () => {
		const errors = { "reboot.wait_minutes": "must be between 0 and 1440" };
		expect(sectionHasError({ settings: "reboot" }, errors)).toBe(true);
		expect(sectionHasError({ settings: "schedule" }, errors)).toBe(false);
		expect(sectionHasError({}, errors)).toBe(false);
	});

	it("scrolls the strip only as far as needed to show the current pill", () => {
		const strip = { offsetLeft: 0, scrollLeft: 0, clientWidth: 300 };
		expect(scrollLeftFor(strip, { offsetLeft: 100, offsetWidth: 80 })).toBe(0);
		expect(scrollLeftFor(strip, { offsetLeft: 400, offsetWidth: 100 })).toBe(
			208,
		);
		expect(
			scrollLeftFor(
				{ ...strip, scrollLeft: 300 },
				{ offsetLeft: 50, offsetWidth: 60 },
			),
		).toBe(42);
	});
});

describe("withoutTab", () => {
	it("drops only the tab parameter", () => {
		expect(withoutTab("?tab=rings")).toBe("");
		expect(withoutTab("?tab=rings&host=h1")).toBe("?host=h1");
		expect(withoutTab("")).toBe("");
	});
});

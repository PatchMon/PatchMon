import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import MobileSelectAll from "../../components/ui/MobileSelectAll";

describe("MobileSelectAll", () => {
	it("shows the select label and calls onToggle", () => {
		const onToggle = vi.fn();
		render(
			<MobileSelectAll
				checked={false}
				onToggle={onToggle}
				label="Select all"
			/>,
		);
		const button = screen.getByRole("button", { name: "Select all" });
		expect(button.className).toContain("md:hidden");
		expect(button.className).toContain("min-h-[44px]");
		fireEvent.click(button);
		expect(onToggle).toHaveBeenCalledTimes(1);
	});

	it("shows the deselect label when checked", () => {
		render(
			<MobileSelectAll
				checked
				onToggle={() => {}}
				label="Select all"
				checkedLabel="Clear selection"
			/>,
		);
		expect(
			screen.getByRole("button", { name: "Clear selection" }),
		).toBeTruthy();
	});

	it.each([
		"pages/Packages.jsx",
		"pages/PackageDetail.jsx",
		"pages/Patching.jsx",
		"components/hosts/HostsGroupSection.jsx",
		"components/vulnerabilities/HostsTab.jsx",
	])("%s offers select all on mobile", (file) => {
		const source = readFileSync(resolve(__dirname, "../..", file), "utf8");
		expect(source).toContain("<MobileSelectAll");
	});
});

import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import PageStats from "../../components/layout/PageStats";
import { PageHeaderContext } from "../../contexts/PageHeaderContext";

describe("PageStats", () => {
	it("renders in place when there is no layout slot provider", () => {
		const { container } = render(
			<PageStats count={3}>
				<span>one</span>
			</PageStats>,
		);
		expect(container.querySelector("[data-page-stats]")).not.toBeNull();
		expect(screen.getByText("one")).toBeTruthy();
	});

	it("moves into the layout stats slot when one exists", () => {
		const slot = document.createElement("div");
		document.body.appendChild(slot);
		const { container } = render(
			<PageHeaderContext.Provider value={{ statsEl: slot }}>
				<PageStats count={4}>
					<span>pill</span>
				</PageStats>
			</PageHeaderContext.Provider>,
		);
		expect(container.querySelector("[data-page-stats]")).toBeNull();
		expect(slot.querySelector("[data-page-stats]")).not.toBeNull();
		expect(slot.textContent).toContain("pill");
		slot.remove();
	});

	it("renders nothing until the slot element exists", () => {
		const { container } = render(
			<PageHeaderContext.Provider value={{ statsEl: null }}>
				<PageStats count={2}>
					<span>pill</span>
				</PageStats>
			</PageHeaderContext.Provider>,
		);
		expect(container.textContent).toBe("");
	});
});

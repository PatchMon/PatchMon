import { act, render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import TableShell from "../../components/ui/TableShell";
import { toQueryString } from "../../utils/api";

const layout = (el, { scrollWidth, clientWidth, scrollLeft }) => {
	Object.defineProperty(el, "scrollWidth", {
		configurable: true,
		value: scrollWidth,
	});
	Object.defineProperty(el, "clientWidth", {
		configurable: true,
		value: clientWidth,
	});
	el.scrollLeft = scrollLeft;
};

const fades = (container) => ({
	start: container.querySelector('[data-scroll-fade="start"]'),
	end: container.querySelector('[data-scroll-fade="end"]'),
});

const flushFrame = () =>
	act(() => new Promise((resolve) => requestAnimationFrame(resolve)));

describe("TableShell", () => {
	it("frames a scrolling shell and shows a fade on each side with more content", async () => {
		const { container } = render(
			<TableShell className="hidden md:block">
				<table />
			</TableShell>,
		);
		const frame = container.firstChild;
		const shell = frame.querySelector(".table-shell");
		expect(frame).toHaveClass("table-frame", "hidden", "md:block");
		expect(shell.firstChild.tagName).toBe("TABLE");
		expect(fades(container).start).toHaveAttribute("data-visible", "false");
		expect(fades(container).end).toHaveAttribute("data-visible", "false");

		layout(shell, { scrollWidth: 1200, clientWidth: 600, scrollLeft: 0 });
		shell.dispatchEvent(new Event("scroll"));
		await flushFrame();
		expect(fades(container).start).toHaveAttribute("data-visible", "false");
		expect(fades(container).end).toHaveAttribute("data-visible", "true");

		layout(shell, { scrollWidth: 1200, clientWidth: 600, scrollLeft: 300 });
		shell.dispatchEvent(new Event("scroll"));
		await flushFrame();
		expect(fades(container).start).toHaveAttribute("data-visible", "true");
		expect(fades(container).end).toHaveAttribute("data-visible", "true");

		layout(shell, { scrollWidth: 1200, clientWidth: 600, scrollLeft: 600 });
		shell.dispatchEvent(new Event("scroll"));
		await flushFrame();
		expect(fades(container).start).toHaveAttribute("data-visible", "true");
		expect(fades(container).end).toHaveAttribute("data-visible", "false");
	});

	it("leaves scrolling to the outer container in flow mode", () => {
		const { container } = render(
			<TableShell flow className="border">
				<table />
			</TableShell>,
		);
		const shell = container.firstChild;
		expect(shell).toHaveClass("table-shell", "table-shell-flow", "border");
		expect(fades(container).start).toBeNull();
	});

	it("drops the height cap when unbounded", () => {
		const { container } = render(
			<TableShell unbounded>
				<table />
			</TableShell>,
		);
		expect(container.querySelector(".table-shell")).toHaveClass(
			"table-shell-unbounded",
		);
	});
});

describe("toQueryString", () => {
	it("repeats array values and skips missing ones", () => {
		expect(
			toQueryString({
				fOs: ["ubuntu", "~blank"],
				search: "web 1",
				q: undefined,
				limit: 50,
			}),
		).toBe("fOs=ubuntu&fOs=%7Eblank&search=web+1&limit=50");
	});
});

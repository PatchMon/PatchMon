import { act, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { describe, expect, it } from "vitest";
import CollapsibleSearch from "../../components/layout/CollapsibleSearch";

const Harness = ({ initial = "" }) => {
	const [value, setValue] = useState(initial);
	return (
		<CollapsibleSearch
			value={value}
			onChange={setValue}
			placeholder="Find things"
			label="Search things"
		/>
	);
};

const input = () => screen.getByPlaceholderText("Find things");
const button = () => screen.getByRole("button", { name: "Search things" });
const isCollapsed = () => input().parentElement.className.includes("md:hidden");

describe("CollapsibleSearch", () => {
	it("starts collapsed and expands and focuses on click", () => {
		render(<Harness />);
		expect(isCollapsed()).toBe(true);
		fireEvent.click(button());
		expect(isCollapsed()).toBe(false);
		expect(document.activeElement).toBe(input());
	});

	it("collapses on keyboard blur when empty", () => {
		render(<Harness />);
		fireEvent.click(button());
		fireEvent.blur(input());
		expect(isCollapsed()).toBe(true);
	});

	it("stays open on blur while it holds text", () => {
		render(<Harness />);
		fireEvent.click(button());
		fireEvent.change(input(), { target: { value: "abc" } });
		fireEvent.blur(input());
		expect(isCollapsed()).toBe(false);
	});

	it("defers collapse until pointerup when a pointer is held", () => {
		render(<Harness />);
		fireEvent.click(button());
		fireEvent.pointerDown(document.body);
		fireEvent.blur(input());
		expect(isCollapsed()).toBe(false);
		fireEvent.pointerUp(document.body);
		expect(isCollapsed()).toBe(true);
	});

	it("defers collapse until pointercancel", () => {
		render(<Harness />);
		fireEvent.click(button());
		fireEvent.pointerDown(document.body);
		fireEvent.blur(input());
		expect(isCollapsed()).toBe(false);
		fireEvent.pointerCancel(document.body);
		expect(isCollapsed()).toBe(true);
	});

	it("refocusing before pointerup cancels the deferred collapse", () => {
		render(<Harness />);
		fireEvent.click(button());
		fireEvent.pointerDown(document.body);
		fireEvent.blur(input());
		fireEvent.focus(input());
		fireEvent.pointerUp(document.body);
		expect(isCollapsed()).toBe(false);
	});

	it("Escape clears the value, collapses and focuses the button", () => {
		render(<Harness />);
		fireEvent.click(button());
		fireEvent.change(input(), { target: { value: "abc" } });
		fireEvent.keyDown(input(), { key: "Escape" });
		expect(input().value).toBe("");
		expect(isCollapsed()).toBe(true);
		expect(document.activeElement).toBe(button());
	});

	it("stays open when refocused after the text was deleted", () => {
		render(<Harness />);
		fireEvent.click(button());
		fireEvent.change(input(), { target: { value: "abc" } });
		fireEvent.change(input(), { target: { value: "" } });
		fireEvent.blur(input());
		expect(isCollapsed()).toBe(true);
		fireEvent.focus(input());
		expect(isCollapsed()).toBe(false);
	});

	it("starts expanded when a value is supplied", () => {
		render(<Harness initial="web" />);
		expect(isCollapsed()).toBe(false);
		expect(input().value).toBe("web");
	});

	it("removes deferred listeners on unmount", () => {
		const { unmount } = render(<Harness />);
		fireEvent.click(button());
		fireEvent.pointerDown(document.body);
		fireEvent.blur(input());
		unmount();
		expect(() => act(() => fireEvent.pointerUp(document.body))).not.toThrow();
	});
});

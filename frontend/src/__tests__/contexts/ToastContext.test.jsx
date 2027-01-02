import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ToastProvider, useToast } from "../../contexts/ToastContext";

const Trigger = ({ type, message, args }) => {
	const toast = useToast();
	return (
		<button type="button" onClick={() => toast[type](message, ...args)}>
			show
		</button>
	);
};

const show = (type, message = "Saved", args = [0]) => {
	const view = render(
		<ToastProvider>
			<Trigger type={type} message={message} args={args} />
		</ToastProvider>,
	);
	act(() => {
		fireEvent.click(screen.getByRole("button", { name: "show" }));
	});
	return view;
};

describe("ToastProvider", () => {
	it("announces toasts in a status region that exists before any toast", () => {
		render(
			<ToastProvider>
				<span />
			</ToastProvider>,
		);
		expect(screen.getByRole("status")).toBeEmptyDOMElement();
		expect(screen.getByRole("status")).toHaveAttribute("aria-atomic", "false");
	});

	it("uses the theme surface and normal text colour, not a saturated block", () => {
		show("success");
		const toast = screen.getByText("Saved").closest("[data-toast-type]");
		expect(toast).toHaveClass("toast-surface");
		expect(toast.className).not.toMatch(/bg-(green|red|yellow|blue)-900/);
		expect(screen.getByText("Saved")).toHaveClass(
			"text-secondary-900",
			"dark:text-white",
		);
	});

	it.each([
		["success", "bg-success-500"],
		["error", "bg-danger-500"],
		["warning", "bg-warning-500"],
		["info", "bg-primary-500"],
	])("marks a %s toast with the semantic accent", (type, accent) => {
		show(type);
		const toast = screen.getByText("Saved").closest("[data-toast-type]");
		expect(toast.querySelector(`.${accent}`)).not.toBeNull();
		expect(toast.innerHTML).not.toMatch(/yellow/);
	});

	it("names the close button and removes the toast", () => {
		show("error", "Failed to save");
		expect(screen.getByRole("button", { name: "Dismiss" })).toHaveClass(
			"min-h-[44px]",
			"min-w-[44px]",
		);
		fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
		expect(screen.queryByText("Failed to save")).toBeNull();
	});

	describe("timers", () => {
		afterEach(() => {
			vi.useRealTimers();
		});

		it("removes a toast after five seconds unless told otherwise", () => {
			vi.useFakeTimers();
			show("info", "Saved", []);
			act(() => vi.advanceTimersByTime(4999));
			expect(screen.getByText("Saved")).toBeInTheDocument();
			act(() => vi.advanceTimersByTime(1));
			expect(screen.queryByText("Saved")).toBeNull();
		});

		it("does not restart the time of a toast when another one arrives", () => {
			vi.useFakeTimers();
			show("info", "Saved", [5000]);
			act(() => vi.advanceTimersByTime(3000));
			fireEvent.click(screen.getByRole("button", { name: "show" }));
			expect(screen.getAllByText("Saved")).toHaveLength(2);
			act(() => vi.advanceTimersByTime(2000));
			expect(screen.getAllByText("Saved")).toHaveLength(1);
		});

		it("leaves no timer behind when the page goes away", () => {
			vi.useFakeTimers();
			const { unmount } = show("info", "Saved", [5000]);
			expect(vi.getTimerCount()).toBe(1);
			unmount();
			expect(vi.getTimerCount()).toBe(0);
		});

		it("leaves no timer behind when a toast is closed by hand", () => {
			vi.useFakeTimers();
			show("info", "Saved", [5000]);
			fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
			expect(vi.getTimerCount()).toBe(0);
		});
	});
});

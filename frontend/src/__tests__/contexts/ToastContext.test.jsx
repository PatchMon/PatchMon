import { act, fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ToastProvider, useToast } from "../../contexts/ToastContext";

const Trigger = ({ type, message }) => {
	const toast = useToast();
	return (
		<button type="button" onClick={() => toast[type](message, 0)}>
			show
		</button>
	);
};

const show = (type, message = "Saved") => {
	render(
		<ToastProvider>
			<Trigger type={type} message={message} />
		</ToastProvider>,
	);
	act(() => {
		fireEvent.click(screen.getByRole("button", { name: "show" }));
	});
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
});

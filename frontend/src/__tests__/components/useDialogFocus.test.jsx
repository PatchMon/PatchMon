import { fireEvent, render, screen } from "@testing-library/react";
import { useRef } from "react";
import { createPortal } from "react-dom";
import { describe, expect, it, vi } from "vitest";
import { useDialogFocus } from "../../components/ui/useDialogFocus";

const Outer = ({ onClose, withInitial = false }) => {
	const panelRef = useRef(null);
	const nameRef = useRef(null);
	useDialogFocus(panelRef, {
		isOpen: true,
		onClose,
		initialFocusRef: withInitial ? nameRef : undefined,
	});
	return createPortal(
		<div ref={panelRef} role="dialog" aria-modal="true" aria-label="Outer">
			<button type="button">First</button>
			<input ref={nameRef} aria-label="Username" />
			<button type="button">Last</button>
		</div>,
		document.body,
	);
};

const Confirm = ({ onCancel }) =>
	createPortal(
		<div
			role="dialog"
			aria-modal="true"
			aria-label="Confirm"
			onKeyDown={(e) => e.key === "Escape" && onCancel()}
		>
			<button type="button">Cancel</button>
			<button type="button">Delete</button>
		</div>,
		document.body,
	);

const Form = ({ withField = true }) => {
	const panelRef = useRef(null);
	useDialogFocus(panelRef, { isOpen: true, onClose: () => {} });
	return createPortal(
		<div ref={panelRef} role="dialog" aria-modal="true" aria-label="Form">
			<button type="button" aria-label="Close">
				X
			</button>
			<button type="button">Linux</button>
			{withField && <input aria-label="Name" />}
		</div>,
		document.body,
	);
};

describe("useDialogFocus", () => {
	it("focuses the first field rather than the close button", () => {
		render(<Form />);
		expect(screen.getByRole("textbox", { name: "Name" })).toHaveFocus();
	});

	it("skips the close button when the dialog has no field", () => {
		render(<Form withField={false} />);
		expect(screen.getByRole("button", { name: "Linux" })).toHaveFocus();
	});

	it("focuses the initialFocusRef element when given", () => {
		render(<Outer onClose={() => {}} withInitial />);
		expect(screen.getByRole("textbox", { name: "Username" })).toHaveFocus();
	});

	it("closes on Escape and traps Tab when it is the only dialog", () => {
		const onClose = vi.fn();
		render(<Outer onClose={onClose} />);
		const last = screen.getByRole("button", { name: "Last" });
		last.focus();
		fireEvent.keyDown(last, { key: "Tab" });
		expect(screen.getByRole("button", { name: "First" })).toHaveFocus();
		fireEvent.keyDown(document.activeElement, { key: "Escape" });
		expect(onClose).toHaveBeenCalledTimes(1);
	});

	it("leaves Escape and Tab to a confirm opened on top of it", () => {
		const onClose = vi.fn();
		const onCancel = vi.fn();
		render(
			<>
				<Outer onClose={onClose} />
				<Confirm onCancel={onCancel} />
			</>,
		);
		const del = screen.getByRole("button", { name: "Delete" });
		del.focus();
		fireEvent.keyDown(del, { key: "Escape" });
		expect(onCancel).toHaveBeenCalledTimes(1);
		expect(onClose).not.toHaveBeenCalled();
		fireEvent.keyDown(del, { key: "Tab" });
		expect(del).toHaveFocus();
	});
});

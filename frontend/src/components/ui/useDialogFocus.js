import { useEffect, useRef } from "react";

const DIALOG = '[role="dialog"], [role="alertdialog"]';
const MODAL_DIALOG =
	'[role="dialog"][aria-modal="true"], [role="alertdialog"][aria-modal="true"]';

const FOCUSABLE =
	'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

const FIELD =
	'input:not([disabled]):not([readonly]):not([type="hidden"]):not([type="checkbox"]):not([type="radio"]):not([type="button"]):not([type="submit"]):not([type="reset"]), textarea:not([disabled]):not([readonly]), select:not([disabled])';

const isCloseControl = (el) =>
	el.hasAttribute("data-dialog-close") ||
	/^(close|dismiss)\b/i.test(el.getAttribute("aria-label") ?? "");

const initialTarget = (panel) => {
	if (!panel) return null;
	const all = [...panel.querySelectorAll(FOCUSABLE)];
	const laidOut = all.filter((el) => el.getClientRects().length > 0);
	const items = laidOut.length ? laidOut : all;
	const field = items.find((el) => el.matches(FIELD));
	if (field) return field;
	return items.find((el) => !isCloseControl(el)) ?? items[0] ?? null;
};

export const useDialogFocus = (
	panelRef,
	{ isOpen, onClose, initialFocusRef },
) => {
	const onCloseRef = useRef(onClose);
	onCloseRef.current = onClose;

	useEffect(() => {
		if (!isOpen) return undefined;
		const previous = document.activeElement;
		const target = initialFocusRef?.current ?? initialTarget(panelRef.current);
		target?.focus();

		const onKeyDown = (e) => {
			const panel = panelRef.current;
			if (!panel || (e.key !== "Escape" && e.key !== "Tab")) return;
			const self = panel.closest(DIALOG) ?? panel;
			const dialogs = document.querySelectorAll(MODAL_DIALOG);
			const topmost = dialogs[dialogs.length - 1];
			if (topmost && topmost !== self && !self.contains(topmost)) return;
			const owner =
				e.target instanceof Element ? e.target.closest(DIALOG) : null;
			if (owner && owner !== self && !self.contains(owner)) return;
			if (e.key === "Escape") {
				e.preventDefault();
				onCloseRef.current();
				return;
			}
			if (e.key !== "Tab") return;
			const items = panel.querySelectorAll(FOCUSABLE);
			if (!items.length) return;
			const first = items[0];
			const last = items[items.length - 1];
			if (!panel.contains(document.activeElement)) {
				e.preventDefault();
				first.focus();
			} else if (e.shiftKey && document.activeElement === first) {
				e.preventDefault();
				last.focus();
			} else if (!e.shiftKey && document.activeElement === last) {
				e.preventDefault();
				first.focus();
			}
		};
		document.addEventListener("keydown", onKeyDown);
		return () => {
			document.removeEventListener("keydown", onKeyDown);
			if (previous instanceof HTMLElement && document.contains(previous)) {
				previous.focus();
			}
		};
	}, [isOpen, panelRef, initialFocusRef]);
};

import { useEffect, useRef } from "react";

const DIALOG = '[role="dialog"], [role="alertdialog"]';
const MODAL_DIALOG =
	'[role="dialog"][aria-modal="true"], [role="alertdialog"][aria-modal="true"]';

const FOCUSABLE =
	'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

export const useDialogFocus = (
	panelRef,
	{ isOpen, onClose, initialFocusRef },
) => {
	const onCloseRef = useRef(onClose);
	onCloseRef.current = onClose;

	useEffect(() => {
		if (!isOpen) return undefined;
		const previous = document.activeElement;
		const target =
			initialFocusRef?.current ?? panelRef.current?.querySelector(FOCUSABLE);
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

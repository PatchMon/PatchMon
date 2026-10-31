import { useEffect, useRef } from "react";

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
			if (e.key === "Escape") {
				e.preventDefault();
				onCloseRef.current();
				return;
			}
			if (e.key !== "Tab") return;
			const items = panelRef.current?.querySelectorAll(FOCUSABLE);
			if (!items?.length) return;
			const first = items[0];
			const last = items[items.length - 1];
			if (!panelRef.current.contains(document.activeElement)) {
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

import { X } from "lucide-react";
import { useEffect, useRef } from "react";
import { createPortal } from "react-dom";

const DIALOG = '[role="dialog"], [aria-modal="true"]';

const isModalOpen = () =>
	[...document.querySelectorAll(`${DIALOG}, .fixed.inset-0`)].some((el) => {
		const cs = getComputedStyle(el);
		if (cs.display === "none" || cs.visibility === "hidden") return false;
		if (el.matches(DIALOG)) return true;
		return (
			el.getClientRects().length > 0 &&
			cs.pointerEvents !== "none" &&
			Number.parseInt(cs.zIndex, 10) >= 50
		);
	});

const isEditable = (el) =>
	el instanceof HTMLElement &&
	(el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName));

const BulkActionBar = ({
	open,
	summary,
	onClear,
	clearLabel = "Clear selection",
	label = "Bulk actions",
	spacer = true,
	children,
}) => {
	const onClearRef = useRef(onClear);
	onClearRef.current = onClear;

	useEffect(() => {
		if (!open) return undefined;
		const onKey = (e) => {
			if (e.key !== "Escape" || e.defaultPrevented) return;
			if (isEditable(e.target) || isModalOpen()) return;
			onClearRef.current?.();
		};
		document.addEventListener("keydown", onKey);
		return () => document.removeEventListener("keydown", onKey);
	}, [open]);

	return (
		<>
			<span aria-live="polite" className="sr-only">
				{open ? summary : ""}
			</span>
			{open && spacer && (
				<div aria-hidden="true" className="h-20 flex-shrink-0" />
			)}
			{open &&
				typeof document !== "undefined" &&
				createPortal(
					<section
						data-bulk-action-bar
						aria-label={label}
						className="fixed bottom-3 sm:bottom-6 inset-x-3 lg:left-[calc(var(--app-sidebar-w,0px)+0.75rem)] sm:mx-auto sm:w-fit z-40 flex flex-wrap items-center justify-center gap-2 lg:gap-1.5 2xl:gap-2 rounded-xl border border-secondary-200 dark:border-secondary-600 bg-white dark:bg-secondary-800 px-3 py-2 shadow-2xl"
					>
						<span
							aria-hidden="true"
							className="px-1 text-sm font-medium text-secondary-900 dark:text-white whitespace-nowrap"
						>
							{summary}
						</span>
						<span
							aria-hidden="true"
							className="hidden sm:block h-6 w-px bg-secondary-200 dark:bg-secondary-600"
						/>
						{children}
						<button
							type="button"
							onClick={onClear}
							aria-label={clearLabel}
							title={`${clearLabel} (Esc)`}
							className="inline-flex items-center justify-center gap-1 rounded-md px-2 min-h-[44px] sm:min-h-[36px] text-sm text-secondary-600 hover:text-secondary-900 hover:bg-secondary-100 dark:text-secondary-300 dark:hover:text-white dark:hover:bg-secondary-700"
						>
							<X className="h-4 w-4" />
							<span className="hidden sm:inline lg:hidden 2xl:inline">
								Clear
							</span>
						</button>
					</section>,
					document.body,
				)}
		</>
	);
};

export default BulkActionBar;

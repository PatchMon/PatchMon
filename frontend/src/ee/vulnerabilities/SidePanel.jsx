import { X } from "lucide-react";
import { useEffect, useId, useRef } from "react";
import ModalPortal from "../../components/ui/ModalPortal";
import { useDialogFocus } from "../../components/ui/useDialogFocus";
import { useThemeOptional } from "../../contexts/ThemeContext";

const typing = (el) =>
	el instanceof HTMLElement &&
	(el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName));

export const usePanelSteps = ({
	openKey,
	keys,
	page,
	pages,
	onPage,
	onOpen,
}) => {
	const latest = useRef(null);
	latest.current = { openKey, keys, page, pages, onPage, onOpen };
	const waiting = useRef(null);
	const keyList = keys.join("\n");

	// biome-ignore lint/correctness/useExhaustiveDependencies: runs when the rows of the page change
	useEffect(() => {
		const side = waiting.current;
		if (!side) return;
		waiting.current = null;
		const { keys: now, onOpen: open } = latest.current;
		const key = side === "first" ? now[0] : now.at(-1);
		if (key) open(key);
	}, [keyList]);

	useEffect(() => {
		if (!openKey) {
			waiting.current = null;
			return undefined;
		}
		const onKeyDown = (e) => {
			if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
			if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) return;
			if (typing(e.target)) return;
			const now = latest.current;
			const at = now.keys.indexOf(now.openKey);
			if (at < 0) return;
			e.preventDefault();
			const step = e.key === "ArrowDown" ? 1 : -1;
			const next = now.keys[at + step];
			if (next) {
				now.onOpen(next);
				return;
			}
			const page = now.page + step;
			if (page < 1 || page > now.pages) return;
			waiting.current = step > 0 ? "first" : "last";
			now.onPage(page);
		};
		document.addEventListener("keydown", onKeyDown);
		return () => document.removeEventListener("keydown", onKeyDown);
	}, [openKey]);
};

const WIDTHS = {
	normal: "sm:max-w-[30rem]",
	true: "sm:max-w-xl",
	max: "sm:max-w-5xl",
};

const SidePanel = ({
	title,
	badges,
	closeLabel,
	onClose,
	wide = false,
	children,
}) => {
	const titleId = useId();
	const isGlass = Boolean(useThemeOptional()?.isGlass);
	const panelRef = useRef(null);
	const closeRef = useRef(null);
	useDialogFocus(panelRef, {
		isOpen: true,
		onClose,
		initialFocusRef: closeRef,
	});

	return (
		<ModalPortal>
			<div className="fixed inset-0 z-[119] flex justify-end bg-black/20 dark:bg-black/40">
				<button
					type="button"
					className="fixed inset-0 cursor-default"
					aria-label={closeLabel}
					tabIndex={-1}
					onClick={onClose}
				/>
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					style={
						isGlass
							? { backgroundColor: "var(--glass-surface-solid)" }
							: undefined
					}
					className={`relative z-10 h-full w-full shadow-xl flex flex-col ${WIDTHS[wide] ?? WIDTHS.normal} ${isGlass ? "" : "bg-white dark:bg-secondary-800"}`}
				>
					<div className="px-4 sm:px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex items-start justify-between gap-3 flex-shrink-0">
						<div className="min-w-0">
							<h2
								id={titleId}
								className="text-lg font-medium text-secondary-900 dark:text-white [overflow-wrap:anywhere]"
							>
								{title}
							</h2>
							<div className="mt-2 flex flex-wrap items-center gap-2">
								{badges}
							</div>
						</div>
						<button
							ref={closeRef}
							type="button"
							onClick={onClose}
							aria-label="Close"
							className="p-2 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 min-h-[44px] min-w-[44px] flex items-center justify-center"
						>
							<X className="h-5 w-5" />
						</button>
					</div>
					<div className="flex-1 overflow-y-auto px-4 sm:px-6 py-4 space-y-5">
						{children}
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

export default SidePanel;

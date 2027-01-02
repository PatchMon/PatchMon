import { ChevronDown } from "lucide-react";
import {
	useCallback,
	useEffect,
	useId,
	useLayoutEffect,
	useRef,
	useState,
} from "react";
import { createPortal } from "react-dom";
import {
	anchorVertically,
	clampHorizontally,
} from "../../utils/popoverPosition";

const MENU_WIDTH = 256;
const ITEM_HEIGHT = 52;

const HostActionsMenu = ({ items }) => {
	const [position, setPosition] = useState(null);
	const triggerRef = useRef(null);
	const menuRef = useRef(null);
	const menuId = useId();
	const open = position !== null;
	const count = items.length;

	const place = useCallback(() => {
		const rect = triggerRef.current?.getBoundingClientRect();
		if (!rect) return;
		const { top, maxHeight } = anchorVertically(rect, count * ITEM_HEIGHT + 8);
		setPosition({
			top,
			maxHeight,
			left: clampHorizontally(rect.right - MENU_WIDTH, MENU_WIDTH),
		});
	}, [count]);

	const close = useCallback((returnFocus) => {
		setPosition(null);
		if (returnFocus) triggerRef.current?.focus();
	}, []);

	const menuItems = () => [
		...(menuRef.current?.querySelectorAll('[role="menuitem"]') ?? []),
	];

	useLayoutEffect(() => {
		if (open) menuRef.current?.querySelector('[role="menuitem"]')?.focus();
	}, [open]);

	useEffect(() => {
		if (!open) return undefined;
		const onPointerDown = (e) => {
			if (
				!menuRef.current?.contains(e.target) &&
				!triggerRef.current?.contains(e.target)
			)
				close(false);
		};
		document.addEventListener("pointerdown", onPointerDown);
		window.addEventListener("resize", place);
		window.addEventListener("scroll", place, true);
		return () => {
			document.removeEventListener("pointerdown", onPointerDown);
			window.removeEventListener("resize", place);
			window.removeEventListener("scroll", place, true);
		};
	}, [open, close, place]);

	const onKeyDown = (e) => {
		if (e.key === "Escape") {
			e.preventDefault();
			e.stopPropagation();
			close(true);
			return;
		}
		if (e.key === "Tab") {
			close(true);
			return;
		}
		const all = menuItems();
		const at = all.indexOf(document.activeElement);
		const next = {
			ArrowDown: (at + 1) % all.length,
			ArrowUp: (at - 1 + all.length) % all.length,
			Home: 0,
			End: all.length - 1,
		}[e.key];
		if (next === undefined) return;
		e.preventDefault();
		all[next]?.focus();
	};

	return (
		<>
			<button
				ref={triggerRef}
				type="button"
				aria-haspopup="menu"
				aria-expanded={open}
				aria-controls={open ? menuId : undefined}
				onClick={() => (open ? close(false) : place())}
				onKeyDown={(e) => {
					if (e.key !== "ArrowDown" || open) return;
					e.preventDefault();
					place();
				}}
				className="btn-outline gap-2 h-[38px] min-h-[44px] md:min-h-0 whitespace-nowrap"
			>
				Actions
				<ChevronDown className="h-4 w-4" aria-hidden="true" />
			</button>
			{open &&
				createPortal(
					<div
						ref={menuRef}
						id={menuId}
						role="menu"
						aria-label="Host actions"
						tabIndex={-1}
						onKeyDown={onKeyDown}
						style={{ ...position, width: MENU_WIDTH }}
						className="fixed z-[110] overflow-auto rounded-lg bg-white dark:bg-secondary-800 shadow-lg border border-secondary-200 dark:border-secondary-600 py-1"
					>
						{items.map(
							({
								id,
								label,
								icon: Icon,
								note,
								onSelect,
								disabled,
								spinning,
								danger,
							}) => (
								<button
									key={id}
									type="button"
									role="menuitem"
									tabIndex={-1}
									aria-disabled={disabled || undefined}
									onClick={() => {
										if (disabled) return;
										close(true);
										onSelect();
									}}
									className={`flex w-full items-start gap-3 px-3 py-2.5 min-h-[44px] text-left text-sm hover:bg-secondary-100 focus:bg-secondary-100 dark:hover:bg-secondary-700 dark:focus:bg-secondary-700 focus:outline-none ${
										danger
											? "border-t border-secondary-200 dark:border-secondary-600 text-danger-600 dark:text-danger-400"
											: "text-secondary-900 dark:text-white"
									} ${disabled ? "opacity-50 cursor-not-allowed" : ""}`}
								>
									<Icon
										className={`h-4 w-4 mt-0.5 flex-shrink-0 ${spinning ? "animate-spin" : ""}`}
										aria-hidden="true"
									/>
									<span className="min-w-0">
										<span className="block font-medium">{label}</span>
										{note && (
											<span className="block text-xs text-secondary-600 dark:text-secondary-300">
												{note}
											</span>
										)}
									</span>
								</button>
							),
						)}
					</div>,
					document.body,
				)}
		</>
	);
};

export default HostActionsMenu;

import { Keyboard, X } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import ModalPortal from "./ui/ModalPortal";
import { isOverlayOpen } from "./ui/overlayOpen";
import { useDialogFocus } from "./ui/useDialogFocus";

const PASSTHROUGH =
	'[data-shortcuts="off"], .xterm, [role="dialog"], [role="alertdialog"], [role="listbox"], [role="menu"], [role="menuitem"]';
const EDITABLE =
	'input, textarea, select, [contenteditable]:not([contenteditable="false"]), [role="textbox"], [role="combobox"], [role="searchbox"]';

export const sectionShortcuts = (navigation = []) =>
	navigation
		.flatMap((entry) => (entry?.items ? entry.items : [entry]))
		.filter((item) => item?.name && item?.href)
		.slice(0, 9)
		.map((item, i) => ({
			key: String(i + 1),
			name: item.name,
			href: item.href,
		}));

export const shortcutFromEvent = (e) => {
	if (e.defaultPrevented || e.isComposing || e.repeat) return null;
	if (e.metaKey || e.ctrlKey || e.altKey) return null;
	const target = e.target instanceof Element ? e.target : null;
	if (target?.closest(EDITABLE) || target?.closest(PASSTHROUGH)) return null;
	if (e.key === "?") return "?";
	if (e.shiftKey) return null;
	if (/^[1-9]$/.test(e.key)) return e.key;
	if (e.key.toLowerCase() === "r") return "r";
	return null;
};

const Kbd = ({ children }) => (
	<kbd className="inline-flex min-w-[1.75rem] items-center justify-center rounded border border-secondary-300 bg-secondary-50 px-1.5 py-0.5 font-mono text-xs text-secondary-800 dark:border-white/20 dark:bg-white/10 dark:text-white">
		{children}
	</kbd>
);

const ShortcutRow = ({ keys, children }) => (
	<li className="flex items-center justify-between gap-4 py-2">
		<span className="text-sm text-secondary-700 dark:text-white/90">
			{children}
		</span>
		<span className="flex flex-shrink-0 items-center gap-1">
			{keys.map((k) => (
				<Kbd key={k}>{k}</Kbd>
			))}
		</span>
	</li>
);

const ShortcutsDialog = ({ onClose, sections, canSearch, searchShortcut }) => {
	const panelRef = useRef(null);
	useDialogFocus(panelRef, { isOpen: true, onClose });
	return (
		<ModalPortal>
			<div className="fixed inset-0 z-[120] flex items-center justify-center bg-black/50 p-4">
				<button
					type="button"
					onClick={onClose}
					className="fixed inset-0 cursor-default"
					aria-label="Close keyboard shortcuts"
					tabIndex={-1}
				/>
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby="keyboard-shortcuts-title"
					className="relative z-10 flex max-h-[85vh] w-full max-w-lg flex-col rounded-lg bg-white shadow-xl dark:bg-secondary-800"
				>
					<div className="flex flex-shrink-0 items-center justify-between border-b border-secondary-200 px-6 py-4 dark:border-secondary-600">
						<h2
							id="keyboard-shortcuts-title"
							className="flex items-center gap-2 text-lg font-medium text-secondary-900 dark:text-white"
						>
							<Keyboard className="h-5 w-5 text-primary-600" />
							Keyboard shortcuts
						</h2>
						<button
							type="button"
							onClick={onClose}
							aria-label="Close"
							className="flex min-h-[44px] min-w-[44px] items-center justify-center rounded text-secondary-400 hover:bg-secondary-100 hover:text-secondary-600 dark:hover:bg-secondary-700 dark:hover:text-white md:min-h-0 md:min-w-0 md:p-1"
						>
							<X className="h-5 w-5" />
						</button>
					</div>
					<div className="flex-1 overflow-y-auto px-6 py-4">
						<h3 className="text-sm font-medium text-secondary-900 dark:text-white">
							Anywhere
						</h3>
						<ul className="divide-y divide-secondary-200 dark:divide-secondary-600">
							<ShortcutRow keys={["?"]}>Show this list</ShortcutRow>
							<ShortcutRow keys={["R"]}>
								Refresh the data on this page
							</ShortcutRow>
							{canSearch && (
								<ShortcutRow keys={[searchShortcut]}>Search</ShortcutRow>
							)}
							<ShortcutRow keys={["Esc"]}>
								Close a dialog or clear a selection
							</ShortcutRow>
						</ul>
						{sections.length > 0 && (
							<>
								<h3 className="mt-4 text-sm font-medium text-secondary-900 dark:text-white">
									Go to a section
								</h3>
								<p className="mt-1 text-xs text-secondary-500 dark:text-white/70">
									Numbers follow the order of the main sidebar menu.
								</p>
								<ul className="divide-y divide-secondary-200 dark:divide-secondary-600">
									{sections.map((s) => (
										<ShortcutRow key={s.key} keys={[s.key]}>
											{s.name}
										</ShortcutRow>
									))}
								</ul>
							</>
						)}
						<p className="mt-4 text-xs text-secondary-500 dark:text-white/70">
							Single-key shortcuts do nothing while you are typing in a field,
							while a dialog is open, in the SSH terminal, inside a menu or
							popover, or when Ctrl, Cmd or Alt is held.
						</p>
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

const KeyboardShortcuts = ({
	navigation,
	onRefresh,
	isRefreshing,
	canSearch,
	searchShortcut,
	open,
	onOpenChange,
}) => {
	const navigate = useNavigate();
	const [announcement, setAnnouncement] = useState("");
	const sections = sectionShortcuts(navigation);
	const latest = useRef({});
	const announceTimer = useRef(null);
	latest.current = {
		sections,
		onRefresh,
		isRefreshing,
		open,
		onOpenChange,
		navigate,
	};

	useEffect(() => {
		const onKeyDown = (e) => {
			const key = shortcutFromEvent(e);
			if (!key) return;
			const {
				sections,
				onRefresh,
				isRefreshing,
				open,
				onOpenChange,
				navigate,
			} = latest.current;
			if (open || isOverlayOpen()) return;
			if (key === "?") {
				e.preventDefault();
				onOpenChange(true);
				return;
			}
			if (key === "r") {
				e.preventDefault();
				if (isRefreshing) return;
				setAnnouncement("");
				onRefresh?.();
				clearTimeout(announceTimer.current);
				announceTimer.current = setTimeout(
					() => setAnnouncement("Refreshing this page"),
					0,
				);
				return;
			}
			const section = sections.find((s) => s.key === key);
			if (section) {
				e.preventDefault();
				navigate(section.href);
			}
		};
		document.addEventListener("keydown", onKeyDown);
		return () => {
			document.removeEventListener("keydown", onKeyDown);
			clearTimeout(announceTimer.current);
		};
	}, []);

	return (
		<>
			<p className="sr-only" aria-live="polite">
				{announcement}
			</p>
			{open && (
				<ShortcutsDialog
					onClose={() => onOpenChange(false)}
					sections={sections}
					canSearch={canSearch}
					searchShortcut={searchShortcut}
				/>
			)}
		</>
	);
};

export default KeyboardShortcuts;

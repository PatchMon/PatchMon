import { Check, ChevronDown, Edit2, X } from "lucide-react";
import {
	useCallback,
	useEffect,
	useLayoutEffect,
	useMemo,
	useRef,
	useState,
} from "react";
import { flushSync } from "react-dom";
import {
	buildGroupLabels,
	contrastTextColor,
	labelPillWidth,
	naturalRowWidth,
	resolveVisiblePills,
} from "../utils/groupPills";
import { anchorVertically, clampHorizontally } from "../utils/popoverPosition";
import GroupPills from "./GroupPills";
import Tooltip from "./ui/Tooltip";

// Roughly one option row, used only to decide whether the list would rather
// open upwards. The rendered height is capped by maxHeight either way.
const OPTION_HEIGHT = 36;
const LIST_PADDING = 8;
const MAX_LIST_HEIGHT = 240;
const MIN_DROPDOWN_WIDTH = 200;

const widthListeners = new WeakMap();
let sharedObserver = null;

const observeWidth = (el, callback) => {
	if (typeof ResizeObserver === "undefined") return () => {};
	if (!sharedObserver) {
		sharedObserver = new ResizeObserver((entries) => {
			flushSync(() => {
				for (const entry of entries) widthListeners.get(entry.target)?.();
			});
		});
	}
	const observer = sharedObserver;
	widthListeners.set(el, callback);
	observer.observe(el);
	return () => {
		widthListeners.delete(el);
		observer.unobserve(el);
	};
};

const NO_OPTIONS = [];
const groupCount = (n) => `${n} ${n === 1 ? "group" : "groups"}`;

const InlineMultiGroupEdit = ({
	value = [], // Array of group IDs
	onSave,
	onCancel,
	options: loadedOptions,
	className = "",
	disabled = false,
	compactWhenCrowded = false,
	oneLine = false,
}) => {
	const options = loadedOptions ?? NO_OPTIONS;
	const [isEditing, setIsEditing] = useState(false);
	const [selectedValues, setSelectedValues] = useState(value);
	const [isLoading, setIsLoading] = useState(false);
	const [error, setError] = useState("");
	const [isOpen, setIsOpen] = useState(false);
	const [dropdownPosition, setDropdownPosition] = useState({
		top: 0,
		left: 0,
		width: 0,
		maxHeight: 240,
	});
	const dropdownRef = useRef(null);
	const buttonRef = useRef(null);
	const areaRef = useRef(null);
	const rowRef = useRef(null);
	const [visibleDots, setVisibleDots] = useState(null);

	useEffect(() => {
		if (isEditing && dropdownRef.current) {
			dropdownRef.current.focus();
		}
	}, [isEditing]);

	useEffect(() => {
		setSelectedValues(value);
		// Force re-render when value changes
		if (!isEditing) {
			setIsOpen(false);
		}
	}, [value, isEditing]);

	// Calculate dropdown position
	const calculateDropdownPosition = useCallback(() => {
		if (!buttonRef.current) return;
		const rect = buttonRef.current.getBoundingClientRect();
		const width = Math.max(rect.width, MIN_DROPDOWN_WIDTH);
		const desiredHeight = Math.min(
			Math.max(options.length, 1) * OPTION_HEIGHT + LIST_PADDING,
			MAX_LIST_HEIGHT,
		);
		const { top, maxHeight } = anchorVertically(rect, desiredHeight);
		setDropdownPosition({
			top,
			left: clampHorizontally(rect.left, width),
			width,
			maxHeight,
		});
	}, [options.length]);

	// Close dropdown when clicking outside
	useLayoutEffect(() => {
		const handleClickOutside = (event) => {
			if (dropdownRef.current && !dropdownRef.current.contains(event.target)) {
				setIsOpen(false);
			}
		};

		if (isOpen) {
			calculateDropdownPosition();
			document.addEventListener("mousedown", handleClickOutside);
			window.addEventListener("resize", calculateDropdownPosition);
			// Capture phase so a scroll inside the table, not just the window,
			// keeps the dropdown pinned to its trigger.
			window.addEventListener("scroll", calculateDropdownPosition, true);
			return () => {
				document.removeEventListener("mousedown", handleClickOutside);
				window.removeEventListener("resize", calculateDropdownPosition);
				window.removeEventListener("scroll", calculateDropdownPosition, true);
			};
		}
	}, [isOpen, calculateDropdownPosition]);

	const handleEdit = () => {
		if (disabled) return;
		setIsEditing(true);
		setSelectedValues(value);
		setError("");
		// Automatically open dropdown when editing starts
		setTimeout(() => {
			setIsOpen(true);
		}, 0);
	};

	const handleCancel = () => {
		setIsEditing(false);
		setSelectedValues(value);
		setError("");
		setIsOpen(false);
		if (onCancel) onCancel();
	};

	const handleSave = async () => {
		if (disabled || isLoading) return;

		// Check if values actually changed
		const sortedCurrent = [...value].sort();
		const sortedSelected = [...selectedValues].sort();
		if (JSON.stringify(sortedCurrent) === JSON.stringify(sortedSelected)) {
			setIsEditing(false);
			setIsOpen(false);
			return;
		}

		setIsLoading(true);
		setError("");

		try {
			await onSave(selectedValues);
			setIsEditing(false);
			setIsOpen(false);
		} catch (err) {
			setError(err.message || "Failed to save");
		} finally {
			setIsLoading(false);
		}
	};

	const handleKeyDown = (e) => {
		if (e.key === "Enter") {
			e.preventDefault();
			handleSave();
		} else if (e.key === "Escape") {
			e.preventDefault();
			handleCancel();
		}
	};

	const toggleGroup = (groupId) => {
		setSelectedValues((prev) => {
			if (prev.includes(groupId)) {
				return prev.filter((id) => id !== groupId);
			} else {
				return [...prev, groupId];
			}
		});
	};

	const displayGroups = useMemo(() => {
		if (!value || value.length === 0) {
			return [];
		}
		return value
			.map((groupId) => options.find((opt) => opt.id === groupId))
			.filter(Boolean);
	}, [value, options]);

	const compactEnabled =
		compactWhenCrowded && !isEditing && displayGroups.length >= 2;
	const groupsKey = displayGroups.map((g) => `${g.id}:${g.name}`).join("|");
	const groupLabels = useMemo(
		() => buildGroupLabels(displayGroups.map((g) => g.name)),
		[displayGroups],
	);

	// biome-ignore lint/correctness/useExhaustiveDependencies: groupsKey re-measures when names change
	useLayoutEffect(() => {
		const area = areaRef.current;
		const row = rowRef.current;
		if (!compactEnabled || !area || !row) return undefined;
		let cancelled = false;
		const measure = () => {
			if (cancelled) return;
			setVisibleDots(
				resolveVisiblePills({
					widths: groupLabels.map(labelPillWidth),
					natural: naturalRowWidth(row),
					width: area.clientWidth,
				}),
			);
		};
		measure();
		document.fonts?.ready?.then(measure);
		const stop = observeWidth(area, measure);
		return () => {
			cancelled = true;
			stop();
		};
	}, [compactEnabled, groupsKey, groupLabels]);

	if (isEditing) {
		return (
			<div
				data-row-ignore
				className={`relative ${className}`}
				ref={dropdownRef}
			>
				<div className="flex items-center gap-2">
					<div className="relative flex-1">
						<button
							ref={buttonRef}
							type="button"
							onClick={() => setIsOpen(!isOpen)}
							onKeyDown={handleKeyDown}
							disabled={isLoading}
							className={`w-full px-3 py-1 text-sm border border-secondary-300 dark:border-secondary-600 rounded-md bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white focus:outline-none focus:ring-2 focus:ring-primary-500 focus:border-transparent flex items-center justify-between ${
								error ? "border-red-500" : ""
							} ${isLoading ? "opacity-50" : ""}`}
						>
							<span className="truncate">
								{selectedValues.length === 0
									? "Ungrouped"
									: selectedValues.length === 1
										? options.find((opt) => opt.id === selectedValues[0])
												?.name ||
											(loadedOptions ? "Unknown Group" : "1 group selected")
										: `${selectedValues.length} groups selected`}
							</span>
							<ChevronDown className="h-4 w-4 flex-shrink-0" />
						</button>

						{isOpen && (
							<div
								data-row-ignore
								className="fixed z-50 bg-white dark:bg-secondary-800 border border-secondary-300 dark:border-secondary-600 rounded-md shadow-lg overflow-auto"
								style={{
									top: `${dropdownPosition.top}px`,
									left: `${dropdownPosition.left}px`,
									width: `${dropdownPosition.width}px`,
									maxHeight: `${Math.min(dropdownPosition.maxHeight, MAX_LIST_HEIGHT)}px`,
								}}
							>
								<div className="py-1">
									{options.map((option) => (
										<label
											key={option.id}
											className="w-full px-3 py-2 text-left text-sm hover:bg-secondary-100 dark:hover:bg-secondary-700 flex items-center cursor-pointer"
										>
											<input
												type="checkbox"
												checked={selectedValues.includes(option.id)}
												onChange={() => toggleGroup(option.id)}
												className="mr-2 h-4 w-4 text-primary-600 focus:ring-primary-500 border-secondary-300 rounded"
											/>
											<span
												className="inline-flex items-center px-2.5 py-0.5 rounded-md text-xs font-medium text-white"
												style={{ backgroundColor: option.color }}
											>
												{option.name}
											</span>
										</label>
									))}
									{options.length === 0 && (
										<div className="px-3 py-2 text-sm text-secondary-500 dark:text-white">
											{!loadedOptions
												? "The groups are not loaded. The host keeps the ones it has."
												: "No groups available"}
										</div>
									)}
								</div>
							</div>
						)}
					</div>
					<button
						type="button"
						onClick={handleSave}
						disabled={isLoading}
						className="p-1 text-green-600 hover:text-green-700 hover:bg-green-50 dark:hover:bg-green-900/20 rounded transition-colors disabled:opacity-50 disabled:cursor-not-allowed"
						title="Save"
					>
						<Check className="h-4 w-4" />
					</button>
					<button
						type="button"
						onClick={handleCancel}
						disabled={isLoading}
						className="p-1 text-red-600 hover:text-red-700 hover:bg-red-50 dark:hover:bg-red-900/20 rounded transition-colors disabled:opacity-50 disabled:cursor-not-allowed"
						title="Cancel"
					>
						<X className="h-4 w-4" />
					</button>
				</div>
				{error && (
					<span className="text-xs text-red-600 dark:text-red-400 mt-1 block">
						{error}
					</span>
				)}
			</div>
		);
	}

	const dots = compactEnabled ? visibleDots : null;
	const hiddenNames =
		dots === null
			? ""
			: displayGroups
					.slice(dots)
					.map((g) => g.name)
					.join(", ");
	const hiddenLabel = `${displayGroups.length - (dots ?? 0)} more: ${hiddenNames}`;

	return (
		<div className={`flex items-center gap-1 group ${className}`}>
			{displayGroups.length === 0 ? (
				<span className="badge-secondary">
					{loadedOptions || !value?.length
						? "Ungrouped"
						: groupCount(value.length)}
				</span>
			) : oneLine ? (
				<GroupPills groups={displayGroups} />
			) : compactEnabled ? (
				<div
					ref={areaRef}
					data-group-layout={dots === null ? "text" : "dots"}
					className="min-w-0"
				>
					<div
						ref={rowRef}
						aria-hidden={dots === null ? undefined : true}
						className={
							dots === null
								? "flex items-center gap-1 flex-wrap"
								: "flex flex-wrap gap-1 invisible h-0 overflow-hidden"
						}
					>
						{displayGroups.map((group) => (
							<span
								key={group.id}
								data-group-pill
								className="inline-flex shrink-0 items-center whitespace-nowrap px-2.5 py-0.5 rounded-md text-xs font-medium text-white"
								style={{ backgroundColor: group.color }}
							>
								{group.name}
							</span>
						))}
					</div>
					{dots !== null && (
						<div className="flex w-0 min-w-full items-center gap-1 overflow-hidden">
							{displayGroups.slice(0, dots).map((group, index) => (
								<Tooltip key={group.id} content={group.name} variant="label">
									<span
										role="img"
										aria-label={group.name}
										data-group-label
										className="inline-flex h-5 shrink-0 items-center justify-center rounded-md text-[10px] font-semibold leading-none ring-1 ring-inset ring-black/20 dark:ring-white/30"
										style={{
											backgroundColor: group.color,
											color: contrastTextColor(group.color),
											width: `${labelPillWidth(groupLabels[index])}px`,
										}}
									>
										{groupLabels[index]}
									</span>
								</Tooltip>
							))}
							{dots < displayGroups.length && (
								<Tooltip content={hiddenNames} variant="label">
									<span
										role="img"
										aria-label={hiddenLabel}
										className="inline-flex h-5 w-[26px] shrink-0 items-center justify-center rounded-md bg-secondary-200 text-[10px] font-semibold leading-none text-secondary-700 ring-1 ring-inset ring-black/10 dark:bg-secondary-600 dark:text-white dark:ring-white/20"
									>
										+{displayGroups.length - dots}
									</span>
								</Tooltip>
							)}
						</div>
					)}
				</div>
			) : (
				<div className="flex items-center gap-1 flex-wrap">
					{displayGroups.map((group) => (
						<span
							key={group.id}
							className="inline-flex items-center px-2.5 py-0.5 rounded-md text-xs font-medium text-white"
							style={{ backgroundColor: group.color }}
						>
							{group.name}
						</span>
					))}
				</div>
			)}
			{!disabled && (
				<button
					type="button"
					onClick={handleEdit}
					className="p-1 text-secondary-400 hover:text-secondary-600 dark:hover:text-secondary-300 hover:bg-secondary-100 dark:hover:bg-secondary-700 rounded transition-colors opacity-0 group-hover:opacity-100 focus-visible:opacity-100"
					title="Edit groups"
				>
					<Edit2 className="h-3 w-3" />
				</button>
			)}
		</div>
	);
};

export default InlineMultiGroupEdit;

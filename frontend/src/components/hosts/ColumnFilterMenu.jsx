import { keepPreviousData, useQuery } from "@tanstack/react-query";
import {
	CheckSquare,
	Circle,
	CircleDot,
	Filter,
	RefreshCw,
	Search,
	Square,
} from "lucide-react";
import {
	useCallback,
	useEffect,
	useId,
	useMemo,
	useRef,
	useState,
} from "react";
import { createPortal } from "react-dom";
import { HOSTS_COLUMN_BLANK } from "../../hooks/useHostsUrlFilters";
import { hostFacetQuery } from "../../queries/pageQueries";
import {
	anchorVertically,
	clampHorizontally,
	contentLeftEdge,
} from "../../utils/popoverPosition";

const PANEL_WIDTH = 288;
const PANEL_HEIGHT = 380;
const SEARCH_DEBOUNCE_MS = 400;
const MAX_SELECTED = 50;
const MAX_TEXT = 200;
const SHORT_LIST = 12;

export const BLANK_LABEL = "(Blanks)";

const useDebounced = (value, delay) => {
	const [debounced, setDebounced] = useState(value);
	useEffect(() => {
		const timer = setTimeout(() => setDebounced(value), delay);
		return () => clearTimeout(timer);
	}, [value, delay]);
	return debounced;
};

const OptionButton = ({
	checked,
	radio,
	onClick,
	label,
	count,
	muted,
	disabled,
}) => {
	const Icon = radio
		? checked
			? CircleDot
			: Circle
		: checked
			? CheckSquare
			: Square;
	return (
		<button
			type="button"
			aria-pressed={checked}
			onClick={onClick}
			disabled={disabled}
			className="flex w-full items-center gap-2 disabled:cursor-not-allowed disabled:opacity-50 rounded-md px-2 min-h-[44px] sm:min-h-[32px] text-left text-sm text-secondary-900 dark:text-white hover:bg-secondary-100 dark:hover:bg-secondary-700 focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500"
		>
			<Icon
				className={`h-4 w-4 flex-shrink-0 ${checked ? "text-primary-600 dark:text-primary-400" : "text-secondary-400"}`}
			/>
			<span
				className={`flex-1 break-words ${muted ? "text-secondary-500 dark:text-secondary-400" : ""}`}
			>
				{label}
			</span>
			{count !== undefined && (
				<span className="text-xs tabular-nums text-secondary-500 dark:text-secondary-400">
					{count.toLocaleString()}
				</span>
			)}
		</button>
	);
};

const ListBody = ({
	config,
	facetParams,
	search,
	label,
	open,
	searchInputRef,
	setSearch,
}) => {
	const debouncedSearch = useDebounced(search.trim(), SEARCH_DEBOUNCE_MS);
	const otherFilters = useMemo(() => {
		const { [config.param]: _own, ...rest } = facetParams || {};
		return rest;
	}, [facetParams, config.param]);
	const facet = useQuery({
		...hostFacetQuery(config.facet, otherFilters, debouncedSearch),
		enabled: open && !config.options,
		placeholderData: keepPreviousData,
	});
	const { isFetching, isError } = facet;
	const data = config.options
		? {
				values: config.options.filter((o) =>
					config
						.labelFor(o.value)
						.toLowerCase()
						.includes(search.trim().toLowerCase()),
				),
			}
		: facet.data;

	const selected = config.selected || [];
	const selectedSet = new Set(selected);
	const toToken = (value) => (value === "" ? HOSTS_COLUMN_BLANK : value);
	const labelFor = (token) =>
		token === HOSTS_COLUMN_BLANK ? BLANK_LABEL : config.labelFor(token);

	const options = (data?.values || []).map((v) => ({
		token: toToken(v.value),
		count: v.count,
	}));
	const atLimit = selected.length >= MAX_SELECTED;
	const listed = new Set(options.map((o) => o.token));
	const missingSelected = selected
		.filter((token) => !listed.has(token))
		.map((token) => ({ token, count: 0 }));
	const all = [...missingSelected, ...options];

	const toggle = (token) => {
		const next = selectedSet.has(token)
			? selected.filter((t) => t !== token)
			: [...selected, token];
		config.onChange(next);
	};

	return (
		<>
			{!(config.options?.length <= SHORT_LIST) && (
				<div className="relative">
					<Search className="pointer-events-none absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-secondary-400" />
					<input
						ref={searchInputRef}
						type="search"
						value={search}
						onChange={(e) => setSearch(e.target.value)}
						maxLength={100}
						placeholder="Search values"
						aria-label={`Search ${label} values`}
						className="input pl-8 min-h-[44px] sm:min-h-0"
					/>
				</div>
			)}
			<fieldset
				aria-label={`${label} values`}
				className="min-h-0 min-w-0 flex-1 overflow-y-auto -mx-1 px-1"
			>
				{isFetching && !data ? (
					<div className="flex items-center gap-2 px-2 py-3 text-sm text-secondary-500 dark:text-secondary-400">
						<RefreshCw className="h-4 w-4 animate-spin" />
						Loading values
					</div>
				) : isError && !data ? (
					<p className="px-2 py-3 text-sm text-danger-600 dark:text-danger-400">
						Could not load values. Close and try again.
					</p>
				) : all.length === 0 ? (
					<p className="px-2 py-3 text-sm text-secondary-500 dark:text-secondary-400">
						No matching values
					</p>
				) : (
					all.map((o) => (
						<OptionButton
							key={o.token}
							checked={selectedSet.has(o.token)}
							disabled={atLimit && !selectedSet.has(o.token)}
							onClick={() => toggle(o.token)}
							label={labelFor(o.token)}
							count={o.count}
							muted={o.count === 0}
						/>
					))
				)}
			</fieldset>
			{atLimit && (
				<p className="text-xs text-secondary-500 dark:text-secondary-400">
					You can pick up to {MAX_SELECTED} values in one column.
				</p>
			)}
			{data?.truncated && (
				<p className="text-xs text-secondary-500 dark:text-secondary-400">
					Showing the {data.values.length} most common of{" "}
					{data.distinct.toLocaleString()} values. Search to find others.
				</p>
			)}
		</>
	);
};

const TextBody = ({ config, label, inputRef, discardRef, onSubmit }) => {
	const isBlank = config.value === HOSTS_COLUMN_BLANK;
	const [text, setText] = useState(isBlank ? "" : config.value || "");
	const onChangeRef = useRef(config.onChange);
	onChangeRef.current = config.onChange;
	const lastSent = useRef(isBlank ? "" : config.value || "");

	useEffect(() => {
		if (isBlank) return undefined;
		const timer = setTimeout(() => {
			const trimmed = text.trim();
			if (trimmed === lastSent.current) return;
			lastSent.current = trimmed;
			onChangeRef.current(trimmed);
		}, SEARCH_DEBOUNCE_MS);
		return () => clearTimeout(timer);
	}, [text, isBlank]);

	const pending = useRef({ text, isBlank });
	pending.current = { text, isBlank };
	useEffect(
		() => () => {
			const { text: latest, isBlank: blank } = pending.current;
			const trimmed = latest.trim();
			if (blank || discardRef.current || trimmed === lastSent.current) return;
			onChangeRef.current(trimmed);
		},
		[discardRef],
	);

	return (
		<>
			<div className="relative">
				<Search className="pointer-events-none absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-secondary-400" />
				<input
					ref={inputRef}
					type="search"
					value={text}
					disabled={isBlank}
					onChange={(e) => setText(e.target.value)}
					onKeyDown={(e) => {
						if (e.key === "Enter") {
							e.preventDefault();
							onSubmit();
						}
					}}
					maxLength={MAX_TEXT}
					placeholder={`${label} contains`}
					aria-label={`${label} contains`}
					className="input pl-8 min-h-[44px] sm:min-h-0 disabled:opacity-60"
				/>
			</div>
			{config.allowBlank && (
				<OptionButton
					checked={isBlank}
					onClick={() => {
						lastSent.current = "";
						setText("");
						config.onChange(isBlank ? "" : HOSTS_COLUMN_BLANK);
					}}
					label={`Only ${BLANK_LABEL.toLowerCase()}`}
				/>
			)}
		</>
	);
};

const ChoiceBody = ({ config, label, facetParams, open }) => {
	const otherFilters = useMemo(() => {
		const { [config.param]: _own, ...rest } = facetParams || {};
		return rest;
	}, [facetParams, config.param]);
	const { data } = useQuery({
		...hostFacetQuery(config.facet, otherFilters, ""),
		enabled: open && Boolean(config.facet),
		placeholderData: keepPreviousData,
	});
	const counts = data?.values
		? Object.fromEntries(data.values.map((v) => [v.value, v.count]))
		: null;
	return (
		<fieldset aria-label={`${label} options`} className="flex min-w-0 flex-col">
			{config.options.map((o) => (
				<OptionButton
					key={o.value}
					radio
					checked={config.value === o.value}
					onClick={() => config.onChange(o.value)}
					label={o.label}
					count={
						counts && o.value !== "all" ? (counts[o.value] ?? 0) : undefined
					}
					muted={counts && o.value !== "all" && !counts[o.value]}
				/>
			))}
		</fieldset>
	);
};

const ColumnFilterMenu = ({ label, config, facetParams }) => {
	const [open, setOpen] = useState(false);
	const [position, setPosition] = useState(null);
	const [search, setSearch] = useState("");
	const triggerRef = useRef(null);
	const panelRef = useRef(null);
	const inputRef = useRef(null);
	const focusedRef = useRef(false);
	const discardRef = useRef(false);
	const panelId = useId();

	const place = useCallback(() => {
		const trigger = triggerRef.current;
		if (!trigger) return;
		const rect = trigger.getBoundingClientRect();
		const { top, maxHeight } = anchorVertically(rect, PANEL_HEIGHT);
		const width = Math.min(PANEL_WIDTH, window.innerWidth - 16);
		setPosition({
			top,
			left: clampHorizontally(
				rect.right - width,
				width,
				contentLeftEdge(trigger),
			),
			width,
			maxHeight: Math.min(maxHeight, PANEL_HEIGHT),
		});
	}, []);

	const close = useCallback((returnFocus = true) => {
		setOpen(false);
		setSearch("");
		setPosition(null);
		focusedRef.current = false;
		if (returnFocus) triggerRef.current?.focus();
	}, []);

	useEffect(() => {
		if (!open) return undefined;
		place();
		const onPointer = (e) => {
			if (
				panelRef.current?.contains(e.target) ||
				triggerRef.current?.contains(e.target)
			) {
				return;
			}
			close(false);
		};
		const onKey = (e) => {
			if (e.key === "Escape") {
				e.preventDefault();
				e.stopPropagation();
				close();
				return;
			}
			if (e.key !== "Tab" || !panelRef.current) return;
			const focusable = [
				...panelRef.current.querySelectorAll(
					"button:not(:disabled), input:not(:disabled)",
				),
			];
			const edge = e.shiftKey ? focusable[0] : focusable.at(-1);
			if (document.activeElement === edge) {
				e.preventDefault();
				close();
			}
		};
		document.addEventListener("mousedown", onPointer);
		document.addEventListener("touchstart", onPointer);
		document.addEventListener("keydown", onKey, true);
		window.addEventListener("scroll", place, true);
		window.addEventListener("resize", place);
		return () => {
			document.removeEventListener("mousedown", onPointer);
			document.removeEventListener("touchstart", onPointer);
			document.removeEventListener("keydown", onKey, true);
			window.removeEventListener("scroll", place, true);
			window.removeEventListener("resize", place);
		};
	}, [open, place, close]);

	useEffect(() => {
		if (!open || !position || focusedRef.current) return;
		focusedRef.current = true;
		const target =
			inputRef.current ?? panelRef.current?.querySelector("button");
		target?.focus();
	}, [open, position]);

	const canClear = config.active;

	return (
		<>
			<button
				ref={triggerRef}
				type="button"
				onClick={() => {
					if (open) {
						close();
						return;
					}
					discardRef.current = false;
					setOpen(true);
				}}
				aria-label={
					config.active ? `Filter ${label} (active)` : `Filter ${label}`
				}
				aria-haspopup="dialog"
				aria-expanded={open}
				aria-controls={open ? panelId : undefined}
				data-column-filter={config.active ? "active" : "idle"}
				title={`Filter ${label}`}
				className={`th-filter inline-flex items-center justify-center rounded-md p-1 transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 ${
					config.active
						? "text-primary-600 dark:text-primary-300"
						: "text-secondary-400 dark:text-secondary-400"
				}`}
			>
				<Filter
					className="h-3.5 w-3.5"
					fill={config.active ? "currentColor" : "none"}
				/>
			</button>
			{open &&
				position &&
				createPortal(
					<div
						ref={panelRef}
						id={panelId}
						role="dialog"
						aria-label={`Filter ${label}`}
						className="fixed z-[110] flex flex-col gap-2 rounded-xl border border-secondary-200 dark:border-secondary-600 bg-white dark:bg-secondary-800 shadow-xl p-3 text-left font-normal"
						style={{
							top: position.top,
							left: position.left,
							width: position.width,
							maxHeight: position.maxHeight,
						}}
					>
						<p className="text-xs font-medium text-secondary-500 dark:text-secondary-300">
							Filter {label}
						</p>
						{config.kind === "list" && (
							<ListBody
								config={config}
								facetParams={facetParams}
								search={search}
								setSearch={setSearch}
								label={label}
								open={open}
								searchInputRef={inputRef}
							/>
						)}
						{config.kind === "text" && (
							<TextBody
								config={config}
								label={label}
								inputRef={inputRef}
								discardRef={discardRef}
								onSubmit={() => close()}
							/>
						)}
						{config.kind === "choice" && (
							<ChoiceBody
								config={config}
								label={label}
								facetParams={facetParams}
								open={open}
							/>
						)}
						<div className="flex items-center justify-between gap-2 border-t border-secondary-200 dark:border-secondary-600 pt-2">
							<button
								type="button"
								onClick={() => {
									discardRef.current = true;
									config.onClear();
									close();
								}}
								disabled={!canClear}
								className="btn-outline min-h-[44px] sm:min-h-0 px-3 py-1.5 text-sm disabled:opacity-50 disabled:cursor-not-allowed"
							>
								Clear
							</button>
							<button
								type="button"
								onClick={() => close()}
								className="btn-primary min-h-[44px] sm:min-h-0 px-3 py-1.5 text-sm"
							>
								Done
							</button>
						</div>
					</div>,
					document.body,
				)}
		</>
	);
};

export default ColumnFilterMenu;

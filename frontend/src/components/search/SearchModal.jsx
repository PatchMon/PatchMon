import { AlertTriangle, ArrowRight, RefreshCw, Search, X } from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import { searchAPI } from "../../utils/api";
import ModalPortal from "../ui/ModalPortal";
import { useDialogFocus } from "../ui/useDialogFocus";
import { flattenGroups, groupSearchResponse } from "./searchConfig";

const PER_CATEGORY = 10;
export const MIN_QUERY_LENGTH = 2;

const errorMessage = (error) =>
	error?.response?.status === 403
		? "You do not have permission to search."
		: "Search failed. Check your connection and try again.";

const SearchModal = ({ isOpen, onClose }) => {
	const [query, setQuery] = useState("");
	const [result, setResult] = useState({ query: "", groups: [] });
	const [error, setError] = useState(null);
	const [isLoading, setIsLoading] = useState(false);
	const [selectedIndex, setSelectedIndex] = useState(0);
	const panelRef = useRef(null);
	const inputRef = useRef(null);
	const listRef = useRef(null);
	const requestRef = useRef(0);
	const navigate = useNavigate();
	const baseId = useId();
	const listId = `${baseId}-list`;
	const optionId = (i) => `${baseId}-opt-${i}`;

	useDialogFocus(panelRef, { isOpen, onClose, initialFocusRef: inputRef });

	const trimmed = query.trim();
	const charCount = [...trimmed].length;
	const tooShort = charCount > 0 && charCount < MIN_QUERY_LENGTH;

	useEffect(() => {
		if (isOpen) return;
		setQuery("");
		setResult({ query: "", groups: [] });
		setError(null);
		setSelectedIndex(0);
	}, [isOpen]);

	useEffect(() => {
		if (!isOpen || [...trimmed].length < MIN_QUERY_LENGTH) {
			requestRef.current++;
			setResult({ query: "", groups: [] });
			setError(null);
			setIsLoading(false);
			return undefined;
		}
		const controller = new AbortController();
		const requestId = ++requestRef.current;
		const timer = setTimeout(async () => {
			setIsLoading(true);
			try {
				const res = await searchAPI.withTotals(trimmed, {
					limit: PER_CATEGORY,
					signal: controller.signal,
				});
				if (requestId !== requestRef.current) return;
				setResult({ query: trimmed, groups: groupSearchResponse(res.data) });
				setError(null);
				setSelectedIndex(0);
			} catch (err) {
				if (err.name === "AbortError" || err.name === "CanceledError") return;
				if (requestId === requestRef.current) {
					setResult({ query: trimmed, groups: [] });
					setError(errorMessage(err));
				}
			} finally {
				if (requestId === requestRef.current) setIsLoading(false);
			}
		}, 250);
		return () => {
			clearTimeout(timer);
			controller.abort();
		};
	}, [trimmed, isOpen]);

	const isFresh = result.query === trimmed && trimmed.length > 0;
	const groups = result.groups;
	const entries = useMemo(
		() => flattenGroups(groups, result.query),
		[groups, result.query],
	);
	const resultCount = groups.reduce((n, g) => n + g.items.length, 0);

	useEffect(() => {
		listRef.current
			?.querySelector(`[data-index="${selectedIndex}"]`)
			?.scrollIntoView?.({ block: "nearest" });
	}, [selectedIndex]);

	if (!isOpen) return null;

	const go = (entry) => {
		if (!entry || !isFresh) return;
		navigate(entry.to);
		onClose();
	};

	const handleKeyDown = (e) => {
		if (!entries.length || !isFresh) {
			if (e.key === "Enter") e.preventDefault();
			return;
		}
		if (e.key === "ArrowDown") {
			e.preventDefault();
			setSelectedIndex((i) => Math.min(i + 1, entries.length - 1));
		} else if (e.key === "ArrowUp") {
			e.preventDefault();
			setSelectedIndex((i) => Math.max(i - 1, 0));
		} else if (e.key === "Home" && e.ctrlKey) {
			e.preventDefault();
			setSelectedIndex(0);
		} else if (e.key === "End" && e.ctrlKey) {
			e.preventDefault();
			setSelectedIndex(entries.length - 1);
		} else if (e.key === "Enter") {
			e.preventDefault();
			go(entries[selectedIndex]);
		}
	};

	const optionClass = (selected) =>
		`flex w-full cursor-pointer items-center gap-3 px-4 py-2 text-left min-h-[44px] ${
			selected
				? "bg-primary-50 dark:bg-primary-900/30"
				: "hover:bg-secondary-50 dark:hover:bg-secondary-700"
		}`;

	const renderGroups = () => {
		let index = -1;
		return groups.map(({ config, items, total }) => {
			const Icon = config.icon;
			const headingId = `${baseId}-${config.type}`;
			return (
				// biome-ignore lint/a11y/useSemanticElements: listbox children must be option or group; fieldset is not allowed there
				<div key={config.type} role="group" aria-labelledby={headingId}>
					<div
						id={headingId}
						className="sticky top-0 z-10 flex items-center justify-between bg-secondary-50 px-4 py-1.5 text-xs font-semibold uppercase tracking-wider text-secondary-500 dark:bg-secondary-700 dark:text-white/80"
					>
						<span>{config.label}</span>
						<span className="font-medium normal-case tracking-normal">
							{items.length < total
								? `${items.length} of ${total}`
								: `${total}`}
						</span>
					</div>
					{items.map((item) => {
						index++;
						const i = index;
						const selected = i === selectedIndex;
						return (
							<div
								key={`${item.type}-${item.id}`}
								id={optionId(i)}
								data-index={i}
								role="option"
								aria-selected={selected}
								tabIndex={-1}
								onMouseMove={() => setSelectedIndex(i)}
								onClick={() => go(entries[i])}
								className={optionClass(selected)}
							>
								<Icon className={`h-4 w-4 flex-shrink-0 ${config.color}`} />
								<span className="flex-1 min-w-0">
									<span className="block text-sm font-medium text-secondary-900 dark:text-white truncate">
										{item.name}
									</span>
									{item.description && (
										<span className="block text-xs text-secondary-500 dark:text-white/70 truncate">
											{item.description}
										</span>
									)}
								</span>
							</div>
						);
					})}
					{(() => {
						index++;
						const i = index;
						const selected = i === selectedIndex;
						return (
							<div
								id={optionId(i)}
								data-index={i}
								role="option"
								aria-selected={selected}
								tabIndex={-1}
								onMouseMove={() => setSelectedIndex(i)}
								onClick={() => go(entries[i])}
								className={`${optionClass(selected)} text-sm font-medium text-primary-600 dark:text-primary-400`}
							>
								See all in {config.label} ({total})
								<ArrowRight className="h-4 w-4" />
							</div>
						);
					})()}
				</div>
			);
		});
	};

	let status;
	if (!trimmed) status = "Type at least 2 characters to search.";
	else if (tooShort)
		status = "Keep typing: search needs at least 2 characters.";
	else if (!isFresh || isLoading) status = "Searching...";
	else if (error) status = error;
	else if (!resultCount) status = `No results for "${trimmed}".`;
	else status = `${resultCount} result${resultCount === 1 ? "" : "s"}.`;

	const showList = isFresh && !error && resultCount > 0;

	return (
		<ModalPortal>
			<div className="fixed inset-0 z-[120] flex items-start justify-center bg-black/50 p-4 pt-[10vh]">
				<button
					type="button"
					className="fixed inset-0 cursor-default"
					onClick={onClose}
					aria-label="Close search"
					tabIndex={-1}
				/>
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-label="Search"
					className="relative z-10 flex w-full max-w-2xl max-h-[75vh] flex-col overflow-hidden rounded-lg bg-white shadow-xl dark:bg-secondary-800"
				>
					<div className="flex items-center gap-3 border-b border-secondary-200 px-4 dark:border-secondary-600">
						<Search className="h-5 w-5 flex-shrink-0 text-secondary-400" />
						<input
							ref={inputRef}
							type="text"
							role="combobox"
							aria-expanded={showList}
							aria-controls={showList ? listId : undefined}
							aria-autocomplete="list"
							aria-activedescendant={
								showList && entries[selectedIndex]
									? optionId(selectedIndex)
									: undefined
							}
							aria-label="Search"
							value={query}
							onChange={(e) => setQuery(e.target.value)}
							onKeyDown={handleKeyDown}
							placeholder="Search hosts, packages, repositories, groups, users and Docker"
							className="my-2 flex-1 min-w-0 rounded-md bg-transparent px-2 py-2 text-base text-secondary-900 placeholder-secondary-500 outline-none focus-visible:ring-2 focus-visible:ring-primary-500 dark:text-white dark:placeholder-secondary-400"
						/>
						{isLoading && (
							<RefreshCw className="h-4 w-4 flex-shrink-0 animate-spin text-secondary-400" />
						)}
						<button
							type="button"
							onClick={onClose}
							className="flex-shrink-0 rounded p-1 text-secondary-400 hover:bg-secondary-100 hover:text-secondary-600 dark:hover:bg-secondary-700 min-h-[44px] min-w-[44px] flex items-center justify-center"
							aria-label="Close search"
						>
							<X className="h-5 w-5" />
						</button>
					</div>
					<p className="sr-only" aria-live="polite">
						{status}
					</p>
					<div className="flex-1 overflow-y-auto">
						{showList ? (
							<div
								ref={listRef}
								id={listId}
								role="listbox"
								aria-label="Search results"
							>
								{renderGroups()}
							</div>
						) : (
							<div
								className={`flex items-center justify-center gap-2 px-4 py-8 text-center text-sm ${
									error
										? "text-danger-700 dark:text-danger-300"
										: "text-secondary-500 dark:text-white/70"
								}`}
							>
								{error && <AlertTriangle className="h-4 w-4 flex-shrink-0" />}
								{status}
							</div>
						)}
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

export default SearchModal;

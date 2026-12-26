import { RefreshCw, Search, X } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import ModalPortal from "./ModalPortal";
import { useDialogFocus } from "./useDialogFocus";

const PickerList = ({ label, name, options, selectedId, onSelect, busy }) => (
	<fieldset className="min-w-0">
		<legend className="mb-1 text-sm font-medium text-secondary-700 dark:text-secondary-200">
			{label}
		</legend>
		<div
			data-glass-table
			className="rounded-md border border-secondary-200 dark:border-secondary-600 divide-y divide-secondary-200 dark:divide-secondary-600"
		>
			{options.map((o) => (
				<label
					key={o.id}
					className={`flex items-start gap-3 px-3 py-2.5 min-h-[44px] cursor-pointer focus-within:ring-2 focus-within:ring-inset focus-within:ring-primary-500 ${
						selectedId === o.id
							? "bg-primary-50 dark:bg-primary-900/30"
							: "hover:bg-secondary-50 dark:hover:bg-secondary-700"
					}`}
				>
					<input
						type="radio"
						name={name}
						value={o.id}
						checked={selectedId === o.id}
						disabled={busy}
						onChange={() => onSelect(o)}
						className="mt-1 h-4 w-4 flex-shrink-0 text-primary-600 focus:outline-none focus:ring-0"
					/>
					<span className="min-w-0 flex-1">
						<span className="block text-sm font-medium text-secondary-900 dark:text-white [overflow-wrap:anywhere]">
							{o.title}
						</span>
						{o.detail && (
							<span className="block text-xs text-secondary-600 dark:text-secondary-300 [overflow-wrap:anywhere]">
								{o.detail}
							</span>
						)}
					</span>
				</label>
			))}
		</div>
	</fieldset>
);

const PickerDialog = ({
	title,
	icon: Icon,
	intro,
	searchLabel,
	term,
	onTermChange,
	results,
	suggested = [],
	suggestedLabel,
	resultsLabel,
	emptyText,
	confirmLabel,
	renderNote,
	noteBusy = false,
	onSelectionChange,
	onConfirm,
	onClose,
	busy = false,
	error,
}) => {
	const titleId = useId();
	const searchId = useId();
	const groupName = useId();
	const panelRef = useRef(null);
	const [search, setSearch] = useState("");
	const [selected, setSelected] = useState(null);
	const close = () => {
		if (!busy) onClose();
	};
	useDialogFocus(panelRef, { isOpen: true, onClose: close });

	useEffect(() => {
		const timer = setTimeout(() => onTermChange(search.trim()), 400);
		return () => clearTimeout(timer);
	}, [search, onTermChange]);

	const { options, more, isLoading, isFetching, loadError, retry } = results;
	const suggestions = term ? [] : suggested;
	const suggestedIds = new Set(suggestions.map((o) => o.id));
	const rest = options.filter((o) => !suggestedIds.has(o.id));
	const select = (option) => {
		setSelected(option);
		onSelectionChange?.(option);
	};

	return (
		<ModalPortal>
			<div className="fixed inset-0 bg-black/50 flex items-center justify-center z-[120] p-4">
				<button
					type="button"
					onClick={close}
					className="fixed inset-0 cursor-default"
					tabIndex={-1}
					aria-label="Close"
				/>
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-lg w-full relative z-10 max-h-[85vh] flex flex-col"
				>
					<div className="px-4 sm:px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex-shrink-0 flex items-center justify-between gap-3">
						<h3
							id={titleId}
							className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2 min-w-0"
						>
							<Icon className="h-5 w-5 flex-shrink-0 text-primary-600" />
							<span className="[overflow-wrap:anywhere]">{title}</span>
						</h3>
						<button
							type="button"
							onClick={close}
							aria-label="Close dialog"
							className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center"
						>
							<X className="h-5 w-5" />
						</button>
					</div>
					<div className="px-4 sm:px-6 py-4 flex-1 overflow-y-auto flex flex-col gap-4">
						<p className="text-sm text-secondary-700 dark:text-secondary-200">
							{intro}
						</p>
						<div className="relative">
							<label htmlFor={searchId} className="sr-only">
								{searchLabel}
							</label>
							<Search className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-secondary-400 dark:text-white" />
							<input
								id={searchId}
								type="search"
								value={search}
								onChange={(e) => setSearch(e.target.value)}
								placeholder={searchLabel}
								maxLength={100}
								className="input pl-10 min-h-[44px] md:min-h-0"
							/>
						</div>
						{suggestions.length > 0 && (
							<PickerList
								label={suggestedLabel}
								name={groupName}
								options={suggestions}
								selectedId={selected?.id}
								onSelect={select}
								busy={busy}
							/>
						)}
						<div aria-live="polite" aria-busy={isFetching}>
							{loadError ? (
								<div className="flex flex-wrap items-center gap-3 text-sm text-danger-700 dark:text-danger-300">
									{loadError}
									<button
										type="button"
										onClick={retry}
										className="btn-outline min-h-[44px] md:min-h-0"
									>
										Try again
									</button>
								</div>
							) : isLoading ? (
								<p className="flex items-center gap-2 text-sm text-secondary-600 dark:text-secondary-300">
									<RefreshCw className="h-4 w-4 animate-spin" />
									Loading
								</p>
							) : rest.length > 0 ? (
								<>
									<PickerList
										label={term ? "Search results" : resultsLabel}
										name={groupName}
										options={rest}
										selectedId={selected?.id}
										onSelect={select}
										busy={busy}
									/>
									{more && (
										<p className="mt-2 text-xs text-secondary-600 dark:text-secondary-300">
											Only the first {options.length} are shown. Search to find
											others.
										</p>
									)}
								</>
							) : suggestions.length === 0 ? (
								<p className="text-sm text-secondary-600 dark:text-secondary-300">
									{term ? "Nothing matches your search." : emptyText}
								</p>
							) : null}
						</div>
					</div>
					<div className="px-4 sm:px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex-shrink-0 flex flex-col gap-3">
						{selected && (
							<div className="text-sm text-secondary-700 dark:text-secondary-200">
								<p className="[overflow-wrap:anywhere]">
									Selected: <strong>{selected.title}</strong>
								</p>
								{renderNote?.(selected)}
							</div>
						)}
						{error && (
							<p
								role="alert"
								className="text-sm text-danger-700 dark:text-danger-300 [overflow-wrap:anywhere]"
							>
								{error}
							</p>
						)}
						<div className="flex justify-end gap-3">
							<button
								type="button"
								onClick={close}
								disabled={busy}
								className="btn-outline min-h-[44px] sm:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
							>
								Cancel
							</button>
							<button
								type="button"
								onClick={() => onConfirm(selected)}
								disabled={!selected || busy || noteBusy}
								className="btn-primary gap-2 min-h-[44px] sm:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
							>
								{busy && <RefreshCw className="h-4 w-4 animate-spin" />}
								{confirmLabel}
							</button>
						</div>
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

export default PickerDialog;

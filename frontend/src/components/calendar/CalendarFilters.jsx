import { X } from "lucide-react";
import { useId } from "react";
import Toggle from "../ui/Toggle";
import {
	CALENDAR_KINDS,
	CALENDAR_STATUSES,
	effectiveKinds,
	hiddenKey,
	hiddenLabel,
} from "./calendarModel";

const SELECT_CLASS =
	"w-full border border-secondary-300 dark:border-secondary-600 rounded-lg px-3 py-2.5 sm:py-2 text-sm focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white min-h-[44px] sm:min-h-0";

const HIDDEN_TYPE_LABEL = { policy: "Policy", kind: "Type", uid: "Event" };

const FilterSelect = ({ label, value, onChange, options, allLabel }) => {
	const id = useId();
	return (
		<div className="min-w-0 sm:w-48">
			<label
				htmlFor={id}
				className="block text-xs font-medium text-secondary-600 dark:text-secondary-300 mb-1"
			>
				{label}
			</label>
			<select
				id={id}
				value={value}
				onChange={(e) => onChange(e.target.value)}
				className={SELECT_CLASS}
			>
				<option value="">{allLabel}</option>
				{options.map((opt) => (
					<option key={opt.value} value={opt.value}>
						{opt.label}
					</option>
				))}
			</select>
		</div>
	);
};

const CalendarFilters = ({
	filters,
	onToggleKind,
	onChange,
	kindsAvailable,
	hostGroups,
	policies,
	hidden,
	onUnhide,
	showHidden,
	onShowHiddenChange,
	canClear,
	onClear,
}) => {
	const active = effectiveKinds(filters);
	const kinds = CALENDAR_KINDS.filter((k) => kindsAvailable.includes(k.id));

	return (
		<div className="flex flex-col gap-3">
			{kinds.length > 0 && (
				<fieldset>
					<legend className="sr-only">Event types</legend>
					<div className="flex flex-wrap gap-2">
						{kinds.map((kind) => {
							const on = active.includes(kind.id);
							return (
								<button
									key={kind.id}
									type="button"
									aria-pressed={on}
									onClick={() => onToggleKind(kind.id)}
									className={`inline-flex items-center gap-1.5 rounded-full border px-3 text-xs font-medium transition-colors min-h-[44px] sm:min-h-[32px] ${
										on
											? "border-secondary-300 bg-white text-secondary-900 dark:border-secondary-500 dark:bg-secondary-700 dark:text-white"
											: "border-dashed border-secondary-300 text-secondary-500 hover:text-secondary-800 dark:border-secondary-600 dark:text-secondary-400 dark:hover:text-white"
									}`}
								>
									<span
										className="inline-block h-2.5 w-2.5 rounded-full"
										style={{
											backgroundColor: on ? kind.color : "transparent",
											boxShadow: `inset 0 0 0 2px ${kind.color}`,
										}}
										aria-hidden="true"
									/>
									{kind.label}
								</button>
							);
						})}
					</div>
				</fieldset>
			)}
			<div className="flex flex-col sm:flex-row sm:flex-wrap sm:items-end gap-3">
				{hostGroups && (
					<FilterSelect
						label="Host group"
						value={filters.hostGroupId}
						onChange={(v) => onChange({ hostGroupId: v })}
						options={hostGroups}
						allLabel="All host groups"
					/>
				)}
				{policies && (
					<FilterSelect
						label="Policy"
						value={filters.policyId}
						onChange={(v) => onChange({ policyId: v })}
						options={policies}
						allLabel="All policies"
					/>
				)}
				<FilterSelect
					label="Status"
					value={filters.status}
					onChange={(v) => onChange({ status: v })}
					options={CALENDAR_STATUSES.map((s) => ({
						value: s.id,
						label: s.label,
					}))}
					allLabel="Any status"
				/>
				{canClear && (
					<button
						type="button"
						onClick={onClear}
						className="btn-outline min-h-[44px] sm:min-h-0 sm:h-[38px]"
					>
						Clear filters
					</button>
				)}
			</div>
			{hidden.length > 0 && (
				<div className="flex flex-col sm:flex-row sm:items-center gap-2 sm:gap-3 pt-3 border-t border-secondary-200 dark:border-secondary-600">
					<ul
						className="flex flex-wrap items-center gap-2"
						aria-label="Hidden items"
					>
						<li className="text-xs font-medium text-secondary-600 dark:text-secondary-300">
							Hidden:
						</li>
						{hidden.map((item) => {
							const label = hiddenLabel(item);
							return (
								<li key={hiddenKey(item)}>
									<span className="badge-secondary gap-1 pr-1">
										<span className="text-secondary-500 dark:text-secondary-300">
											{HIDDEN_TYPE_LABEL[item.type]}:
										</span>
										{label}
										<button
											type="button"
											onClick={() => onUnhide(item)}
											aria-label={`Show ${label} again`}
											className="ml-0.5 rounded p-0.5 hover:bg-secondary-200 dark:hover:bg-secondary-600 min-h-[28px] min-w-[28px] flex items-center justify-center"
										>
											<X className="h-3 w-3" />
										</button>
									</span>
								</li>
							);
						})}
					</ul>
					<Toggle
						size="sm"
						checked={showHidden}
						onChange={onShowHiddenChange}
						label="Show hidden"
						className="sm:ml-auto"
					/>
				</div>
			)}
		</div>
	);
};

export default CalendarFilters;

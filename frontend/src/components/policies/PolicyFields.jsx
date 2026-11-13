import { useId } from "react";
import SegmentedControl from "../ui/SegmentedControl";

export const CONTROL_CLASS =
	"w-full px-3 py-2 border rounded-md bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white text-sm focus:ring-2 focus:ring-primary-500 focus:border-primary-500 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed";

const borderClass = (error) =>
	error
		? "border-danger-500 dark:border-danger-400 focus:ring-danger-500"
		: "border-secondary-300 dark:border-secondary-600";

export const controlClass = (error) => `${CONTROL_CLASS} ${borderClass(error)}`;

export const SECTION_SCROLL_CLASS =
	"scroll-mt-[calc(var(--app-header-h,3.5rem)+4.5rem)] lg:scroll-mt-[calc(var(--app-header-h,3.5rem)+1rem)]";

const NOTE_CLASS = "mt-1 text-xs text-secondary-500 dark:text-secondary-300";

export const FieldError = ({ id, error }) =>
	error ? (
		<p id={id} className="mt-1 text-sm text-danger-600 dark:text-danger-400">
			{error}
		</p>
	) : null;

const Notes = ({ id, hint, help, error }) =>
	error ? null : (
		<>
			{hint && (
				<p id={`${id}-hint`} className={NOTE_CLASS}>
					{hint}
				</p>
			)}
			{help && (
				<p id={`${id}-help`} className={NOTE_CLASS}>
					{help}
				</p>
			)}
		</>
	);

const describedBy = (id, { hint, help, error }) =>
	error
		? `${id}-error`
		: [hint && `${id}-hint`, help && `${id}-help`].filter(Boolean).join(" ") ||
			undefined;

const isEmpty = (v) => v === undefined || v === null || v === "";

export const Field = ({ id, label, help, hint, error, children }) => (
	<div>
		<label
			htmlFor={id}
			className="block text-sm font-medium text-secondary-700 dark:text-white mb-1"
		>
			{label}
		</label>
		{children}
		<Notes id={id} hint={hint} help={help} error={error} />
		<FieldError id={`${id}-error`} error={error} />
	</div>
);

export const SelectField = ({
	label,
	value,
	options,
	onChange,
	inheritLabel,
	inheritHint,
	help,
	error,
	disabled,
}) => {
	const id = useId();
	const current = isEmpty(value) ? "" : String(value);
	const hint = isEmpty(value) ? inheritHint : null;
	return (
		<Field id={id} label={label} help={help} hint={hint} error={error}>
			<select
				id={id}
				value={current}
				disabled={disabled}
				aria-invalid={error ? true : undefined}
				aria-describedby={describedBy(id, { hint, help, error })}
				onChange={(e) => {
					const raw = e.target.value;
					if (raw === "") return onChange(undefined);
					const opt = options.find((o) => String(o.value) === raw);
					onChange(opt ? opt.value : raw);
				}}
				className={controlClass(error)}
			>
				{inheritLabel !== null && <option value="">{inheritLabel}</option>}
				{options.map((o) => (
					<option key={String(o.value)} value={String(o.value)}>
						{o.label}
					</option>
				))}
			</select>
		</Field>
	);
};

export const SegmentedField = ({
	label,
	value,
	options,
	onChange,
	inheritLabel,
	inheritHint,
	help,
	error,
	disabled,
	wide = false,
}) => {
	const id = useId();
	const choices =
		inheritLabel === null || inheritLabel === undefined
			? options
			: [{ value: undefined, label: inheritLabel, neutral: true }, ...options];
	const hint = value === undefined ? inheritHint : null;
	return (
		<div className={wide ? "md:col-span-2" : undefined}>
			<p
				id={`${id}-label`}
				className="block text-sm font-medium text-secondary-700 dark:text-white mb-1"
			>
				{label}
			</p>
			<SegmentedControl
				value={value}
				options={choices}
				onChange={onChange}
				disabled={disabled}
				ariaLabelledby={`${id}-label`}
				ariaDescribedby={describedBy(id, { hint, help, error })}
				invalid={Boolean(error)}
			/>
			<Notes id={id} hint={hint} help={help} error={error} />
			<FieldError id={`${id}-error`} error={error} />
		</div>
	);
};

export const ON_OFF = [
	{ value: true, label: "On" },
	{ value: false, label: "Off" },
];

export const TriStateField = (props) => (
	<SegmentedField {...props} options={props.options ?? ON_OFF} />
);

export const NumberField = ({
	label,
	value,
	onChange,
	min,
	max,
	placeholder,
	help,
	inheritHint,
	error,
	disabled,
	suffix,
}) => {
	const id = useId();
	const hint = isEmpty(value) ? inheritHint : null;
	return (
		<Field id={id} label={label} help={help} hint={hint} error={error}>
			<div className="flex items-center gap-2">
				<input
					id={id}
					type="number"
					inputMode="numeric"
					min={min}
					max={max}
					value={value ?? ""}
					placeholder={placeholder}
					disabled={disabled}
					aria-invalid={error ? true : undefined}
					aria-describedby={describedBy(id, { hint, help, error })}
					onChange={(e) => {
						const raw = e.target.value;
						if (raw === "") return onChange(undefined);
						const n = Number(raw);
						onChange(Number.isFinite(n) ? Math.trunc(n) : undefined);
					}}
					className={`${controlClass(error)} sm:max-w-[12rem]`}
				/>
				{suffix && (
					<span className="text-sm text-secondary-500 dark:text-secondary-300">
						{suffix}
					</span>
				)}
			</div>
		</Field>
	);
};

export const TimeField = ({
	label,
	value,
	onChange,
	help,
	inheritHint,
	error,
	disabled,
}) => {
	const id = useId();
	const hint = isEmpty(value) ? inheritHint : null;
	return (
		<Field id={id} label={label} help={help} hint={hint} error={error}>
			<input
				id={id}
				type="time"
				value={value ?? ""}
				disabled={disabled}
				aria-invalid={error ? true : undefined}
				aria-describedby={describedBy(id, { hint, help, error })}
				onChange={(e) => onChange(e.target.value || undefined)}
				className={`${controlClass(error)} sm:max-w-[12rem]`}
			/>
		</Field>
	);
};

const zoneList = () => {
	try {
		if (typeof Intl.supportedValuesOf === "function") {
			return Intl.supportedValuesOf("timeZone");
		}
	} catch {
		return [];
	}
	return [];
};

export const TimezoneField = ({
	label,
	value,
	onChange,
	inheritLabel,
	inheritHint,
	help,
	error,
	disabled,
}) => {
	const zones = zoneList();
	const options = ["UTC", ...zones.filter((z) => z !== "UTC")];
	if (value && !options.includes(value)) options.unshift(value);
	return (
		<SelectField
			label={label}
			value={value}
			onChange={onChange}
			inheritLabel={inheritLabel}
			inheritHint={inheritHint}
			help={help}
			error={error}
			disabled={disabled}
			options={options.map((z) => ({ value: z, label: z }))}
		/>
	);
};

export const SectionCard = ({ id, title, description, children }) => (
	<section
		id={id}
		aria-labelledby={id ? `${id}-title` : undefined}
		className={`card p-4 sm:p-6 ${SECTION_SCROLL_CLASS}`}
	>
		<h2
			id={id ? `${id}-title` : undefined}
			className="text-lg font-medium text-secondary-900 dark:text-white"
		>
			{title}
		</h2>
		{description && (
			<p className="mt-1 text-sm text-secondary-600 dark:text-secondary-300">
				{description}
			</p>
		)}
		<div className="mt-4 grid grid-cols-1 md:grid-cols-2 gap-x-6 gap-y-5">
			{children}
		</div>
	</section>
);

import { RefreshCw } from "lucide-react";
import { useId } from "react";

const SIZES = {
	sm: {
		track: "h-5 w-9",
		knob: "h-4 w-4",
		on: "translate-x-4",
		spinner: "h-2.5 w-2.5",
	},
	md: {
		track: "h-6 w-11",
		knob: "h-5 w-5",
		on: "translate-x-5",
		spinner: "h-3 w-3",
	},
};

const Toggle = ({
	checked,
	onChange,
	label,
	description,
	ariaLabel,
	ariaLabelledby,
	disabled = false,
	loading = false,
	size = "md",
	id,
	className = "",
}) => {
	const generatedId = useId();
	const switchId = id ?? `${generatedId}-switch`;
	const labelId = `${switchId}-label`;
	const descriptionId = `${switchId}-description`;
	const s = SIZES[size] ?? SIZES.md;
	const inactive = disabled || loading;

	const control = (
		<button
			type="button"
			id={switchId}
			role="switch"
			aria-checked={Boolean(checked)}
			aria-labelledby={label ? labelId : ariaLabelledby}
			aria-label={label || ariaLabelledby ? undefined : ariaLabel}
			aria-describedby={description ? descriptionId : undefined}
			aria-busy={loading || undefined}
			disabled={inactive}
			onClick={() => onChange?.(!checked)}
			className={`relative inline-flex ${s.track} flex-shrink-0 items-center rounded-md border-2 border-transparent transition-colors duration-200 ease-in-out motion-reduce:transition-none focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 focus-visible:ring-offset-2 dark:focus-visible:ring-offset-secondary-900 before:absolute before:-inset-[10px] before:content-[''] md:before:hidden ${
				checked
					? "bg-primary-600 dark:bg-primary-500"
					: "bg-secondary-200 dark:bg-secondary-600"
			} ${inactive ? "cursor-not-allowed opacity-50" : "cursor-pointer"}`}
		>
			<span
				aria-hidden="true"
				className={`pointer-events-none inline-flex ${s.knob} items-center justify-center rounded-md bg-white shadow ring-0 transition-transform duration-200 ease-in-out motion-reduce:transition-none ${
					checked ? s.on : "translate-x-0"
				}`}
			>
				{loading && (
					<RefreshCw
						className={`${s.spinner} animate-spin text-secondary-400`}
					/>
				)}
			</span>
		</button>
	);

	if (!label && !description) {
		return className ? <span className={className}>{control}</span> : control;
	}

	return (
		<div
			className={`flex min-h-[44px] items-center justify-between gap-3 md:min-h-0 ${className}`}
		>
			<div className="min-w-0">
				{label && (
					<label
						id={labelId}
						htmlFor={switchId}
						className="block text-sm font-medium text-secondary-900 dark:text-white"
					>
						{label}
					</label>
				)}
				{description && (
					<p
						id={descriptionId}
						className="text-xs text-secondary-500 dark:text-secondary-300"
					>
						{description}
					</p>
				)}
			</div>
			{control}
		</div>
	);
};

export default Toggle;
export { Toggle };

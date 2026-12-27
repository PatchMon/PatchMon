import { useId } from "react";

export const NAME_ERRORS = ["name_invalid", "name_taken"];

const NameField = ({ value, onChange, error, hint }) => {
	const id = useId();
	return (
		<div>
			<label htmlFor={id} className="label mb-1">
				Client name
			</label>
			<input
				id={id}
				type="text"
				autoComplete="off"
				maxLength={100}
				value={value}
				onChange={(event) => onChange(event.target.value)}
				aria-invalid={error ? true : undefined}
				aria-describedby={
					[hint && `${id}-hint`, error && `${id}-error`]
						.filter(Boolean)
						.join(" ") || undefined
				}
				className={`input ${
					error
						? "border-danger-500 focus:border-danger-500 focus:ring-danger-500"
						: ""
				}`}
			/>
			{hint && (
				<p
					id={`${id}-hint`}
					className="mt-1 text-sm text-secondary-500 dark:text-secondary-400"
				>
					{hint}
				</p>
			)}
			{error && (
				<p
					id={`${id}-error`}
					role="alert"
					className="mt-1 text-sm text-danger-600 dark:text-danger-400"
				>
					{error}
				</p>
			)}
		</div>
	);
};

export default NameField;

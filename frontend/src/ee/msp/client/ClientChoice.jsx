import { useId } from "react";

const ClientChoice = ({ legend, options, value, onChange }) => {
	const name = useId();
	return (
		<fieldset className="m-0 flex min-w-0 flex-col gap-2 border-0 p-0">
			<legend className="mb-2 text-sm font-medium text-secondary-900 dark:text-white">
				{legend}
			</legend>
			{options.map((option) => (
				<label
					key={option.value}
					className={`flex min-h-[44px] cursor-pointer items-start gap-3 rounded-md border px-3 py-2.5 has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-primary-500 ${
						value === option.value
							? "border-primary-500 bg-primary-50 dark:border-primary-400 dark:bg-primary-900/30"
							: "border-secondary-200 dark:border-secondary-600"
					}`}
				>
					<input
						type="radio"
						name={name}
						value={option.value}
						checked={value === option.value}
						onChange={() => onChange(option.value)}
						className="mt-0.5 h-4 w-4 flex-shrink-0 accent-primary-600 focus:outline-none"
					/>
					<span className="min-w-0 text-sm text-secondary-900 dark:text-white">
						{option.label}
						{option.hint && (
							<span className="mt-0.5 block text-xs text-secondary-600 dark:text-secondary-300">
								{option.hint}
							</span>
						)}
					</span>
				</label>
			))}
		</fieldset>
	);
};

export default ClientChoice;

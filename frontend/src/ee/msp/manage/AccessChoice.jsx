import { useId } from "react";
import { EXTERNAL, INTERNAL } from "./userAccess";

const KINDS = [
	{
		key: INTERNAL,
		name: "Internal",
		text: "Works for you. The role decides what they see and do on every host.",
	},
	{
		key: EXTERNAL,
		name: "External",
		text: "Works for one of your clients and sees only that client's hosts.",
	},
];

const AccessChoice = ({ value, onChange, focusRef, focusOn }) => {
	const group = useId();
	return (
		<fieldset className="m-0 min-w-0 border-0 p-0">
			<legend className="label mb-1">Who is this user?</legend>
			<div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
				{KINDS.map(({ key, name, text }) => (
					<label
						key={key}
						className={`flex cursor-pointer flex-col gap-1 rounded-lg border-2 p-3 has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-primary-500 has-[:focus-visible]:ring-offset-2 dark:has-[:focus-visible]:ring-offset-secondary-900 ${
							value === key
								? "border-primary-500 bg-primary-50 dark:bg-primary-900/30"
								: "border-secondary-300 dark:border-secondary-600"
						}`}
					>
						<span className="flex items-center gap-2 text-sm font-medium text-secondary-900 dark:text-white">
							<input
								ref={key === focusOn ? focusRef : undefined}
								type="radio"
								name={group}
								value={key}
								checked={value === key}
								onChange={() => onChange(key)}
								aria-label={name}
								aria-describedby={`${group}-${key}`}
								className="h-4 w-4 flex-shrink-0 accent-primary-600 focus:outline-none"
							/>
							{name}
						</span>
						<span
							id={`${group}-${key}`}
							className="text-xs text-secondary-600 dark:text-secondary-300"
						>
							{text}
						</span>
					</label>
				))}
			</div>
		</fieldset>
	);
};

export default AccessChoice;

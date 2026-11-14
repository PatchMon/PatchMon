import { Pencil } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { controlClass, FieldError } from "./PolicyFields";

const InlineText = ({
	value,
	onChange,
	editable,
	label,
	placeholder,
	multiline = false,
	maxLength,
	error,
	renderValue,
}) => {
	const [editing, setEditing] = useState(false);
	const [draft, setDraft] = useState(value ?? "");
	const field = useRef(null);
	const button = useRef(null);

	useEffect(() => {
		if (editing) field.current?.focus();
	}, [editing]);

	const start = () => {
		setDraft(value ?? "");
		setEditing(true);
	};
	const finish = (commit) => {
		if (commit && draft !== (value ?? "")) onChange(draft);
		setEditing(false);
		requestAnimationFrame(() => button.current?.focus());
	};
	const onKeyDown = (e) => {
		if (e.key === "Escape") {
			e.preventDefault();
			finish(false);
		} else if (e.key === "Enter" && (!multiline || e.metaKey || e.ctrlKey)) {
			e.preventDefault();
			finish(true);
		}
	};

	if (editing) {
		const Tag = multiline ? "textarea" : "input";
		return (
			<div className="w-full">
				<Tag
					ref={field}
					aria-label={label}
					value={draft}
					maxLength={maxLength}
					rows={multiline ? 2 : undefined}
					type={multiline ? undefined : "text"}
					placeholder={placeholder}
					onChange={(e) => setDraft(e.target.value)}
					onKeyDown={onKeyDown}
					onBlur={() => finish(true)}
					className={`${controlClass(error)} ${multiline ? "" : "text-lg font-semibold"}`}
				/>
				<p className="mt-1 text-xs text-secondary-500 dark:text-secondary-300">
					{multiline
						? "Ctrl or Cmd and Enter keeps it, Escape cancels."
						: "Enter keeps it, Escape cancels."}{" "}
					Save the policy to store it.
				</p>
			</div>
		);
	}

	return (
		<div className="min-w-0">
			<div className="flex min-w-0 items-start gap-1">
				{renderValue(value)}
				{editable && (
					<button
						ref={button}
						type="button"
						onClick={start}
						aria-label={`Edit ${label.toLowerCase()}`}
						className="flex-shrink-0 rounded p-1 text-secondary-400 hover:bg-secondary-100 hover:text-secondary-700 dark:hover:bg-secondary-700 dark:hover:text-white min-h-[44px] min-w-[44px] md:min-h-[32px] md:min-w-[32px] flex items-center justify-center"
					>
						<Pencil className="h-4 w-4" />
					</button>
				)}
			</div>
			<FieldError error={error} />
		</div>
	);
};

export default InlineText;

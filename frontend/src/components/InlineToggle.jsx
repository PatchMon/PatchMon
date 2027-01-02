import { useState } from "react";
import Toggle from "./ui/Toggle";

const InlineToggle = ({
	value,
	onSave,
	className = "",
	disabled = false,
	trueLabel = "Yes",
	falseLabel = "No",
	ariaLabel = "Toggle",
	showLabel = true,
}) => {
	const [isLoading, setIsLoading] = useState(false);
	const [error, setError] = useState("");

	const handleSave = async (newValue) => {
		if (disabled || isLoading) return;

		// Check if value actually changed
		if (newValue === value) {
			return;
		}

		setIsLoading(true);
		setError("");

		try {
			await onSave(newValue);
		} catch (err) {
			setError(err.message || "Failed to save");
		} finally {
			setIsLoading(false);
		}
	};

	const displayValue = (
		<span
			className={`text-sm font-medium ${
				value
					? "text-green-600 dark:text-green-400"
					: "text-red-600 dark:text-red-400"
			}`}
		>
			{value ? trueLabel : falseLabel}
		</span>
	);

	return (
		<div className={`flex items-center gap-2 group ${className}`}>
			{showLabel && displayValue}
			{!disabled && (
				<Toggle
					size="sm"
					checked={Boolean(value)}
					onChange={(next) => handleSave(next)}
					loading={isLoading}
					ariaLabel={ariaLabel}
				/>
			)}
			{error && (
				<span className="text-xs text-red-600 dark:text-red-400">{error}</span>
			)}
		</div>
	);
};

export default InlineToggle;

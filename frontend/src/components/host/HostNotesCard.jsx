import { useState } from "react";
import OverviewCard from "./OverviewCard";

const HostNotesCard = ({
	notes,
	onChange,
	onSave,
	saving,
	canManage,
	message,
	className,
}) => {
	const [open, setOpen] = useState(false);
	return (
		<OverviewCard
			title="Notes"
			className={className}
			bodyClassName="flex flex-col gap-2"
		>
			<textarea
				value={notes}
				onFocus={() => setOpen(true)}
				onChange={(e) => {
					setOpen(true);
					onChange(e.target.value);
				}}
				readOnly={!canManage}
				aria-label="Host notes"
				placeholder={
					canManage
						? "Add notes about this host, such as its purpose or special configuration"
						: "No notes"
				}
				className={`input w-full flex-1 resize-y ${open ? "min-h-[8rem]" : "min-h-[8rem] lg:min-h-[3.75rem]"}`}
				maxLength={1000}
			/>
			<div
				className={`flex flex-wrap items-center justify-between gap-2 ${open || message.text ? "" : "lg:hidden"}`}
			>
				<p
					role="status"
					className={`text-sm ${
						message.type === "success"
							? "text-success-700 dark:text-success-300"
							: "text-danger-700 dark:text-danger-300"
					}`}
				>
					{message.text}
				</p>
				<div className="ml-auto flex items-center gap-2">
					<span className="text-xs text-secondary-500 dark:text-white">
						{notes.length}/1000
					</span>
					{canManage && (
						<button
							type="button"
							onClick={onSave}
							disabled={saving}
							className="btn-primary text-sm min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
						>
							{saving ? "Saving..." : "Save Notes"}
						</button>
					)}
				</div>
			</div>
		</OverviewCard>
	);
};

export default HostNotesCard;

import { Trash2 } from "lucide-react";
import { useState } from "react";

const sizeText = (bytes) =>
	bytes >= 1 << 20
		? `${(bytes / (1 << 20)).toFixed(1)} MB`
		: `${Math.max(1, Math.round(bytes / 1024))} KB`;

const LargestEntries = ({ entries, onDelete }) => {
	const [busy, setBusy] = useState(false);
	const remove = async (entry) => {
		setBusy(true);
		try {
			await onDelete(entry);
		} finally {
			setBusy(false);
		}
	};
	return (
		<div className="mt-3">
			<h4 className="text-sm font-medium text-danger-800 dark:text-danger-200">
				{entries.length === 1 ? "The largest one" : "The largest ones"}
			</h4>
			<ul className="mt-1 divide-y divide-danger-200 dark:divide-danger-700">
				{entries.map((entry) => {
					const name = entry.name || "Without a name";
					return (
						<li
							key={entry.id}
							className="flex items-center gap-3 py-1 text-sm text-danger-800 dark:text-danger-200"
						>
							<span className="min-w-0 flex-1 [overflow-wrap:anywhere]">
								{name}
							</span>
							<span className="flex-shrink-0">
								{sizeText(entry.size_bytes)}
							</span>
							<button
								type="button"
								disabled={busy}
								onClick={() => remove(entry)}
								aria-label={`Delete ${name}, ${sizeText(entry.size_bytes)}`}
								className="btn-outline gap-1.5 flex-shrink-0 px-2 py-1 text-xs min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
							>
								<Trash2 className="h-3.5 w-3.5" />
								Delete
							</button>
						</li>
					);
				})}
			</ul>
		</div>
	);
};

export default LargestEntries;

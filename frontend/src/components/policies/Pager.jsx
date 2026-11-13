import { ChevronLeft, ChevronRight } from "lucide-react";

export const PAGE_SIZE = 50;

const Pager = ({ offset, limit = PAGE_SIZE, total, onChange, noun }) => {
	if (!total) return null;
	const from = offset + 1;
	const to = Math.min(offset + limit, total);
	return (
		<div className="flex items-center justify-between gap-3">
			<p className="text-sm text-secondary-600 dark:text-secondary-300">
				{total <= limit
					? `${total} ${noun}`
					: `${from} to ${to} of ${total} ${noun}`}
			</p>
			{total > limit && (
				<div className="flex items-center gap-2">
					<button
						type="button"
						onClick={() => onChange(Math.max(0, offset - limit))}
						disabled={offset === 0}
						className="btn-outline gap-1 px-3 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
					>
						<ChevronLeft className="h-4 w-4" />
						Previous
					</button>
					<button
						type="button"
						onClick={() => onChange(offset + limit)}
						disabled={to >= total}
						className="btn-outline gap-1 px-3 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
					>
						Next
						<ChevronRight className="h-4 w-4" />
					</button>
				</div>
			)}
		</div>
	);
};

export default Pager;

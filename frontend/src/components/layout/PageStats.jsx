import { createPortal } from "react-dom";
import { usePageHeaderSlots } from "../../contexts/PageHeaderContext";
import { statPillGridClass } from "../ui/StatPill";

const PageStats = ({ count, className = "", children }) => {
	const slots = usePageHeaderSlots();
	const grid = (
		<div
			data-page-stats
			className={`${statPillGridClass(count)} ${className}`.trim()}
		>
			{children}
		</div>
	);

	if (!slots) return grid;
	return slots.statsEl ? createPortal(grid, slots.statsEl) : null;
};

export default PageStats;

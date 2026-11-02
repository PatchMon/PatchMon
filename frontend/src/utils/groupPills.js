export const PILL_GAP = 4;
export const DOT_WIDTH = 18;
export const MORE_WIDTH = 26;
export const FIT_EPSILON = 1;

export const resolveVisibleDots = ({ count, natural, width }) => {
	if (count < 2 || !(width > 0)) return null;
	if (natural <= width + FIT_EPSILON) return null;
	const allDots = count * DOT_WIDTH + (count - 1) * PILL_GAP;
	if (allDots <= width) return count;
	return Math.max(0, Math.floor((width - MORE_WIDTH) / (DOT_WIDTH + PILL_GAP)));
};

export const naturalRowWidth = (row) => {
	let total = 0;
	for (const child of row.children) {
		total += child.getBoundingClientRect().width;
	}
	return total + PILL_GAP * Math.max(0, row.children.length - 1);
};

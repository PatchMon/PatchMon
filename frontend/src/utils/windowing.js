export const WINDOW_STEP = 10;

export const spacerHeight = (rows, rowHeight, gap = 0) =>
	rows > 0 ? rows * (rowHeight + gap) - gap : 0;

export const computeWindow = ({
	offset,
	viewportHeight,
	rowHeight,
	gap = 0,
	count,
	overscan = 10,
	step = 1,
}) => {
	if (!(count > 0) || !(rowHeight + gap > 0)) return { start: 0, end: 0 };
	const pitch = rowHeight + gap;
	const top = Math.max(0, offset);
	const bottom = Math.max(0, offset + viewportHeight);
	const clamp = (value) => Math.min(Math.max(value, 0), count);
	let start = clamp(Math.floor(top / pitch) - overscan);
	let end = clamp(Math.ceil(bottom / pitch) + overscan);
	if (step > 1) {
		start = Math.floor(start / step) * step;
		end = Math.min(count, Math.ceil(end / step) * step);
	}
	if (end < start) end = start;
	return { start, end };
};

const SCROLLABLE = new Set(["auto", "scroll", "overlay"]);

export const findScrollParent = (element) => {
	if (typeof window === "undefined") return null;
	let node = element?.parentElement;
	while (node && node !== document.body && node !== document.documentElement) {
		const { overflowY } = window.getComputedStyle(node);
		if (SCROLLABLE.has(overflowY) && node.scrollHeight > node.clientHeight + 1)
			return node;
		node = node.parentElement;
	}
	return null;
};

export const measureRowPitch = (rows, gap = 0) => {
	if (rows.length === 0) return null;
	const first = rows[0].getBoundingClientRect();
	const last = rows[rows.length - 1].getBoundingClientRect();
	const pitch = (last.bottom - first.top + gap) / rows.length;
	return Number.isFinite(pitch) && pitch > gap + 1 ? pitch - gap : null;
};

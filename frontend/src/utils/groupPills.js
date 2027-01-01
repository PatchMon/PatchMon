export const PILL_GAP = 4;
export const MORE_WIDTH = 26;
export const FIT_EPSILON = 1;
export const LABEL_MIN_WIDTH = 22;
export const LABEL_CHAR_WIDTH = 7;
export const LABEL_PADDING = 10;
const MAX_LENGTHEN = 4;
const LIGHT_TEXT = "#ffffff";
const DARK_TEXT = "#0f172a";

const wordsOf = (name) =>
	String(name ?? "")
		.split(/[^\p{L}\p{N}]+/u)
		.filter(Boolean)
		.map((word) => Array.from(word));

const candidateFor = (words, level) => {
	if (words.length === 0) return ["#"];
	if (words.length > 1 && level === 0) {
		return words.slice(0, 3).map((word) => word[0]);
	}
	const flat = words.flat();
	const base = words.length > 1 ? 2 : 3;
	return flat.slice(0, base + level);
};

export const buildGroupLabels = (names) => {
	const used = new Set();
	return names.map((name) => {
		const words = wordsOf(name);
		let label = null;
		for (let level = 0; level <= MAX_LENGTHEN && label === null; level++) {
			const next = candidateFor(words, level).join("").toUpperCase();
			if (!used.has(next)) label = next;
		}
		if (label === null) {
			const base = candidateFor(words, 0).join("").toUpperCase();
			let counter = 2;
			while (used.has(`${base}${counter}`)) counter++;
			label = `${base}${counter}`;
		}
		used.add(label);
		return label;
	});
};

export const labelPillWidth = (label) =>
	Math.max(
		LABEL_MIN_WIDTH,
		Array.from(label).length * LABEL_CHAR_WIDTH + LABEL_PADDING,
	);

const parseHex = (color) => {
	const match = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(
		String(color ?? "").trim(),
	);
	if (!match) return null;
	const hex =
		match[1].length === 3
			? match[1]
					.split("")
					.map((c) => c + c)
					.join("")
			: match[1];
	return [0, 2, 4].map((i) => Number.parseInt(hex.slice(i, i + 2), 16) / 255);
};

export const contrastTextColor = (background) => {
	const rgb = parseHex(background);
	if (!rgb) return LIGHT_TEXT;
	const [r, g, b] = rgb.map((c) =>
		c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4,
	);
	const luminance = 0.2126 * r + 0.7152 * g + 0.0722 * b;
	return luminance > 0.179 ? DARK_TEXT : LIGHT_TEXT;
};

export const resolveVisiblePills = ({ widths, natural, width }) => {
	const count = widths.length;
	if (count < 2 || !(width > 0)) return null;
	if (natural <= width + FIT_EPSILON) return null;
	const total = widths.reduce((sum, w) => sum + w, 0) + (count - 1) * PILL_GAP;
	if (total <= width) return count;
	let used = MORE_WIDTH;
	let visible = 0;
	for (const w of widths) {
		if (used + PILL_GAP + w > width) break;
		used += PILL_GAP + w;
		visible++;
	}
	return visible;
};

export const naturalRowWidth = (row) => {
	let total = 0;
	for (const child of row.children) {
		total += child.getBoundingClientRect().width;
	}
	return total + PILL_GAP * Math.max(0, row.children.length - 1);
};

// The first pill always shows; it is cut when it does not fit.
export const fullPillsThatFit = (widths, width, countWidth) => {
	const all = { shown: widths.length, cut: false };
	if (width <= 0) return all;
	const row = (n) =>
		widths.slice(0, n).reduce((sum, w) => sum + w, 0) + PILL_GAP * (n - 1);
	if (row(widths.length) <= width + FIT_EPSILON) return all;
	let shown = Math.max(1, widths.length - 1);
	while (shown > 1 && row(shown) + PILL_GAP + countWidth > width) shown--;
	return { shown, cut: true };
};

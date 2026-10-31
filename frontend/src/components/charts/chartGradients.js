const cache = new WeakMap();

export const parseColor = (color) => {
	if (typeof color !== "string") return null;
	const c = color.trim();
	const hex = c.match(/^#([0-9a-f]{3,8})$/i);
	if (hex) {
		let h = hex[1];
		if (h.length === 3 || h.length === 4) {
			h = [...h].map((ch) => ch + ch).join("");
		}
		if (h.length !== 6 && h.length !== 8) return null;
		return [
			Number.parseInt(h.slice(0, 2), 16),
			Number.parseInt(h.slice(2, 4), 16),
			Number.parseInt(h.slice(4, 6), 16),
			h.length === 8 ? Number.parseInt(h.slice(6, 8), 16) / 255 : 1,
		];
	}
	const rgb = c.match(/^rgba?\(([^)]+)\)$/i);
	if (rgb) {
		const parts = rgb[1]
			.split(/[\s,/]+/)
			.filter(Boolean)
			.map(Number);
		if (parts.length < 3 || parts.slice(0, 3).some(Number.isNaN)) return null;
		return [parts[0], parts[1], parts[2], parts[3] ?? 1];
	}
	return null;
};

const toRgba = ([r, g, b, a]) =>
	`rgba(${Math.round(r)}, ${Math.round(g)}, ${Math.round(b)}, ${a})`;

export const lighten = (color, amount) => {
	const p = parseColor(color);
	if (!p) return color;
	return toRgba([
		p[0] + (255 - p[0]) * amount,
		p[1] + (255 - p[1]) * amount,
		p[2] + (255 - p[2]) * amount,
		p[3],
	]);
};

export const withAlpha = (color, alpha) => {
	const p = parseColor(color);
	return p ? toRgba([p[0], p[1], p[2], alpha]) : color;
};

const cached = (chart, slot, geometry, make) => {
	let map = cache.get(chart);
	if (!map) {
		map = new Map();
		cache.set(chart, map);
	}
	const hit = map.get(slot);
	if (hit && hit.geometry === geometry) return hit.gradient;
	const gradient = make();
	map.set(slot, { geometry, gradient });
	return gradient;
};

export const cacheSize = (chart) => cache.get(chart)?.size ?? 0;

const pick = (value, index) => (Array.isArray(value) ? value[index] : value);

export const FALLBACK_PALETTE = [
	"#6B7280",
	"#3B82F6",
	"#8B5CF6",
	"#06B6D4",
	"#EC4899",
	"#84CC16",
];

// A missing or scriptable colour would otherwise paint black until hover.
export const colourAt = (colors, index) => {
	const c = pick(colors, index);
	if (typeof c === "string" && c.trim()) return c;
	const used = new Set(
		(Array.isArray(colors) ? colors : [colors]).filter(
			(x) => typeof x === "string",
		),
	);
	const free = FALLBACK_PALETTE.filter((p) => !used.has(p));
	const list = free.length ? free : FALLBACK_PALETTE;
	return list[index % list.length];
};

const solidAt = (colors) => (ctx) => colourAt(colors, ctx?.dataIndex ?? 0);

export const arcGradient = (colors) => (ctx) => {
	const base = colourAt(colors, ctx?.dataIndex ?? 0);
	const el = ctx.element;
	const area = ctx.chart?.chartArea;
	if (!el || !area || !parseColor(base)) return base;
	const { x, y, innerRadius, outerRadius } = el.getProps(
		["x", "y", "innerRadius", "outerRadius"],
		true,
	);
	if (!Number.isFinite(x) || !(outerRadius > 0)) return base;
	const geometry = `${Math.round(x)},${Math.round(y)}|${Math.round(innerRadius)}-${Math.round(outerRadius)}`;
	return cached(ctx.chart, `a|${base}`, geometry, () => {
		const g = ctx.chart.ctx.createRadialGradient(
			x,
			y,
			innerRadius,
			x,
			y,
			outerRadius,
		);
		g.addColorStop(0, lighten(base, 0.14));
		g.addColorStop(1, base);
		return g;
	});
};

export const barGradient = (colors, horizontal) => (ctx) => {
	const base = colourAt(colors, ctx?.dataIndex ?? 0);
	const area = ctx.chart?.chartArea;
	if (!area || !parseColor(base)) return base;
	const geometry = `${Math.round(area.left)},${Math.round(area.top)},${Math.round(area.right)},${Math.round(area.bottom)}`;
	return cached(
		ctx.chart,
		`b|${base}|${horizontal ? "h" : "v"}`,
		geometry,
		() => {
			const g = horizontal
				? ctx.chart.ctx.createLinearGradient(area.left, 0, area.right, 0)
				: ctx.chart.ctx.createLinearGradient(0, area.bottom, 0, area.top);
			g.addColorStop(0, base);
			g.addColorStop(1, lighten(base, 0.16));
			return g;
		},
	);
};

export const areaGradient =
	(color, alpha = 0.16) =>
	(ctx) => {
		const area = ctx.chart?.chartArea;
		if (!area || !parseColor(color)) return withAlpha(color, alpha / 2);
		const geometry = `${Math.round(area.top)},${Math.round(area.bottom)}`;
		return cached(ctx.chart, `l|${color}|${alpha}`, geometry, () => {
			const g = ctx.chart.ctx.createLinearGradient(0, area.top, 0, area.bottom);
			g.addColorStop(0, withAlpha(color, alpha));
			g.addColorStop(1, withAlpha(color, 0));
			return g;
		});
	};

const nonZero = (values) =>
	(values ?? []).filter((v) => Number(v) !== 0 && v != null).length;

export const decorateArcDatasets = (datasets) =>
	(datasets ?? []).map((d) => {
		if (typeof d.backgroundColor === "function") return d;
		const single = nonZero(d.data) <= 1;
		return {
			...d,
			backgroundColor: arcGradient(d.backgroundColor),
			hoverBackgroundColor:
				d.hoverBackgroundColor ?? solidAt(d.backgroundColor),
			...(single ? { borderWidth: 0, borderRadius: 0, spacing: 0 } : {}),
		};
	});

export const decorateBarDatasets = (datasets, horizontal) =>
	(datasets ?? []).map((d) =>
		typeof d.backgroundColor === "function" || d.type === "line"
			? d
			: {
					...d,
					backgroundColor: barGradient(d.backgroundColor, horizontal),
					hoverBackgroundColor:
						d.hoverBackgroundColor ?? solidAt(d.backgroundColor),
				},
	);

export const decorateLineDatasets = (datasets) =>
	(datasets ?? []).map((d) => {
		const line = d.borderColor;
		if (typeof line !== "string" || !parseColor(line)) return d;
		return {
			...d,
			fill: d.fill ?? "origin",
			backgroundColor: areaGradient(line),
			pointBackgroundColor: d.pointBackgroundColor ?? line,
		};
	});

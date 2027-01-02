import { Chart } from "chart.js";
import {
	colourAt,
	decorateArcDatasets,
	decorateBarDatasets,
} from "./chartGradients";

let measureCtx;

export const measureText = (text, font) => {
	if (measureCtx === undefined) {
		measureCtx =
			typeof document === "undefined"
				? null
				: document.createElement("canvas").getContext("2d");
	}
	if (!measureCtx) return 0;
	measureCtx.font = font;
	return measureCtx.measureText(String(text ?? "")).width;
};

export const chartFont = (size, weight) => {
	const d = Chart.defaults.font;
	return [
		d.style ?? "normal",
		weight ?? d.weight ?? "normal",
		`${size}px`,
		d.family,
	]
		.filter(Boolean)
		.join(" ");
};

export const normalisePadding = (padding) => {
	if (typeof padding === "number") {
		return { top: padding, right: padding, bottom: padding, left: padding };
	}
	return {
		top: padding?.top ?? 0,
		right: padding?.right ?? 0,
		bottom: padding?.bottom ?? 0,
		left: padding?.left ?? 0,
	};
};

const legendBox = (labelOpts, fontSize) => {
	const boxWidth = labelOpts.boxWidth ?? 40;
	const boxHeight = labelOpts.boxHeight ?? fontSize;
	if (labelOpts.usePointStyle) {
		return {
			boxWidth: labelOpts.pointStyleWidth || Math.min(boxWidth, fontSize),
			itemHeight: Math.max(fontSize, Math.min(boxHeight, fontSize)),
		};
	}
	return { boxWidth, itemHeight: Math.max(fontSize, boxHeight) };
};

// Mirrors Chart.js 4 Legend#_fitCols / #_fitRows and the layout box limits
// (vertical boxes get half the width, horizontal boxes half the height).
export const legendFits = ({
	position,
	textWidths,
	fontSize,
	labelOpts = {},
	availWidth,
	availHeight,
	verticalBoxes = 1,
}) => {
	const padding = labelOpts.padding ?? 10;
	const { boxWidth, itemHeight } = legendBox(labelOpts, fontSize);
	const itemWidths = textWidths.map((w) => boxWidth + fontSize / 2 + w);

	if (position === "left" || position === "right") {
		let total = padding;
		let colWidth = 0;
		let colHeight = 0;
		itemWidths.forEach((w, i) => {
			if (i > 0 && colHeight + itemHeight + 2 * padding > availHeight) {
				total += colWidth + padding;
				colWidth = 0;
				colHeight = 0;
			}
			colWidth = Math.max(colWidth, w);
			colHeight += itemHeight + padding;
		});
		return total + colWidth + 10 <= availWidth / 2 / verticalBoxes;
	}

	if (itemWidths.some((w) => w + 2 * padding > availWidth)) return false;
	let rows = 0;
	let line = 0;
	itemWidths.forEach((w, i) => {
		if (i === 0 || line + w + 2 * padding > availWidth) {
			rows += 1;
			line = 0;
		}
		line += w + padding;
	});
	return rows * (itemHeight + padding) + 10 <= availHeight / 2;
};

export const pickLegendPosition = (preferred, args) => {
	const candidates =
		preferred === "left" || preferred === "right"
			? [preferred, "bottom"]
			: [preferred];
	return (
		candidates.find((position) => legendFits({ ...args, position })) ?? null
	);
};

export const axisLabelsFit = ({
	textWidths,
	availWidth,
	tickPadding = 3,
	tickLength = 8,
	verticalBoxes = 1,
}) =>
	Math.max(0, ...textWidths) + tickPadding + tickLength + 8 <=
	availWidth / 2 / verticalBoxes;

const legendLabels = (data, options) =>
	options?.scales
		? (data?.datasets ?? []).map((d) => d.label).filter(Boolean)
		: (data?.labels ?? []);

const ABOVE_GAP = 6;

export const wrapText = (text, width, font, measure = measureText) => {
	const fits = (t) => measure(t, font) <= width;
	const lines = [];
	let line = "";
	const pushWord = (word) => {
		let rest = word;
		while (rest && !fits(rest)) {
			let cut = Math.max(1, rest.length - 1);
			while (cut > 1 && !fits(rest.slice(0, cut))) cut -= 1;
			lines.push(rest.slice(0, cut));
			rest = rest.slice(cut);
		}
		return rest;
	};
	for (const word of String(text).split(/\s+/).filter(Boolean)) {
		const candidate = line ? `${line} ${word}` : word;
		if (fits(candidate)) {
			line = candidate;
		} else {
			if (line) lines.push(line);
			line = pushWord(word);
		}
	}
	if (line) lines.push(line);
	return lines.length ? lines : [""];
};
const MIN_BAR = 16;

const withPaddingTop = (padding, extra) => {
	const p = normalisePadding(padding);
	return { ...p, top: p.top + extra };
};

const labelsAbove = ({
	categories,
	options,
	data,
	availWidth,
	availHeight,
	height,
}) => {
	const y = options.scales?.y;
	const x = options.scales?.x;
	if (categories.length === 0 || availWidth < 24) return null;
	const size =
		[12, 11].find(
			(s) =>
				Math.max(0, ...categories.map((c) => measureText(c, chartFont(s)))) <=
				availWidth - 4,
		) ?? 11;
	const lines = categories.map((c) =>
		wrapText(c, availWidth - 4, chartFont(size)),
	);
	const lineCount = Math.max(1, ...lines.map((l) => l.length));
	const labelSpace = Math.ceil(size * 1.2) * lineCount + ABOVE_GAP;
	const xAxisHeight =
		x?.ticks?.display === false ? 0 : (x?.ticks?.font?.size ?? 12) * 1.2 + 16;
	const legend = options.plugins?.legend;
	const legendHeight =
		legend?.display !== false &&
		["top", "bottom"].includes(legend?.position ?? "top")
			? 34
			: 0;
	const fixed = labelSpace + xAxisHeight + legendHeight;
	const preferred = (data?.datasets ?? []).reduce(
		(t, d) =>
			typeof d.barThickness === "number" ? Math.max(t, d.barThickness) : t,
		MIN_BAR,
	);
	const neededHeight = fixed + categories.length * (labelSpace + preferred);
	const chartHeight = Math.max(availHeight, neededHeight);
	const thickness = Math.floor(
		(chartHeight - fixed) / categories.length - labelSpace,
	);
	return {
		minHeight: Math.ceil(neededHeight + height - availHeight),
		options: {
			...options,
			maintainAspectRatio: false,
			layout: {
				...options.layout,
				padding: withPaddingTop(options.layout?.padding, labelSpace),
			},
			plugins: {
				...options.plugins,
				barLabelsAbove: {
					display: true,
					size,
					lines,
					color: y?.ticks?.color,
				},
			},
			scales: {
				...options.scales,
				y: { ...y, ticks: { ...y?.ticks, display: false } },
			},
		},
		data: {
			...data,
			datasets: (data?.datasets ?? []).map((d) =>
				typeof d.barThickness === "number"
					? { ...d, barThickness: Math.min(d.barThickness, thickness) }
					: {
							...d,
							maxBarThickness: Math.min(
								d.maxBarThickness ?? thickness,
								thickness,
							),
						},
			),
		},
	};
};

const fitScaled = (options, data, size) => {
	const pad = normalisePadding(options.layout?.padding);
	const availWidth = size.width - pad.left - pad.right;
	const availHeight = size.height - pad.top - pad.bottom;
	let next = options;

	const legend = options.plugins?.legend;
	const labels = legendLabels(data, options);
	if (legend?.display !== false && labels.length > 0) {
		const labelOpts = legend?.labels ?? {};
		const fontSize = labelOpts.font?.size ?? Chart.defaults.font.size;
		const font = chartFont(fontSize, labelOpts.font?.weight);
		const position = pickLegendPosition(legend?.position ?? "top", {
			textWidths: labels.map((l) => measureText(l, font)),
			fontSize,
			labelOpts,
			availWidth,
			availHeight,
		});
		next = {
			...next,
			plugins: {
				...next.plugins,
				legend: {
					...legend,
					display: position !== null,
					position: position ?? legend?.position,
				},
			},
		};
	}

	const y = options.scales?.y;
	if (options.indexAxis === "y" && y?.ticks?.display !== false) {
		const categories = (data?.labels ?? []).map(String);
		const baseSize = y?.ticks?.font?.size ?? Chart.defaults.font.size;
		const verticalBoxes =
			next.plugins?.legend?.display !== false &&
			["left", "right"].includes(next.plugins?.legend?.position)
				? 2
				: 1;
		const fitSize = [baseSize, Math.min(baseSize, 10)].find((s) =>
			axisLabelsFit({
				textWidths: categories.map((c) => measureText(c, chartFont(s))),
				availWidth,
				tickPadding: y?.ticks?.padding ?? 3,
				tickLength:
					y?.grid?.display === false || y?.grid?.drawTicks === false
						? 0
						: (y?.grid?.tickLength ?? 8),
				verticalBoxes,
			}),
		);
		if (fitSize !== undefined) {
			next = {
				...next,
				scales: {
					...next.scales,
					y: {
						...y,
						ticks: { ...y?.ticks, font: { ...y?.ticks?.font, size: fitSize } },
					},
				},
			};
		} else {
			const above = labelsAbove({
				categories,
				options: next,
				data,
				availWidth,
				availHeight,
				height: size.height,
			});
			if (above) return above;
			next = {
				...next,
				scales: {
					...next.scales,
					y: { ...y, ticks: { ...y?.ticks, display: false } },
				},
			};
		}
	}

	return { options: next, data };
};

const ARC_MAX_DIAMETER = 200;
const ARC_LEGEND_GAP = 16;

const ARC_LEGEND_ROW = 20;
const ARC_LEGEND_GAP_Y = 4;
const ARC_LEGEND_ROWS = 2;
const ARC_LEGEND_FONT = 12;
const ARC_LEGEND_DOT = 16;
const ARC_LEGEND_MIN = 110;
const ARC_WRAP_SLACK = 1.6;
const ARC_MIN_RATIO = 0.7;
const ARC_MIN_DIAMETER = 96;

export const arcColours = (data) => {
	const bg = data?.datasets?.[0]?.backgroundColor;
	return (data?.labels ?? []).map((_, i) => colourAt(bg, i));
};

const fitArc = (options, data, size, measure) => {
	const availWidth = size.width;
	const availHeight = size.height;
	const legend = options.plugins?.legend;
	const labels = (data?.labels ?? []).map(String);
	const showLegend = legend?.display !== false && labels.length > 0;
	const font = chartFont(ARC_LEGEND_FONT);
	const textWidth = (t) => (measure ? measure(t) : measureText(t, font));

	let layout = null;
	let diameter = Math.min(availWidth, availHeight, ARC_MAX_DIAMETER);
	if (showLegend) {
		const colours = arcColours(data);
		const items = labels.map((label, i) => ({ label, colour: colours[i] }));
		const widths = labels.map(textWidth);
		const besideD = Math.min(availHeight, ARC_MAX_DIAMETER);
		const longest = Math.max(0, ...widths);
		const twoLineRoom =
			ARC_LEGEND_DOT + Math.min(longest, longest / ARC_WRAP_SLACK) + 2;
		const legendRoom = Math.max(
			availWidth - besideD - ARC_LEGEND_GAP,
			Math.min(
				twoLineRoom,
				availWidth - besideD * ARC_MIN_RATIO - ARC_LEGEND_GAP,
			),
		);
		const besideFits =
			availWidth - besideD - ARC_LEGEND_GAP >= ARC_LEGEND_MIN &&
			legendRoom >= twoLineRoom;
		if (besideFits) {
			diameter = Math.min(besideD, availWidth - legendRoom - ARC_LEGEND_GAP);
			layout = {
				position: "right",
				diameter,
				legendWidth: Math.ceil(
					Math.min(ARC_LEGEND_DOT + longest + 2, legendRoom),
				),
				items,
			};
		} else {
			const textRoom = availWidth - ARC_LEGEND_DOT;
			const item = (w) => ({
				width: Math.min(availWidth, ARC_LEGEND_DOT + w + 12),
				rows: w > textRoom * ARC_WRAP_SLACK ? 3 : w > textRoom ? 2 : 1,
			});
			const rowsFor = (list) => {
				let rows = 0;
				let line = 0;
				for (const it of list) {
					if (it.rows > 1) {
						rows += (line > 0 ? 1 : 0) + it.rows;
						line = 0;
					} else if (line === 0 || line + it.width > availWidth) {
						rows += 1;
						line = it.width;
					} else {
						line += it.width;
					}
				}
				return rows;
			};
			const all = widths.map(item);
			const maxRows = Math.max(
				ARC_LEGEND_ROWS,
				Math.floor(
					(availHeight - ARC_MIN_DIAMETER - 12) /
						(ARC_LEGEND_ROW + ARC_LEGEND_GAP_Y),
				),
			);
			const moreItem = (n) => item(textWidth(`+${n} more`));
			let visible = labels.length;
			if (rowsFor(all) > maxRows) {
				while (
					visible > 0 &&
					rowsFor([
						...all.slice(0, visible),
						moreItem(labels.length - visible),
					]) > maxRows
				) {
					visible -= 1;
				}
			}
			const usedRows = rowsFor(
				visible < labels.length
					? [...all.slice(0, visible), moreItem(labels.length - visible)]
					: all,
			);
			const rows = Math.max(1, usedRows);
			const legendHeight =
				rows * ARC_LEGEND_ROW + (rows - 1) * ARC_LEGEND_GAP_Y + 4;
			diameter = Math.min(
				availWidth,
				availHeight - legendHeight - 8,
				ARC_MAX_DIAMETER,
			);
			layout = {
				position: "bottom",
				diameter,
				legendHeight,
				items: items.slice(0, visible),
				more: items.slice(visible).map((it) => it.label),
			};
		}
	}

	return {
		arcLayout: layout,
		options: {
			...options,
			maintainAspectRatio: false,
			radius: (ctx) => {
				const r = Math.max(0, Math.floor(diameter / 2));
				const area = ctx.chart?.chartArea;
				return area ? Math.min(r, Math.min(area.width, area.height) / 2) : r;
			},
			layout: { ...options.layout, padding: 2 },
			plugins: {
				...options.plugins,
				legend: { ...legend, display: false },
			},
		},
		data: { ...data, datasets: decorateArcDatasets(data?.datasets) },
	};
};

export const fitChart = (options, data, size, measure) => {
	if (!size || !options) return { options, data };
	if (!options.scales) return fitArc(options, data, size, measure);
	const fitted = fitScaled(options, data, size);
	return {
		...fitted,
		options: { ...fitted.options, maintainAspectRatio: false },
		data: {
			...fitted.data,
			datasets: decorateBarDatasets(
				fitted.data?.datasets,
				options.indexAxis === "y",
			),
		},
	};
};

export const fitChartOptions = (options, data, size) =>
	fitChart(options, data, size).options;

export const barLabelsAbovePlugin = {
	id: "barLabelsAbove",
	afterDatasetsDraw(chart, _args, opts) {
		if (!opts?.display) return;
		const labels = chart.data.labels ?? [];
		const tops = labels.map(() => Number.POSITIVE_INFINITY);
		const bottoms = labels.map(() => Number.NEGATIVE_INFINITY);
		chart.data.datasets.forEach((_d, di) => {
			if (!chart.isDatasetVisible(di)) return;
			chart.getDatasetMeta(di).data.forEach((bar, i) => {
				const { y, height } = bar.getProps(["y", "height"], true);
				tops[i] = Math.min(tops[i], y - height / 2);
				bottoms[i] = Math.max(bottoms[i], y + height / 2);
			});
		});
		const lineHeight = Math.ceil(opts.size * 1.2);
		const lines = labels.map((l, i) => opts.lines?.[i] ?? [String(l)]);
		const block = (i) => lineHeight * lines[i].length;
		const clear = tops.every(
			(top, i) =>
				!Number.isFinite(top) ||
				top - block(i) - 2 >=
					(i === 0
						? chart.chartArea.top - block(i) - ABOVE_GAP
						: bottoms[i - 1]),
		);
		if (!clear) return;
		const { ctx } = chart;
		ctx.save();
		ctx.font = chartFont(opts.size);
		ctx.fillStyle = opts.color ?? Chart.defaults.color;
		ctx.textAlign = "left";
		ctx.textBaseline = "bottom";
		labels.forEach((_label, i) => {
			if (!Number.isFinite(tops[i])) return;
			const n = lines[i].length;
			lines[i].forEach((text, j) => {
				ctx.fillText(
					text,
					chart.chartArea.left,
					tops[i] - 2 - (n - 1 - j) * lineHeight,
				);
			});
		});
		ctx.restore();
	},
};

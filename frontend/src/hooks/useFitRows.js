import { useCallback, useLayoutEffect, useState } from "react";
import { DESKTOP_QUERY, useMediaQuery } from "./useMediaQuery";

export const PHONE_ROWS = 20;
const UNMEASURED_ROWS = 25;

export const rowsThatFit = ({ height, head = 0, row, min = 1, max }) => {
	if (!(height > 0) || !(row > 0)) return null;
	const rows = Math.max(min, Math.floor((height - head) / row));
	return max ? Math.min(rows, max) : rows;
};

const heightOf = (root, selector) =>
	selector ? root.querySelector(selector)?.getBoundingClientRect().height : 0;

export const useFitRows = (
	areaRef,
	{
		row,
		head = 0,
		rowSelector,
		headSelector,
		min = 1,
		max,
		fallback = UNMEASURED_ROWS,
		phone = PHONE_ROWS,
		query = DESKTOP_QUERY,
	},
) => {
	const fits = useMediaQuery(query, true);
	const [rows, setRows] = useState(null);

	const measure = useCallback(() => {
		const area = areaRef.current;
		if (!area) return;
		const shell = area.querySelector(".table-shell");
		const bar = shell ? shell.offsetHeight - shell.clientHeight : 0;
		setRows(
			rowsThatFit({
				height: area.clientHeight - bar,
				head: heightOf(area, headSelector) || head,
				row: heightOf(area, rowSelector) || row,
				min,
				max,
			}) ?? fallback,
		);
	}, [areaRef, headSelector, head, rowSelector, row, min, max, fallback]);

	useLayoutEffect(() => {
		if (fits) measure();
	});

	useLayoutEffect(() => {
		const area = areaRef.current;
		if (!fits || !area || typeof ResizeObserver === "undefined")
			return undefined;
		const observer = new ResizeObserver(measure);
		observer.observe(area);
		return () => observer.disconnect();
	}, [fits, areaRef, measure]);

	return fits ? rows : phone;
};

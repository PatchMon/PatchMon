import { useCallback, useRef } from "react";
import { useSearchParams } from "react-router-dom";

const isEmpty = (v) =>
	v === undefined ||
	v === null ||
	v === "" ||
	v === "all" ||
	(Array.isArray(v) && v.length === 0);

export const applyListChanges = (
	current,
	changes,
	{ keepPage = false, prefix = "" } = {},
) => {
	const next = new URLSearchParams(current);
	for (const [name, value] of Object.entries(changes)) {
		const key = prefix + name;
		if (isEmpty(value)) next.delete(key);
		else next.set(key, Array.isArray(value) ? value.join(",") : String(value));
	}
	if (!keepPage) next.delete(`${prefix}page`);
	return next;
};

export const useListParams = ({ ascending = [], prefix = "" } = {}) => {
	const [sp, setSp] = useSearchParams();
	const latest = useRef(null);
	latest.current = { setSp, ascending };

	const write = useCallback(
		(changes, { keepPage = false, replace = true } = {}) =>
			latest.current.setSp(
				(prev) => applyListChanges(prev, changes, { keepPage, prefix }),
				{ replace },
			),
		[prefix],
	);
	const set = useCallback((changes) => write(changes), [write]);
	const setPage = useCallback(
		(page, replace = false) =>
			write({ page: page > 1 ? page : null }, { keepPage: true, replace }),
		[write],
	);
	const openPanel = useCallback(
		(key, id) => write({ [key]: id }, { keepPage: true }),
		[write],
	);

	const get = (key) => sp.get(prefix + key) || "";
	const sortField = get("sort");
	const sortOrder = get("order") === "asc" ? "asc" : "desc";
	const onSort = (field) => {
		const first = latest.current.ascending.includes(field) ? "asc" : "desc";
		const order =
			sortField !== field ? first : sortOrder === "asc" ? "desc" : "asc";
		set({ sort: field, order });
	};

	return {
		get,
		list: (key) => get(key).split(",").filter(Boolean),
		set,
		page: Math.max(1, Number.parseInt(get("page"), 10) || 1),
		setPage,
		openPanel,
		sort: sortField ? { field: sortField, order: sortOrder } : null,
		onSort,
	};
};

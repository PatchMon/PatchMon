import { useCallback, useRef } from "react";
import { useSearchParams } from "react-router-dom";

const isEmpty = (v) =>
	v === undefined ||
	v === null ||
	v === "" ||
	v === "all" ||
	(Array.isArray(v) && v.length === 0);

export const applyListChanges = (current, changes, keepPage = false) => {
	const next = new URLSearchParams(current);
	for (const [key, value] of Object.entries(changes)) {
		if (isEmpty(value)) next.delete(key);
		else next.set(key, Array.isArray(value) ? value.join(",") : String(value));
	}
	if (!keepPage) next.delete("page");
	return next;
};

export const useListParams = ({ ascending = [] } = {}) => {
	const [sp, setSp] = useSearchParams();
	const latest = useRef(null);
	latest.current = { setSp, ascending };

	const set = useCallback((changes) => {
		latest.current.setSp((prev) => applyListChanges(prev, changes), {
			replace: true,
		});
	}, []);

	const setPage = useCallback((page, replace = false) => {
		latest.current.setSp(
			(prev) => applyListChanges(prev, { page: page > 1 ? page : null }, true),
			{ replace },
		);
	}, []);

	const openPanel = useCallback((key, id) => {
		latest.current.setSp(
			(prev) => applyListChanges(prev, { [key]: id }, true),
			{
				replace: true,
			},
		);
	}, []);

	const sortField = sp.get("sort");
	const sortOrder = sp.get("order") === "asc" ? "asc" : "desc";
	const onSort = (field) => {
		const first = latest.current.ascending.includes(field) ? "asc" : "desc";
		const order =
			sortField !== field ? first : sortOrder === "asc" ? "desc" : "asc";
		set({ sort: field, order });
	};

	return {
		get: (key) => sp.get(key) || "",
		list: (key) => (sp.get(key) || "").split(",").filter(Boolean),
		set,
		page: Math.max(1, Number.parseInt(sp.get("page"), 10) || 1),
		setPage,
		openPanel,
		sort: sortField ? { field: sortField, order: sortOrder } : null,
		onSort,
	};
};

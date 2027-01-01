import { useMemo, useState } from "react";

const keyOf = (table) => `table-columns:${table}`;

const readSaved = (table) => {
	try {
		const saved = JSON.parse(localStorage.getItem(keyOf(table)));
		return Array.isArray(saved) ? saved : null;
	} catch {
		return null;
	}
};

export const mergeColumns = (columns, saved) => {
	const known = new Map(columns.map((c) => [c.id, c]));
	const kept = (saved ?? [])
		.filter((s) => known.has(s?.id))
		.map((s) => ({ ...known.get(s.id), visible: s.visible !== false }));
	const listed = new Set(kept.map((c) => c.id));
	return [
		...kept,
		...columns
			.filter((c) => !listed.has(c.id))
			.map((c) => ({ ...c, visible: !c.hidden })),
	];
};

export const useColumnChoice = (table, columns) => {
	const [saved, setSaved] = useState(() => readSaved(table));
	const all = useMemo(() => mergeColumns(columns, saved), [columns, saved]);

	const save = (next) => {
		const value = next?.map(({ id, visible }) => ({ id, visible })) ?? null;
		setSaved(value);
		try {
			if (value) localStorage.setItem(keyOf(table), JSON.stringify(value));
			else localStorage.removeItem(keyOf(table));
		} catch {
			return;
		}
	};

	return {
		all,
		isDefault: saved === null,
		visible: all.filter((c) => c.visible),
		toggle: (id) => {
			const next = all.map((c) =>
				c.id === id ? { ...c, visible: !c.visible } : c,
			);
			if (next.some((c) => c.visible)) save(next);
		},
		reorder: (from, to) => {
			const next = [...all];
			const [moved] = next.splice(from, 1);
			next.splice(to, 0, moved);
			save(next);
		},
		reset: () => save(null),
	};
};

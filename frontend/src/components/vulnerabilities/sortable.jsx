import { ArrowDown, ArrowUp, ArrowUpDown } from "lucide-react";
import { useMemo, useState } from "react";
import { TH_CLASS } from "./shared";

export const compareValues = (a, b) => {
	if (a === b) return 0;
	if (a === null || a === undefined || a === "") return 1;
	if (b === null || b === undefined || b === "") return -1;
	if (typeof a === "number" && typeof b === "number") return a - b;
	return String(a).localeCompare(String(b), "en-GB", { numeric: true });
};

export const sortRows = (rows, accessor, dir) => {
	const sign = dir === "asc" ? 1 : -1;
	return [...(rows || [])].sort((x, y) => {
		const a = accessor(x);
		const b = accessor(y);
		if (a === null || a === undefined || a === "") return 1;
		if (b === null || b === undefined || b === "") return -1;
		return sign * compareValues(a, b);
	});
};

export const useSortable = (
	rows,
	accessors,
	initialField,
	initialDir = "desc",
) => {
	const [field, setField] = useState(initialField);
	const [dir, setDir] = useState(initialDir);
	const sorted = useMemo(() => {
		const acc = accessors[field];
		return acc ? sortRows(rows, acc, dir) : rows || [];
	}, [rows, accessors, field, dir]);
	const toggle = (f) => {
		if (f === field) setDir((d) => (d === "asc" ? "desc" : "asc"));
		else {
			setField(f);
			setDir(
				typeof accessors[f]?.(rows?.[0] ?? {}) === "string" ? "asc" : "desc",
			);
		}
	};
	return { sorted, field, dir, toggle };
};

export const SortTh = ({ label, field, sort, className = "" }) => {
	const active = sort.field === field;
	const Icon = !active ? ArrowUpDown : sort.dir === "asc" ? ArrowUp : ArrowDown;
	return (
		<th
			className={`${TH_CLASS} ${className}`}
			aria-sort={
				active ? (sort.dir === "asc" ? "ascending" : "descending") : undefined
			}
		>
			<button
				type="button"
				onClick={() => sort.toggle(field)}
				className="th-sort"
			>
				{label}
				<Icon className="h-4 w-4" />
			</button>
		</th>
	);
};

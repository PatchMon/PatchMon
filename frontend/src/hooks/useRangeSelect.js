import { useCallback, useEffect, useRef } from "react";

export const computeRange = (orderedIds, anchorId, targetId) => {
	if (!Array.isArray(orderedIds)) return [];
	const from = orderedIds.indexOf(anchorId);
	const to = orderedIds.indexOf(targetId);
	if (from === -1 || to === -1) return [];
	const [start, end] = from <= to ? [from, to] : [to, from];
	return orderedIds.slice(start, end + 1);
};

export const useRangeSelect = ({
	orderedIds,
	isSelected,
	toggle,
	applyRange,
}) => {
	const anchorRef = useRef(null);
	const latest = useRef({ orderedIds, isSelected, toggle, applyRange });
	latest.current = { orderedIds, isSelected, toggle, applyRange };

	const signature = Array.isArray(orderedIds) ? orderedIds.join("\u0000") : "";
	// biome-ignore lint/correctness/useExhaustiveDependencies: the anchor must reset whenever the visible order changes
	useEffect(() => {
		anchorRef.current = null;
	}, [signature]);

	const handleToggle = useCallback((id, event) => {
		const {
			orderedIds: ids,
			isSelected: selected,
			toggle: flip,
			applyRange: apply,
		} = latest.current;
		const anchor = anchorRef.current;
		if (
			event?.shiftKey &&
			anchor &&
			anchor.id !== id &&
			ids.includes(anchor.id) &&
			ids.includes(id)
		) {
			apply(computeRange(ids, anchor.id, id), anchor.selected);
			anchorRef.current = { id, selected: anchor.selected };
			return;
		}
		const next = !selected(id);
		flip(id);
		anchorRef.current = { id, selected: next };
	}, []);

	const handleMouseDown = useCallback((event) => {
		if (event.shiftKey) event.preventDefault();
	}, []);

	return { handleToggle, handleMouseDown };
};

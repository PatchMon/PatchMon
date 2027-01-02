const DIALOG = '[role="dialog"], [aria-modal="true"]';

export const isOverlayOpen = () =>
	[...document.querySelectorAll(`${DIALOG}, .fixed.inset-0`)].some((el) => {
		const cs = getComputedStyle(el);
		if (cs.display === "none" || cs.visibility === "hidden") return false;
		if (el.matches(DIALOG)) return true;
		return (
			el.getClientRects().length > 0 &&
			cs.pointerEvents !== "none" &&
			Number.parseInt(cs.zIndex, 10) >= 50
		);
	});

import { useEffect } from "react";

export const FADE_PX = 28;
export const SETTLE_MS = 280;

export const bringCurrentIntoView = (pane) => {
	const item = [
		...(pane?.querySelectorAll('[aria-current="page"]') ?? []),
	].find((el) => !el.closest("[inert]"));
	if (!item) return;
	const p = pane.getBoundingClientRect();
	const i = item.getBoundingClientRect();
	if (p.height === 0 || i.height === 0) return;
	if (i.top < p.top) pane.scrollTop -= p.top - i.top;
	else if (i.bottom > p.bottom - FADE_PX) {
		pane.scrollTop += i.bottom - (p.bottom - FADE_PX);
	}
};

export const useCurrentItemInView = (paneRef, enabled, key) => {
	// biome-ignore lint/correctness/useExhaustiveDependencies: key re-runs this when the route or the menu changes
	useEffect(() => {
		if (!enabled) return undefined;
		bringCurrentIntoView(paneRef.current);
		const timer = setTimeout(
			() => bringCurrentIntoView(paneRef.current),
			SETTLE_MS,
		);
		return () => clearTimeout(timer);
	}, [paneRef, enabled, key]);
};

import { useCallback, useSyncExternalStore } from "react";

export const DESKTOP_QUERY = "(min-width: 768px)";

const supportsMatchMedia = () =>
	typeof window !== "undefined" && typeof window.matchMedia === "function";

export const useMediaQuery = (query, defaultValue = false) => {
	const subscribe = useCallback(
		(onChange) => {
			if (!supportsMatchMedia()) return () => {};
			const mql = window.matchMedia(query);
			if (typeof mql.addEventListener === "function") {
				mql.addEventListener("change", onChange);
				return () => mql.removeEventListener("change", onChange);
			}
			mql.addListener?.(onChange);
			return () => mql.removeListener?.(onChange);
		},
		[query],
	);
	const getSnapshot = useCallback(
		() =>
			supportsMatchMedia() ? window.matchMedia(query).matches : defaultValue,
		[query, defaultValue],
	);
	const getServerSnapshot = useCallback(() => defaultValue, [defaultValue]);
	return useSyncExternalStore(subscribe, getSnapshot, getServerSnapshot);
};

export const useIsDesktop = () => useMediaQuery(DESKTOP_QUERY, true);

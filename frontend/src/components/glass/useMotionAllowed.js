import { useEffect, useState } from "react";
import { useThemeOptional } from "../../contexts/ThemeContext";

const QUERY = "(prefers-reduced-motion: reduce)";

const osPrefersReduced = () =>
	typeof window !== "undefined" &&
	typeof window.matchMedia === "function" &&
	window.matchMedia(QUERY).matches;

export const useMotionAllowed = () => {
	const theme = useThemeOptional();
	const [osReduced, setOsReduced] = useState(osPrefersReduced);

	useEffect(() => {
		if (typeof window.matchMedia !== "function") return undefined;
		const mql = window.matchMedia(QUERY);
		const onChange = () => setOsReduced(mql.matches);
		mql.addEventListener?.("change", onChange);
		return () => mql.removeEventListener?.("change", onChange);
	}, []);

	return Boolean(theme?.isGlass && !theme.reduceMotion && !osReduced);
};

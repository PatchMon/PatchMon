import { useRef } from "react";
import { useTheme } from "../../contexts/ThemeContext";
import { useSlidingIndicator } from "../../hooks/useSlidingIndicator";

export const SEGMENT_ACTIVE_SELECTOR =
	'[data-active="true"], [aria-selected="true"], [aria-pressed="true"], [aria-current="page"]';

export const useGlassSegmented = (deps = []) => {
	const ref = useRef(null);
	const { isGlass } = useTheme();
	const rect = useSlidingIndicator(ref, isGlass, deps, {
		selector: SEGMENT_ACTIVE_SELECTOR,
	});

	const indicator = isGlass ? (
		<span
			aria-hidden="true"
			className="glass-segmented-indicator"
			style={
				rect
					? {
							width: rect.width,
							height: rect.height,
							transform: `translate3d(${rect.left}px, ${rect.top}px, 0)`,
						}
					: { opacity: 0 }
			}
		/>
	) : null;

	return { ref, indicator };
};

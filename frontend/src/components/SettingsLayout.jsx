import { useLayoutEffect, useRef } from "react";
import { Outlet, useLocation } from "react-router-dom";
import { useTheme } from "../contexts/ThemeContext";
import PageHeader from "./layout/PageHeader";
import { settingsTitle, useSettingsNavigation } from "./settings/settingsNav";

const SettingsLayout = ({ children }) => {
	const content = children ?? <Outlet />;
	const location = useLocation();
	const { isGlass, reduceMotion } = useTheme();
	const contentRef = useRef(null);
	const { items, activeHref } = useSettingsNavigation();

	// biome-ignore lint/correctness/useExhaustiveDependencies: replays the entrance on each sub-route
	useLayoutEffect(() => {
		const el = contentRef.current;
		if (!isGlass || reduceMotion || !el?.animate) return;
		if (window.matchMedia?.("(prefers-reduced-motion: reduce)").matches) return;
		el.animate(
			[
				{ opacity: 0, translate: "0 8px" },
				{ opacity: 1, translate: "0 0" },
			],
			{ duration: 320, easing: "cubic-bezier(0.22, 1, 0.36, 1)" },
		);
	}, [location.pathname, isGlass, reduceMotion]);

	return (
		<>
			<PageHeader title={settingsTitle(items, activeHref)} />
			<div
				ref={contentRef}
				className="bg-white dark:bg-secondary-800 border border-secondary-200 dark:border-secondary-600 rounded-lg p-4"
			>
				{content}
			</div>
		</>
	);
};

export default SettingsLayout;

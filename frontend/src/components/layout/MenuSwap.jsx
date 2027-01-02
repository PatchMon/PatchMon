import { useEffect, useState } from "react";

export const MENU_SWAP_MS = 260;

const reducedMotion = () =>
	document.documentElement.dataset.reduceMotion === "true" ||
	Boolean(window.matchMedia?.("(prefers-reduced-motion: reduce)").matches);

const MenuSwap = ({
	mode,
	depth,
	renderPanel,
	as: Tag = "div",
	className = "",
	panelClassName = "",
}) => {
	const [state, setState] = useState({ mode, prev: null, forward: true });

	if (state.mode !== mode) {
		setState({
			mode,
			prev: reducedMotion() ? null : state.mode,
			forward: depth(mode) >= depth(state.mode),
		});
	}

	useEffect(() => {
		if (!state.prev) return undefined;
		const timer = setTimeout(
			() => setState((s) => ({ ...s, prev: null })),
			MENU_SWAP_MS * 4,
		);
		return () => clearTimeout(timer);
	}, [state.prev]);

	const dir = state.forward ? "forward" : "back";

	return (
		<div className={`relative overflow-x-clip ${className}`}>
			<Tag
				key={state.mode}
				className={`${panelClassName} ${state.prev ? `menu-swap-in-${dir}` : ""}`}
				onAnimationEnd={(e) => {
					if (e.target === e.currentTarget)
						setState((s) => (s.prev ? { ...s, prev: null } : s));
				}}
			>
				{renderPanel(state.mode)}
			</Tag>
			{state.prev && (
				<Tag
					key={`prev-${state.prev}`}
					aria-hidden="true"
					inert=""
					className={`${panelClassName} menu-swap-out-${dir} pointer-events-none absolute inset-0 overflow-hidden`}
				>
					{renderPanel(state.prev)}
				</Tag>
			)}
		</div>
	);
};

export default MenuSwap;

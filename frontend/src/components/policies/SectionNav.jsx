import { useCallback, useEffect, useRef, useState } from "react";

const OFFSET = 140;

export const pickActive = (positions, offset = OFFSET) => {
	let active = positions[0]?.id ?? null;
	for (const p of positions) {
		if (p.top - offset <= 0) active = p.id;
	}
	return active;
};

const prefersReducedMotion = () =>
	document.documentElement.dataset.reduceMotion === "true" ||
	window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

export const useSectionNav = (ids) => {
	const [active, setActive] = useState(ids[0] ?? null);
	const signature = ids.join("|");
	const frame = useRef(0);

	// biome-ignore lint/correctness/useExhaustiveDependencies: signature is the stable form of ids
	useEffect(() => {
		const measure = () => {
			frame.current = 0;
			const positions = ids
				.map((id) => {
					const el = document.getElementById(id);
					return el ? { id, top: el.getBoundingClientRect().top } : null;
				})
				.filter(Boolean);
			if (positions.length === 0) return;
			const atBottom =
				window.innerHeight + window.scrollY >=
				document.documentElement.scrollHeight - 4;
			setActive(
				atBottom ? positions[positions.length - 1].id : pickActive(positions),
			);
		};
		const onScroll = () => {
			if (!frame.current) frame.current = requestAnimationFrame(measure);
		};
		measure();
		window.addEventListener("scroll", onScroll, { passive: true });
		window.addEventListener("resize", onScroll);
		return () => {
			window.removeEventListener("scroll", onScroll);
			window.removeEventListener("resize", onScroll);
			if (frame.current) cancelAnimationFrame(frame.current);
		};
	}, [signature]);

	const goTo = useCallback((id) => {
		const el = document.getElementById(id);
		if (!el) return;
		el.scrollIntoView({
			behavior: prefersReducedMotion() ? "auto" : "smooth",
			block: "start",
		});
		setActive(id);
		const heading = el.querySelector("h2");
		if (heading) {
			heading.setAttribute("tabindex", "-1");
			heading.focus({ preventScroll: true });
		}
		if (window.history?.replaceState) {
			window.history.replaceState(
				window.history.state,
				"",
				`${window.location.pathname}${window.location.search}#${id}`,
			);
		}
	}, []);

	return { active, goTo };
};

const SectionNav = ({ sections, active, onSelect, label = "Sections" }) => (
	<nav
		aria-label={label}
		className="sticky top-[calc(var(--app-header-h,3.5rem)+0.5rem)] z-20 -mx-4 px-4 sm:mx-0 sm:px-0 lg:z-auto"
	>
		<ul className="flex gap-1 overflow-x-auto scrollbar-hide rounded-xl bg-secondary-50/90 dark:bg-secondary-900/90 p-1 shadow-sm backdrop-blur lg:flex-col lg:overflow-visible lg:bg-transparent lg:dark:bg-transparent lg:p-0 lg:shadow-none lg:backdrop-blur-none">
			{sections.map((s) => {
				const isActive = s.id === active;
				const Icon = s.icon;
				return (
					<li key={s.id} className="flex-shrink-0">
						<button
							type="button"
							aria-current={isActive ? "true" : undefined}
							onClick={() => onSelect(s.id)}
							className={`flex w-full items-center gap-2 whitespace-nowrap rounded-md px-3 text-sm font-medium transition-colors min-h-[44px] lg:min-h-[36px] focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 ${
								isActive
									? "bg-primary-100 text-primary-900 dark:bg-primary-600 dark:text-white"
									: "text-secondary-600 hover:text-secondary-900 hover:bg-secondary-100 dark:text-secondary-300 dark:hover:text-white dark:hover:bg-secondary-700"
							}`}
						>
							{Icon && <Icon className="h-4 w-4 flex-shrink-0" />}
							<span>{s.label}</span>
							{s.error && (
								<span className="ml-auto inline-flex h-5 min-w-5 items-center justify-center rounded px-1 text-xs font-semibold bg-danger-100 text-danger-700 dark:bg-danger-900 dark:text-danger-200">
									!<span className="sr-only">, has errors</span>
								</span>
							)}
						</button>
					</li>
				);
			})}
		</ul>
	</nav>
);

export default SectionNav;

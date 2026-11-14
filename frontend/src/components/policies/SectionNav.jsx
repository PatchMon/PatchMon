import { useCallback, useEffect, useRef, useState } from "react";
import { useScrollEdges } from "../../hooks/useScrollEdges";

const OFFSET = 220;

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

const HOLD_MS = 1000;
const SETTLE_MS = 1500;
const USER_INPUT = ["wheel", "touchstart", "keydown", "pointerdown"];

export const withoutTab = (search) => {
	const params = new URLSearchParams(search);
	params.delete("tab");
	const rest = params.toString();
	return rest ? `?${rest}` : "";
};

export const useSectionNav = (ids) => {
	const [active, setActive] = useState(ids[0] ?? null);
	const signature = ids.join("|");
	const frame = useRef(0);
	const held = useRef({ id: null, until: 0 });
	const settling = useRef(null);

	// biome-ignore lint/correctness/useExhaustiveDependencies: signature is the stable form of ids
	useEffect(() => {
		const measure = () => {
			frame.current = 0;
			if (held.current.id && Date.now() < held.current.until) {
				setActive(held.current.id);
				return;
			}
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

	useEffect(() => () => settling.current?.(), []);

	const goTo = useCallback((id, { settle = false } = {}) => {
		const el = document.getElementById(id);
		if (!el) return;
		const smooth = !settle && !prefersReducedMotion();
		el.scrollIntoView({ behavior: smooth ? "smooth" : "auto", block: "start" });
		held.current = { id, until: Date.now() + HOLD_MS };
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
				`${window.location.pathname}${withoutTab(window.location.search)}#${id}`,
			);
		}
		settling.current?.();
		if (!settle || typeof ResizeObserver === "undefined") return;
		const observer = new ResizeObserver(() => {
			const target = document.getElementById(id);
			if (target) target.scrollIntoView({ behavior: "auto", block: "start" });
		});
		const stop = () => {
			observer.disconnect();
			held.current.until = 0;
			clearTimeout(timer);
			for (const t of USER_INPUT) window.removeEventListener(t, stop);
			settling.current = null;
		};
		const timer = setTimeout(stop, SETTLE_MS);
		observer.observe(document.body);
		for (const t of USER_INPUT)
			window.addEventListener(t, stop, { passive: true, once: true });
		held.current.until = Date.now() + SETTLE_MS;
		settling.current = stop;
	}, []);

	return { active, goTo };
};

export const scrollLeftFor = (strip, item) => {
	const start = item.offsetLeft - strip.offsetLeft;
	const end = start + item.offsetWidth;
	if (start < strip.scrollLeft) return Math.max(0, start - 8);
	if (end > strip.scrollLeft + strip.clientWidth)
		return end - strip.clientWidth + 8;
	return strip.scrollLeft;
};

const fade = (start, end) => {
	if (!start && !end) return undefined;
	const l = start ? "transparent, #000 24px" : "#000";
	const r = end ? "#000 calc(100% - 32px), transparent" : "#000";
	const image = `linear-gradient(to right, ${l}, ${r})`;
	return { maskImage: image, WebkitMaskImage: image };
};

const SectionNav = ({ sections, active, onSelect, label = "Sections" }) => {
	const strip = useRef(null);
	const edges = useScrollEdges(strip);

	// biome-ignore lint/correctness/useExhaustiveDependencies: runs again whenever the active section changes
	useEffect(() => {
		const el = strip.current;
		if (!el || el.scrollWidth <= el.clientWidth) return;
		const item = el.querySelector('[aria-current="true"]')?.closest("li");
		if (!item) return;
		const left = scrollLeftFor(el, item);
		if (left !== el.scrollLeft) {
			el.scrollTo({
				left,
				behavior: prefersReducedMotion() ? "auto" : "smooth",
			});
		}
	}, [active]);

	return (
		<nav aria-label={label} className="min-w-0">
			<ul
				ref={strip}
				style={fade(edges.start, edges.end)}
				className="flex gap-1 overflow-x-auto scrollbar-hide rounded-xl bg-[var(--glass-surface-solid,#ffffff)] dark:bg-[var(--glass-surface-solid,#1e293b)] p-1 shadow-md ring-1 ring-secondary-200 dark:ring-secondary-700 lg:flex-col lg:overflow-visible lg:bg-transparent lg:dark:bg-transparent lg:ring-0 lg:p-0 lg:shadow-none"
			>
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
									s.indent ? "lg:pl-9 lg:text-[13px]" : ""
								} ${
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
};

export default SectionNav;

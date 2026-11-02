import { Search } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { flushSync } from "react-dom";

const CollapsibleSearch = ({
	value,
	onChange,
	placeholder,
	label = "Search",
}) => {
	const [expanded, setExpanded] = useState(Boolean(value));
	const inputRef = useRef(null);
	const buttonRef = useRef(null);
	const pointerDownRef = useRef(false);
	const deferredCollapseRef = useRef(null);
	const cancelDeferredCollapse = () => {
		deferredCollapseRef.current?.();
		deferredCollapseRef.current = null;
	};
	useEffect(() => {
		const down = () => {
			pointerDownRef.current = true;
		};
		const up = () => {
			pointerDownRef.current = false;
		};
		document.addEventListener("pointerdown", down, true);
		document.addEventListener("pointerup", up, true);
		document.addEventListener("pointercancel", up, true);
		document.addEventListener("contextmenu", up, true);
		window.addEventListener("blur", up);
		return () => {
			document.removeEventListener("pointerdown", down, true);
			document.removeEventListener("pointerup", up, true);
			document.removeEventListener("pointercancel", up, true);
			document.removeEventListener("contextmenu", up, true);
			window.removeEventListener("blur", up);
			deferredCollapseRef.current?.();
			deferredCollapseRef.current = null;
		};
	}, []);
	const searchOpen = expanded || value !== "";

	return (
		<div
			className={`w-full md:w-auto md:min-w-0 md:basis-[11rem] md:transition-[flex-grow] md:duration-[260ms] md:ease-[var(--glass-ease)] motion-reduce:transition-none ${searchOpen ? "md:grow" : "md:grow-0"}`}
		>
			<button
				ref={buttonRef}
				type="button"
				onClick={() => {
					flushSync(() => setExpanded(true));
					inputRef.current?.focus();
				}}
				aria-label={label}
				className={`btn-outline items-center justify-start text-left gap-2 px-3 w-full whitespace-nowrap md:h-[38px] min-h-[44px] md:min-h-0 text-sm ${searchOpen ? "hidden" : "hidden md:flex"}`}
			>
				<Search className="h-4 w-4 flex-shrink-0" />
				<span>{label}</span>
			</button>
			<div className={`relative ${searchOpen ? "" : "md:hidden"}`}>
				<Search className="absolute left-3 top-1/2 transform -translate-y-1/2 h-4 w-4 text-secondary-400 dark:text-white" />
				<input
					ref={inputRef}
					type="text"
					aria-label={label}
					placeholder={placeholder}
					value={value}
					onChange={(e) => {
						cancelDeferredCollapse();
						onChange(e.target.value);
					}}
					onFocus={() => {
						cancelDeferredCollapse();
						setExpanded(true);
					}}
					onBlur={() => {
						cancelDeferredCollapse();
						if (!pointerDownRef.current) {
							setExpanded(false);
							return;
						}
						const collapse = () => {
							cancelDeferredCollapse();
							setExpanded(false);
						};
						document.addEventListener("pointerup", collapse, true);
						document.addEventListener("pointercancel", collapse, true);
						deferredCollapseRef.current = () => {
							document.removeEventListener("pointerup", collapse, true);
							document.removeEventListener("pointercancel", collapse, true);
						};
					}}
					onKeyDown={(e) => {
						if (e.key === "Escape") {
							cancelDeferredCollapse();
							onChange("");
							flushSync(() => setExpanded(false));
							buttonRef.current?.focus();
						}
					}}
					className="pl-10 pr-4 py-2 md:py-0 md:h-[38px] min-h-[44px] md:min-h-0 w-full min-w-0 border border-secondary-300 dark:border-secondary-600 rounded-lg focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white placeholder-secondary-500 dark:placeholder-secondary-400"
				/>
			</div>
		</div>
	);
};

export default CollapsibleSearch;

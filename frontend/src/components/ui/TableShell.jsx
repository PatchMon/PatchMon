import { forwardRef, useCallback, useRef } from "react";
import ScrollFades from "./ScrollFades";

const TableShell = forwardRef(
	({ className = "", flow = false, unbounded = false, children }, ref) => {
		const scrollerRef = useRef(null);
		const setRef = useCallback(
			(node) => {
				scrollerRef.current = node;
				if (typeof ref === "function") ref(node);
				else if (ref) ref.current = node;
			},
			[ref],
		);

		if (flow) {
			return (
				<div
					ref={setRef}
					className={`table-shell table-shell-flow ${className}`.trim()}
				>
					{children}
				</div>
			);
		}

		return (
			<div className={`table-frame ${className}`.trim()}>
				<div
					ref={setRef}
					className={`table-shell${unbounded ? " table-shell-unbounded" : ""}`}
				>
					{children}
				</div>
				<ScrollFades scrollerRef={scrollerRef} />
			</div>
		);
	},
);

TableShell.displayName = "TableShell";

export default TableShell;

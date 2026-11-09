import { useScrollEdges } from "../../hooks/useScrollEdges";

const ScrollFades = ({ scrollerRef, inset = 0 }) => {
	const { start, end, right, bottom } = useScrollEdges(scrollerRef);
	const vertical = { top: inset, bottom: inset + bottom };
	return (
		<>
			<div
				aria-hidden="true"
				data-visible={start}
				data-scroll-fade="start"
				className="scroll-fade scroll-fade-start rounded-l-xl"
				style={{ ...vertical, left: inset }}
			/>
			<div
				aria-hidden="true"
				data-visible={end}
				data-scroll-fade="end"
				className="scroll-fade scroll-fade-end rounded-r-xl"
				style={{ ...vertical, right: inset + right }}
			/>
		</>
	);
};

export default ScrollFades;

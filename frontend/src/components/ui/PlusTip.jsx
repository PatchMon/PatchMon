import Tooltip from "./Tooltip";

const PlusTip = ({ number, text, side, children = "+", className = "" }) => (
	<Tooltip content={text} side={side}>
		<button
			type="button"
			aria-label={`${number ? `At least ${number}. ` : ""}${text}`}
			className={`relative z-10 cursor-help rounded font-[inherit] focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 before:absolute before:-inset-3 md:before:-inset-1 ${className}`}
		>
			{children}
		</button>
	</Tooltip>
);

export default PlusTip;

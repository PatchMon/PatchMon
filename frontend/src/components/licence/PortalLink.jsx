import { usePortalClick } from "../../contexts/PortalLinksContext";

// href is the plain link: it is what opens when the signed-in one cannot be used.
const PortalLink = ({
	href,
	screen,
	reference,
	onClick,
	className,
	children,
}) => (
	<a
		href={href}
		target="_blank"
		rel="noopener noreferrer"
		onClick={usePortalClick({ href, screen, reference, onClick })}
		className={className}
	>
		{children}
		<span className="sr-only"> (opens in a new tab)</span>
	</a>
);

export default PortalLink;

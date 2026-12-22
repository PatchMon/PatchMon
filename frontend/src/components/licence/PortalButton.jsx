import { ExternalLink } from "lucide-react";
import { usePortalClick } from "../../contexts/PortalLinksContext";

const PortalButton = ({
	href,
	screen,
	reference,
	primary = false,
	onClick,
	children,
}) => (
	<a
		href={href}
		target="_blank"
		rel="noopener noreferrer"
		onClick={usePortalClick({ href, screen, reference, onClick })}
		className={`${primary ? "btn-primary" : "btn-outline"} inline-flex min-h-[44px] w-fit items-center gap-2`}
	>
		{children}
		<ExternalLink className="h-4 w-4" aria-hidden="true" />
		<span className="sr-only">(opens in a new tab)</span>
	</a>
);

export default PortalButton;

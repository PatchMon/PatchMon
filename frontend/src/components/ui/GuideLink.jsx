import { ExternalLink } from "lucide-react";

const GuideLink = ({ href, children }) => (
	<a
		href={href}
		target="_blank"
		rel="noopener noreferrer"
		className="flex w-fit items-center gap-1 min-h-[44px] md:min-h-0 text-sm font-medium text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 hover:underline"
	>
		{children}
		<ExternalLink className="h-3.5 w-3.5 flex-shrink-0" />
		<span className="sr-only">(opens in a new tab)</span>
	</a>
);

export default GuideLink;

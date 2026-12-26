import { RefreshCw } from "lucide-react";

const LoadingBlock = ({ className = "h-64" }) => (
	<div
		className={`page-fallback-delayed flex items-center justify-center ${className}`}
	>
		<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
	</div>
);

export default LoadingBlock;

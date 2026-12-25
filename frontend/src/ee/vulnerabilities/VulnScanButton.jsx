import { RefreshCw, ScanSearch } from "lucide-react";
import Tooltip from "../../components/ui/Tooltip";

const VulnScanButton = ({ canManage, readOnly, scan }) => {
	if (!canManage) return null;
	if (readOnly) {
		return (
			<Tooltip
				content="Your licence for vulnerability scanning is read-only"
				side="bottom"
			>
				<span className="inline-flex">
					<button
						type="button"
						disabled
						className="btn-primary flex items-center gap-2 min-h-[44px] md:min-h-0 pointer-events-none disabled:opacity-50"
					>
						<ScanSearch className="h-4 w-4" />
						<span className="hidden md:inline">Scan now</span>
					</button>
				</span>
			</Tooltip>
		);
	}
	return (
		<button
			type="button"
			onClick={() => scan.run({ all: true })}
			disabled={scan.isPending}
			aria-label="Scan all hosts now"
			className="btn-primary flex items-center gap-2 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
		>
			{scan.isPending ? (
				<RefreshCw className="h-4 w-4 animate-spin" />
			) : (
				<ScanSearch className="h-4 w-4" />
			)}
			<span className="hidden md:inline">Scan now</span>
		</button>
	);
};

export default VulnScanButton;

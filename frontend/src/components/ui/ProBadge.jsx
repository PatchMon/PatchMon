import { useAuth } from "../../contexts/AuthContext";
import { editionBadge, PRO_EDITION } from "../../utils/edition";

const BASE =
	"inline-flex shrink-0 select-none items-center rounded-full px-2 py-0.5 text-[10px] font-semibold uppercase leading-none tracking-wide ring-1 ring-inset";

const COMPACT =
	"max-h-[22px] max-w-10 select-none overflow-hidden rounded-md px-1 py-0.5 text-center text-[9px] font-semibold uppercase leading-none tracking-wide whitespace-normal break-normal line-clamp-2 ring-1 ring-inset";

const PRO_CLASSES =
	"bg-gradient-to-br from-primary-600 to-primary-700 text-white ring-primary-800/40 dark:ring-white/25";

const CE_CLASSES =
	"bg-warning-100 text-warning-800 ring-warning-300 dark:bg-warning-900 dark:text-warning-200 dark:ring-warning-700";

const ProBadge = ({ className = "", compact = false }) => {
	const { entitlements } = useAuth();
	const badge = editionBadge(entitlements);
	if (!badge) return null;
	const tone = entitlements.edition === PRO_EDITION ? PRO_CLASSES : CE_CLASSES;
	return (
		<span
			role="img"
			aria-label={badge.title}
			title={badge.title}
			className={`${compact ? COMPACT : BASE} ${tone} ${className}`}
		>
			<span aria-hidden="true">{badge.label}</span>
		</span>
	);
};

export default ProBadge;

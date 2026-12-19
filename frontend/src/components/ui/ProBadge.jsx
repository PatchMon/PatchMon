import { useAuth } from "../../contexts/AuthContext";
import {
	COMMUNITY_REGISTERED_LABEL,
	compactBadgeLabel,
	editionBadge,
	PRO_EDITION,
} from "../../utils/edition";

const BASE =
	"block max-w-[4.75rem] shrink-0 select-none truncate rounded-full px-1.5 py-0.5 text-[9px] font-semibold uppercase leading-none tracking-wide ring-1 ring-inset";

const COMPACT =
	"block max-w-10 select-none truncate rounded-full px-1 py-0.5 text-center text-[8px] font-semibold uppercase leading-none tracking-wide ring-1 ring-inset";

const PRO_CLASSES =
	"bg-gradient-to-br from-primary-600 to-primary-700 text-white ring-primary-800/40 dark:ring-white/25";

const CE_CLASSES =
	"bg-warning-100 text-warning-800 ring-warning-300 dark:bg-warning-900 dark:text-warning-200 dark:ring-warning-700";

const ProBadge = ({ className = "", compact = false }) => {
	const { entitlements } = useAuth();
	const badge = editionBadge(entitlements);
	if (!badge) return null;
	const shortLabel =
		badge.label === COMMUNITY_REGISTERED_LABEL ? "Registered" : badge.label;
	const tone =
		badge.community || entitlements.edition !== PRO_EDITION
			? CE_CLASSES
			: PRO_CLASSES;
	return (
		<span
			role="img"
			aria-label={badge.title}
			title={badge.title}
			className={`${compact ? COMPACT : BASE} ${tone} ${className}`}
		>
			<span aria-hidden="true">
				{compact ? compactBadgeLabel(badge.label) : shortLabel}
			</span>
		</span>
	);
};

export default ProBadge;

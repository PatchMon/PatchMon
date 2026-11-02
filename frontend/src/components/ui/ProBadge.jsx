import { EDITION_LABEL } from "../../utils/edition";

const ProBadge = ({ className = "" }) => (
	<span
		role="img"
		aria-label={`PatchMon ${EDITION_LABEL}`}
		title={`PatchMon ${EDITION_LABEL}`}
		className={`inline-flex shrink-0 select-none items-center rounded-full bg-gradient-to-br from-primary-600 to-primary-700 px-2 py-0.5 text-[10px] font-semibold uppercase leading-none tracking-wide text-white ring-1 ring-inset ring-primary-800/40 dark:ring-white/25 ${className}`}
	>
		<span aria-hidden="true">{EDITION_LABEL}</span>
	</span>
);

export default ProBadge;

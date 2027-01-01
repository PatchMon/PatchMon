import { useQuery } from "@tanstack/react-query";
import { useAuth } from "../../contexts/AuthContext";
import { useInWorkspace } from "../../ee/msp/workspaces/useInWorkspace";
import { licenseStatusQuery } from "../../queries/pageQueries";
import {
	COMMUNITY_REGISTERED_LABEL,
	editionText,
	managerName,
} from "../../utils/edition";
import {
	daysText,
	offlineDaysLeft,
	TRIAL_WARNING_DAYS,
	trialDaysLeft,
} from "../../utils/licenceDisplay";

export const LICENCE_NAV_HREF = "/settings/licence";

export { canOpenLicencePage } from "../../utils/serverPageAccess";

export const licenceEditionText = (entitlements) =>
	managerName(entitlements)
		? "Managed"
		: editionText(entitlements).replace(
				COMMUNITY_REGISTERED_LABEL,
				"Registered",
			);

const SEVERITY_RANK = { info: 0, warning: 1, danger: 2 };

export const licenceNavStatus = (status) => {
	if (!status) return null;
	const found = [];
	if (status.seats?.over || (status.flags ?? []).includes("over_limit")) {
		found.push({ text: "Over limit", severity: "danger" });
	}
	const termEnding = (status.online?.notices ?? []).some(
		(n) => n?.code === "term_ending",
	);
	const live = status.state === "active" || status.state === "grace";
	if (status.trial && !live && status.state !== "unlicensed") {
		found.push({ text: "Trial ended", severity: "danger" });
	} else if (!status.trial && status.state === "read_only") {
		found.push({ text: "Read-only", severity: "danger" });
	}
	const term = offlineDaysLeft(status) ?? status.days_left?.term;
	if (
		!status.trial &&
		(termEnding || offlineDaysLeft(status) !== null) &&
		Number.isInteger(term)
	) {
		found.push({
			text: `Expires in ${daysText(term)}`,
			severity: term <= TRIAL_WARNING_DAYS ? "danger" : "warning",
		});
	}
	const grace = status.days_left?.grace;
	if (
		!status.trial &&
		status.state === "grace" &&
		status.licence?.mode === "offline" &&
		Number.isInteger(grace)
	) {
		found.push({ text: `Grace: ${daysText(grace)} left`, severity: "danger" });
	}
	if (status.trial && (status.state === "active" || status.state === "grace")) {
		const left = trialDaysLeft(status);
		if (Number.isInteger(left)) {
			found.push({
				text: `Trial: ${daysText(left)} left`,
				severity: left <= TRIAL_WARNING_DAYS ? "warning" : "info",
			});
		}
	}
	if (found.length === 0) return null;
	return found.reduce((best, s) =>
		SEVERITY_RANK[s.severity] > SEVERITY_RANK[best.severity] ? s : best,
	);
};

export const licenceNavLabel = (edition, status) =>
	[`Licence${edition ? `: ${edition}` : ""}`, status?.text]
		.filter(Boolean)
		.join(". ");

export const useLicenceNav = () => {
	const { entitlements, canManageLicense } = useAuth();
	const inWorkspace = useInWorkspace();
	const mayReadStatus = canManageLicense() && !inWorkspace;
	const { data } = useQuery({
		...licenseStatusQuery,
		enabled: mayReadStatus,
		staleTime: 5 * 60 * 1000,
	});
	const edition = inWorkspace ? null : licenceEditionText(entitlements);
	const status = mayReadStatus ? licenceNavStatus(data) : null;
	const named = managerName(entitlements) ? editionText(entitlements) : edition;
	return { edition, status, label: licenceNavLabel(named, status) };
};

const TEXT_CLASS = {
	info: "text-primary-600 dark:text-primary-300",
	warning: "text-warning-700 dark:text-warning-300",
	danger: "text-danger-600 dark:text-danger-400",
};

const DOT_CLASS = {
	warning: "bg-warning-500",
	danger: "bg-danger-500",
};

export const LicenceNavText = ({ edition, status, active = false }) => (
	<span className="flex min-w-0 flex-1 flex-col leading-tight">
		<span className="flex min-w-0 items-baseline gap-1.5">
			<span className="shrink-0">Licence</span>
			{edition && (
				<span
					data-testid="licence-nav-edition"
					className={`min-w-0 truncate text-xs font-normal ${
						active ? "opacity-80" : "text-secondary-500 dark:text-white/60"
					}`}
				>
					{edition}
				</span>
			)}
		</span>
		{status && (
			<span
				data-testid="licence-nav-status"
				data-severity={status.severity}
				className={`truncate text-xs font-medium ${
					active ? "" : TEXT_CLASS[status.severity]
				}`}
			>
				{status.text}
			</span>
		)}
	</span>
);

export const LicenceNavDot = ({ status }) =>
	status && DOT_CLASS[status.severity] ? (
		<span
			data-testid="licence-nav-dot"
			data-severity={status.severity}
			aria-hidden="true"
			className={`absolute right-1 top-1 h-2 w-2 rounded-full ring-2 ring-white dark:ring-secondary-800 ${DOT_CLASS[status.severity]}`}
		/>
	) : null;

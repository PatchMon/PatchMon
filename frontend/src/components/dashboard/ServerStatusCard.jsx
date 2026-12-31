import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, CheckCircle2, HelpCircle } from "lucide-react";
import { useAuth } from "../../contexts/AuthContext";
import {
	licenseStatusQuery,
	serverHealthQuery,
} from "../../queries/pageQueries";
import { countText, poolUsageText } from "../../utils/licenceDisplay";
import { LOOKUPS_POOL } from "../licence/PlanComparison";
import { ChartCardHeader } from "../ui/CardLinkIcon";

const STATES = {
	ok: {
		icon: CheckCircle2,
		text: "Healthy",
		className: "text-success-700 dark:text-success-400",
	},
	unhealthy: {
		icon: AlertTriangle,
		text: "Unhealthy",
		className: "text-danger-700 dark:text-danger-400",
	},
	unknown: {
		icon: HelpCircle,
		text: "Unknown",
		className: "text-secondary-600 dark:text-secondary-300",
	},
};

const ServiceRow = ({ label, state }) => {
	const look = STATES[state];
	const Icon = look?.icon;
	return (
		<div className="flex items-center justify-between gap-3 py-2">
			<dt className="text-sm text-secondary-900 dark:text-white">{label}</dt>
			<dd
				className={`inline-flex items-center gap-1.5 text-sm font-medium ${look?.className ?? "text-secondary-600 dark:text-secondary-300"}`}
			>
				{Icon && <Icon className="h-4 w-4" aria-hidden="true" />}
				{look?.text ?? "Checking"}
			</dd>
		</div>
	);
};

const LookupsBar = ({ pool }) => {
	const share = Math.min(100, ((pool.used ?? 0) / pool.included) * 100);
	const over = pool.used > pool.included;
	return (
		<div className="mt-4 pt-4 border-t border-secondary-200 dark:border-secondary-600">
			<div className="flex flex-wrap items-baseline justify-between gap-x-3">
				<span className="text-sm text-secondary-900 dark:text-white">
					CVE lookups this month
				</span>
				{pool.used != null && (
					<span className="text-sm tabular-nums text-secondary-600 dark:text-secondary-300">
						{countText(pool.used)} of {countText(pool.included)}
					</span>
				)}
			</div>
			{pool.used != null && (
				<div
					role="progressbar"
					aria-label="CVE lookups used this month"
					aria-valuemin={0}
					aria-valuemax={100}
					aria-valuenow={Math.round(share)}
					aria-valuetext={`${countText(pool.used)} of ${countText(pool.included)} used`}
					className="mt-2 h-2 overflow-hidden rounded-full bg-secondary-200 dark:bg-secondary-600"
				>
					<div
						className={`h-full rounded-full ${over ? "bg-warning-500" : "bg-primary-600 dark:bg-primary-500"}`}
						style={{ width: `${share}%` }}
					/>
				</div>
			)}
			<p className="mt-1 text-xs text-secondary-500 dark:text-secondary-400">
				{poolUsageText(pool)}
			</p>
		</div>
	);
};

const ServerStatusCard = () => {
	const { permissions } = useAuth();
	const { data: health } = useQuery(serverHealthQuery);
	const canManageLicence = permissions?.can_manage_license === true;
	const { data: licence } = useQuery({
		...licenseStatusQuery,
		enabled: canManageLicence,
	});
	const pool = canManageLicence
		? licence?.pools?.find((p) => p?.key === LOOKUPS_POOL)
		: undefined;

	return (
		<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
			<ChartCardHeader title="PatchMon" />
			<dl className="divide-y divide-secondary-200 dark:divide-secondary-600">
				<ServiceRow label="Database" state={health?.database} />
				<ServiceRow label="Redis" state={health?.redis} />
			</dl>
			{Number.isFinite(pool?.included) && pool.included > 0 && (
				<LookupsBar pool={pool} />
			)}
		</div>
	);
};

export default ServerStatusCard;

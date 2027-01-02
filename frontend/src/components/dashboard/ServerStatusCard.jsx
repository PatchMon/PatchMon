import { useQuery } from "@tanstack/react-query";
import {
	AlertTriangle,
	ArrowUpCircle,
	CheckCircle2,
	HelpCircle,
} from "lucide-react";
import { Link } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import {
	licenseStatusQuery,
	serverHealthQuery,
	serverStatusQuery,
} from "../../queries/pageQueries";
import { formatBytes } from "../../utils/bytes";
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

const UPDATE_STATES = {
	current: { ...STATES.ok, text: "Up to date" },
	available: {
		icon: ArrowUpCircle,
		text: "Update available",
		className: "text-warning-700 dark:text-warning-400",
	},
	not_checked: { ...STATES.unknown, text: "Not checked" },
};

const CHECKING = {
	text: "Checking",
	className: "text-secondary-600 dark:text-secondary-300",
};

const ServiceRow = ({ label, look = CHECKING, detail, to, stretch }) => {
	const Icon = look.icon;
	const state = (
		<>
			{Icon && <Icon className="h-4 w-4 flex-shrink-0" aria-hidden="true" />}
			{look.text}
		</>
	);
	return (
		<div
			className={`py-2.5 ${stretch ? "flex flex-1 flex-col justify-center" : ""}`}
		>
			<div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
				<dt className="text-sm text-secondary-900 dark:text-white">{label}</dt>
				<dd className={`flex text-sm font-medium ${look.className}`}>
					{to ? (
						<Link
							to={to}
							className="-my-3 inline-flex items-center gap-1.5 rounded py-3 md:my-0 md:py-0 hover:underline focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-500"
						>
							{state}
						</Link>
					) : (
						<span className="inline-flex items-center gap-1.5">{state}</span>
					)}
				</dd>
			</div>
			{detail && (
				<dd className="mt-0.5 text-xs tabular-nums text-secondary-600 dark:text-secondary-300">
					{detail}
				</dd>
			)}
		</div>
	);
};

const joined = (...parts) => parts.filter(Boolean).join(", ");

const responseText = (ms) => {
	if (!Number.isFinite(ms)) return null;
	return ms < 1
		? "Answers in under 1 ms"
		: `Answers in ${Math.round(ms).toLocaleString("en-GB")} ms`;
};

const runningText = (seconds) => {
	if (!Number.isFinite(seconds)) return null;
	const minutes = Math.floor(seconds / 60);
	const hours = Math.floor(minutes / 60);
	const days = Math.floor(hours / 24);
	const [n, unit] =
		days > 0
			? [days, "day"]
			: hours > 0
				? [hours, "hour"]
				: [minutes, "minute"];
	return n === 0
		? "started just now"
		: `running for ${n.toLocaleString("en-GB")} ${unit}${n === 1 ? "" : "s"}`;
};

const updateLook = (update) => {
	const look = UPDATE_STATES[update?.state] ?? UPDATE_STATES.not_checked;
	return update?.state === "available" && update.latest_version
		? { ...look, text: `Update available: ${update.latest_version}` }
		: look;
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
	const maySeeFigures = permissions?.can_manage_settings === true;
	const { data: status } = useQuery({
		...serverStatusQuery,
		enabled: maySeeFigures,
	});
	const figures = maySeeFigures && status?.available ? status : null;
	const stretch = figures !== null;
	const databaseSize = formatBytes(figures?.database?.size_bytes);
	const redisMemory = formatBytes(figures?.redis?.used_memory_bytes);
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
			<dl
				className={`${stretch ? "flex flex-1 flex-col " : ""}divide-y divide-secondary-200 dark:divide-secondary-600`}
			>
				{figures && (
					<ServiceRow
						stretch
						label="PatchMon server"
						look={updateLook(figures.update)}
						to="/settings/server-version"
						detail={joined(
							figures.version && `Version ${figures.version}`,
							runningText(figures.uptime_seconds ?? 0),
						)}
					/>
				)}
				<ServiceRow
					stretch={stretch}
					label="Database"
					look={STATES[health?.database]}
					detail={joined(
						responseText(figures?.database?.response_ms),
						databaseSize && `${databaseSize} in size`,
					)}
				/>
				<ServiceRow
					stretch={stretch}
					label="Redis"
					look={STATES[health?.redis]}
					detail={joined(
						responseText(figures?.redis?.response_ms),
						redisMemory && `${redisMemory} of memory used`,
					)}
				/>
			</dl>
			{Number.isFinite(pool?.included) && pool.included > 0 && (
				<LookupsBar pool={pool} />
			)}
		</div>
	);
};

export default ServerStatusCard;

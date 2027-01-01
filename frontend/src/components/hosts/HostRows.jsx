import {
	AlertTriangle,
	CheckCircle,
	CheckSquare,
	Container,
	ExternalLink,
	FileWarning,
	Lock,
	Power,
	RotateCcw,
	Shield,
	Square,
} from "lucide-react";
import { memo } from "react";
import { Link } from "react-router-dom";
import {
	formatDate,
	formatLiveUptime,
	formatRelativeTime,
} from "../../utils/api";
import {
	hasConfigVersionMismatch,
	hasHostIdMismatch,
	hasIdentityConflict,
} from "../../utils/hostIdentity";
import {
	deriveReportingState,
	HOST_STATUS_TEXT,
	hasRejectedReport,
	isReadOnlyHost,
	READ_ONLY_LABEL,
	REPORT_REJECTED_LABEL,
} from "../../utils/hostStatus";
import { hostDownSeconds } from "../../utils/hostStatusSentence";
import {
	idLabel,
	KIND_LABELS,
	UNNAMED_HYPERVISOR,
} from "../../utils/hypervisorText";
import { getOSDisplayName, OSIcon } from "../../utils/osIcons.jsx";
import { rebootAvailability, withRebootHint } from "../../utils/rebootApi";
import HostStatusPills from "../HostStatusPills";
import {
	AgentVersionIndicators,
	ConfigVersionValue,
} from "../host/HostIdentity";
import HypervisorLogo from "../host/HypervisorLogo";
import InlineEdit from "../InlineEdit";
import InlineMultiGroupEdit from "../InlineMultiGroupEdit";
import InlineToggle from "../InlineToggle";
import {
	PatchRunStatusBadge,
	patchRunStatusLabel,
} from "../PatchRunStatusBadge";
import Tooltip from "../ui/Tooltip";
import { FavouriteStarButton } from "./FavouriteStar";

export const CENTRED_COLUMNS = new Set([
	"select",
	"auto_update",
	"ws_status",
	"integrations",
	"status",
	"needs_reboot",
	"updates",
	"security_updates",
	"actions",
]);

export const getColumnAlignment = (columnId) =>
	CENTRED_COLUMNS.has(columnId)
		? { text: "text-center", justify: "justify-center" }
		: { text: "text-left", justify: "justify-start" };

export const COLUMN_SORT_KEYS = {
	host: "friendlyName",
	hostname: "hostname",
	ip: "ip",
	group: "group",
	os: "os",
	os_version: "os_version",
	agent_version: "agent_version",
	config_version: "config_version",
	integrations: "integrations",
	status: "status",
	needs_reboot: "needs_reboot",
	uptime: "uptime",
	updates: "updates",
	security_updates: "security_updates",
	last_update: "last_update",
	last_patched: "last_patched",
	last_patch_status: "last_patch_status",
};

export const COLUMN_TITLES = {
	host: "Friendly name",
	hostname: "System hostname",
	ip: "IP address",
	agent_version: "Agent version",
	config_version: "Agent config version",
	auto_update: "Agent auto-update",
	ws_status: "WebSocket connection status",
	status: "Reporting status",
	needs_reboot: "Reboot required",
	security_updates: "Security updates",
	ssg_version: "SCAP Security Guide content version",
	last_update: "Last report received",
	last_patched: "Last completed patch run",
	last_patch_status: "Status of the newest patch run",
	hypervisor: "Hypervisor this host runs on",
	guest_id: "ID of this host on its hypervisor",
};

const HypervisorValue = ({ hypervisor }) => {
	const content = (
		<>
			<HypervisorLogo platform={hypervisor.platform} />
			<bdi>{hypervisor.node_name || UNNAMED_HYPERVISOR}</bdi>
		</>
	);
	return hypervisor.node_host_id ? (
		<Link
			to={`/hosts/${encodeURIComponent(hypervisor.node_host_id)}?tab=guests`}
			className="inline-flex items-center gap-2 text-secondary-900 dark:text-white hover:text-primary-600 dark:hover:text-primary-400 hover:underline"
		>
			{content}
		</Link>
	) : (
		<span className="inline-flex items-center gap-2 text-secondary-900 dark:text-white">
			{content}
		</span>
	);
};

const LastPatchStatus = ({ host, className = "" }) => (
	<Link
		to={`/patching/runs/${encodeURIComponent(host.last_patch_run.id)}`}
		aria-label={`Last patch run of ${host.friendly_name || "this host"}: ${patchRunStatusLabel(host.last_patch_run)}`}
		className={`inline-flex items-center rounded hover:brightness-95 focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-1 ${className}`}
	>
		<PatchRunStatusBadge run={host.last_patch_run} />
	</Link>
);

const NotLinked = () => (
	<span className="text-secondary-500 dark:text-secondary-300">Not linked</span>
);

export const CELL_DIVIDER =
	"border-l border-secondary-200/60 dark:border-white/5";

export const cellDivider = (columns, index) =>
	index === 0 ||
	(columns[index].id === "host" && columns[index - 1]?.id === "select")
		? ""
		: CELL_DIVIDER;

export const SELECT_COLUMN_WIDTH = 48;

const stickyCache = new WeakMap();

export const getStickyColumns = (columns) => {
	const cached = stickyCache.get(columns);
	if (cached) return cached;
	const sticky = {};
	let left = 0;
	let last = null;
	for (const [index, column] of columns.entries()) {
		const leads =
			(column.id === "select" && index === 0) ||
			(column.id === "host" && (index === 0 || last === "select"));
		if (!leads) break;
		sticky[column.id] = { left, className: "sticky-col" };
		left += SELECT_COLUMN_WIDTH;
		last = column.id;
	}
	if (last) sticky[last].className = "sticky-col sticky-col-edge";
	stickyCache.set(columns, sticky);
	return sticky;
};

export const stickyCellProps = (sticky, columnId) => {
	const entry = sticky[columnId];
	if (!entry) return { className: "", style: undefined };
	const style = { left: entry.left };
	if (columnId === "select") {
		style.width = SELECT_COLUMN_WIDTH;
		style.minWidth = SELECT_COLUMN_WIDTH;
	}
	return { className: entry.className, style };
};

const shallowEqual = (a, b) => {
	if (Object.is(a, b)) return true;
	if (!a || !b || typeof a !== "object" || typeof b !== "object") return false;
	const keysA = Object.keys(a);
	if (keysA.length !== Object.keys(b).length) return false;
	return keysA.every((key) => Object.is(a[key], b[key]));
};

const rebootClickable = (_host, onRebootHost) => Boolean(onRebootHost);

const rebootUnavailableNote = (host) => {
	const state = rebootAvailability(host);
	return state.available ? undefined : state.message;
};

const rebootTooltip = (host, onRebootHost) => {
	const reason = host.reboot_reason || "Reboot required";
	if (!onRebootHost) return reason;
	const note = rebootUnavailableNote(host);
	if (!note) return withRebootHint(reason);
	return `${reason.trim().replace(/\.?$/, ".")} ${note} Click for details.`;
};

const RebootRowButton = ({ host, onRebootHost, mobile = false }) => {
	if (!onRebootHost) return null;
	const note = rebootUnavailableNote(host);
	const name = host.friendly_name || host.hostname || "this host";
	const label = note
		? `Reboot ${name} (unavailable: ${note})`
		: `Reboot ${name}`;
	return (
		<Tooltip
			content={note || "Reboot host"}
			variant={note ? "explainer" : "label"}
		>
			<button
				type="button"
				aria-label={label}
				onClick={(e) => {
					e.preventDefault();
					e.stopPropagation();
					onRebootHost(host);
				}}
				className={`inline-flex items-center justify-center rounded ${mobile ? "btn-outline min-h-[44px] min-w-[44px] px-3" : "p-1 hover:bg-secondary-100 dark:hover:bg-secondary-700"} ${note ? "opacity-50" : ""} text-secondary-600 hover:text-secondary-900 dark:text-secondary-300 dark:hover:text-white focus:outline-none focus:ring-2 focus:ring-primary-500`}
			>
				<Power className="h-4 w-4" />
			</button>
		</Tooltip>
	);
};

export const rowPropsEqual = (prev, next) => {
	const keys = Object.keys(next);
	if (keys.length !== Object.keys(prev).length) return false;
	return keys.every((key) =>
		key === "wsStatus"
			? shallowEqual(prev.wsStatus, next.wsStatus)
			: Object.is(prev[key], next[key]),
	);
};

const RowStar = ({
	host,
	isFavourite,
	onToggleFavourite,
	favouritesLoaded,
	favouritesFull,
}) =>
	onToggleFavourite ? (
		<FavouriteStarButton
			hostId={host.id}
			hostName={host.friendly_name || host.hostname}
			pressed={isFavourite === true}
			loaded={favouritesLoaded}
			full={favouritesFull}
			onToggle={onToggleFavourite}
		/>
	) : null;

const renderHostCell = (column, host, p) => {
	const {
		isSelected,
		wsStatus: wsEntry,
		tickNow,
		globalAutoUpdate,
		hostGroups,
		hostDownThresholdSeconds: globalHostDownSeconds,
		updateIntervalMinutes,
		onSelect,
		onRename,
		onGroupsChange,
		onAutoUpdateToggle,
		onNavigate,
		onRebootHost,
		statusText = HOST_STATUS_TEXT,
	} = p;
	switch (column.id) {
		case "select":
			return (
				<button
					type="button"
					onClick={() => onSelect(host.id)}
					aria-label={`Select ${host.friendly_name}`}
					aria-pressed={isSelected}
					className="inline-flex items-center gap-2 hover:text-secondary-700"
				>
					{isSelected ? (
						<CheckSquare className="h-4 w-4 text-primary-600" />
					) : (
						<Square className="h-4 w-4 text-secondary-400" />
					)}
				</button>
			);
		case "host":
			return (
				<div className="flex items-center gap-1">
					<RowStar host={host} {...p} />
					<InlineEdit
						value={host.friendly_name}
						onSave={(newName) => onRename(host.id, newName)}
						disabled={!onRename}
						placeholder="Enter friendly name..."
						maxLength={100}
						linkTo={`/hosts/${host.id}`}
						validate={(value) => {
							if (!value.trim()) return "Friendly name is required";
							if (value.trim().length < 1)
								return "Friendly name must be at least 1 character";
							if (value.trim().length > 100)
								return "Friendly name must be less than 100 characters";
							return null;
						}}
						className="w-full"
					/>
				</div>
			);
		case "hostname":
			return (
				<div className="text-sm font-mono">
					{host.hostname ? (
						<Link
							to={`/hosts/${host.id}`}
							className="text-secondary-900 dark:text-white hover:text-primary-600 dark:hover:text-primary-400 hover:underline cursor-pointer transition-colors"
							title="View details"
						>
							{host.hostname}
						</Link>
					) : (
						<span className="text-secondary-900 dark:text-white">N/A</span>
					)}
				</div>
			);
		case "ip":
			return (
				<div className="text-sm text-secondary-900 dark:text-white">
					{host.ip || "N/A"}
				</div>
			);
		case "group": {
			const groupIds =
				host.host_group_memberships?.map(
					(membership) => membership.host_groups.id,
				) || [];
			return (
				<InlineMultiGroupEdit
					key={`${host.id}-${groupIds.join(",")}`}
					value={groupIds}
					onSave={(newGroupIds) => onGroupsChange(host.id, newGroupIds)}
					disabled={!onGroupsChange}
					options={hostGroups}
					placeholder="Select groups..."
					className="w-full"
					compactWhenCrowded
				/>
			);
		}
		case "os":
			return (
				<div className="flex items-center gap-2 text-sm text-secondary-900 dark:text-white">
					<OSIcon osType={host.os_type} className="h-4 w-4" />
					<span>{getOSDisplayName(host.os_type)}</span>
				</div>
			);
		case "os_version":
			return (
				<div className="text-sm text-secondary-900 dark:text-white">
					{host.os_version || "N/A"}
				</div>
			);
		case "agent_version":
			return (
				<div className="flex items-center gap-1.5 text-sm text-secondary-900 dark:text-white">
					<span>{host.agent_version || "N/A"}</span>
					<AgentVersionIndicators host={host} />
				</div>
			);
		case "config_version":
			return (
				<div className="text-sm text-secondary-900 dark:text-white">
					<ConfigVersionValue host={host} emptyLabel="N/A" />
				</div>
			);
		case "auto_update":
			return (
				<div className="flex items-center justify-center gap-1">
					<InlineToggle
						value={host.auto_update}
						onSave={(autoUpdate) => onAutoUpdateToggle(host, autoUpdate)}
						disabled={!onAutoUpdateToggle}
						showLabel={!onAutoUpdateToggle}
						ariaLabel={`Agent auto-update for ${host.friendly_name}`}
					/>
					{!globalAutoUpdate && host.auto_update && (
						<span
							className="text-amber-500 dark:text-amber-400"
							title="Global auto-updates disabled in Settings > Agent Updates"
						>
							<AlertTriangle className="h-4 w-4" />
						</span>
					)}
				</div>
			);
		case "ws_status": {
			if (isReadOnlyHost(host)) {
				return (
					<span className="text-xs text-secondary-400 dark:text-white">-</span>
				);
			}
			const wsStatus = wsEntry;
			if (!wsStatus) {
				return (
					<span className="badge badge-secondary">
						<span className="w-2 h-2 bg-secondary-400 rounded-full mr-1.5" />
						Unknown
					</span>
				);
			}
			const seconds = wsStatus.disconnected_seconds_ago;
			const hostDownThresholdSeconds = hostDownSeconds(
				host,
				globalHostDownSeconds,
			);
			const withinGrace =
				typeof seconds === "number" && seconds <= hostDownThresholdSeconds;
			const protocol = wsStatus.secure ? "WSS" : "WS";
			const security = wsStatus.secure ? "secure" : "not secure";
			let badgeClass;
			let ariaLabel;
			let tooltipText;
			if (wsStatus.connected) {
				badgeClass =
					"badge bg-success-100 text-success-800 dark:bg-success-900 dark:text-success-200";
				ariaLabel = `WebSocket connected, ${security}`;
				tooltipText = `WebSocket connected${
					wsStatus.secure ? " (secure)" : ""
				}. Real-time control channel is active.`;
			} else if (withinGrace) {
				badgeClass =
					"badge bg-danger-100 text-danger-800 dark:bg-danger-900 dark:text-danger-200";
				ariaLabel = `WebSocket disconnected, ${security}, within grace window`;
				tooltipText = `WebSocket disconnected (${Math.round(seconds)}s). Within the ${hostDownThresholdSeconds}s grace window, the agent may be reconnecting.`;
			} else {
				badgeClass =
					"badge bg-danger-100 text-danger-800 dark:bg-danger-900 dark:text-danger-200";
				ariaLabel = `WebSocket disconnected, ${security}`;
				tooltipText =
					typeof seconds === "number"
						? `WebSocket has been disconnected for ${Math.round(seconds)}s (threshold: ${hostDownThresholdSeconds}s).`
						: `WebSocket disconnected, duration unknown (likely past the ${hostDownThresholdSeconds}s threshold). The server may have restarted while the agent was already offline.`;
			}
			return (
				<Tooltip content={tooltipText}>
					<button
						type="button"
						aria-label={ariaLabel}
						data-ws-state={wsStatus.connected ? "connected" : "disconnected"}
						className={`${badgeClass} font-semibold cursor-help focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-1`}
						onClick={(e) => e.preventDefault()}
					>
						{protocol}
					</button>
				</Tooltip>
			);
		}
		case "integrations":
			return (
				<div className="flex items-center justify-center gap-1">
					{host.docker_enabled && (
						<span
							className="inline-flex items-center px-1.5 py-0.5 rounded text-xs font-medium bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200"
							title="Docker monitoring enabled"
						>
							<Container className="h-3 w-3" />
						</span>
					)}
					{host.compliance_enabled && (
						<span
							className="inline-flex items-center px-1.5 py-0.5 rounded text-xs font-medium bg-purple-100 text-purple-800 dark:bg-purple-900 dark:text-purple-200"
							title="Compliance scanning enabled"
						>
							<Shield className="h-3 w-3" />
						</span>
					)}
					{!host.docker_enabled && !host.compliance_enabled && (
						<span className="text-xs text-secondary-400 dark:text-white">
							-
						</span>
					)}
				</div>
			);
		case "status": {
			if (isReadOnlyHost(host)) {
				return (
					<Tooltip content={statusText.readOnly(host, formatRelativeTime)}>
						<button
							type="button"
							className="badge-warning gap-1 cursor-help focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-1"
							onClick={(e) => e.preventDefault()}
						>
							<Lock className="h-3 w-3" aria-hidden="true" />
							{READ_ONLY_LABEL}
						</button>
					</Tooltip>
				);
			}
			const wsConnectedOrUnknown =
				wsEntry === undefined || wsEntry?.connected === true;
			const reportingState = deriveReportingState(
				host,
				wsConnectedOrUnknown,
				updateIntervalMinutes,
			);
			const lastUpdateRel = formatRelativeTime(host.last_update);
			let badgeClass;
			let label;
			let tooltipText;
			if (reportingState === "awaiting") {
				badgeClass =
					"badge bg-secondary-100 text-secondary-700 dark:bg-secondary-700 dark:text-secondary-200";
				label = "Awaiting report";
				tooltipText =
					"This host has been added but its agent has not sent a report yet. Install and start the agent on the host to begin monitoring.";
			} else if (reportingState === "reporting") {
				badgeClass =
					"badge bg-success-100 text-success-800 dark:bg-success-900 dark:text-success-200";
				label = "Reporting";
				tooltipText = `Agent reported recently. Last update: ${lastUpdateRel}.`;
			} else if (reportingState === "overdue") {
				badgeClass =
					"badge bg-warning-100 text-warning-800 dark:bg-warning-900 dark:text-warning-200";
				label = "Overdue";
				tooltipText = `Agent has not pushed a report yet but the WebSocket is still connected, so this is likely transient. Last update: ${lastUpdateRel}.`;
			} else {
				badgeClass =
					"badge bg-danger-100 text-danger-800 dark:bg-danger-900 dark:text-danger-200";
				label = "Stale";
				tooltipText = `Agent has not reported and the WebSocket is disconnected. Last update: ${lastUpdateRel}.`;
			}
			const reportingBadge = (
				<Tooltip content={tooltipText}>
					<button
						type="button"
						className={`${badgeClass} cursor-help focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-1`}
						onClick={(e) => e.preventDefault()}
					>
						{label}
					</button>
				</Tooltip>
			);
			if (!hasRejectedReport(host)) return reportingBadge;
			return (
				<div className="flex flex-wrap items-center gap-1">
					{reportingBadge}
					<Tooltip content={statusText.rejected(host, formatRelativeTime)}>
						<button
							type="button"
							className="badge-danger gap-1 cursor-help focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-1"
							onClick={(e) => e.preventDefault()}
						>
							<FileWarning className="h-3 w-3" aria-hidden="true" />
							{REPORT_REJECTED_LABEL}
						</button>
					</Tooltip>
				</div>
			);
		}
		case "needs_reboot":
			return (
				<div className="flex justify-center">
					{host.needs_reboot ? (
						<Tooltip content={rebootTooltip(host, onRebootHost)}>
							<button
								type="button"
								aria-label={
									rebootClickable(host, onRebootHost)
										? `Reboot required: reboot ${host.friendly_name || "this host"}`
										: "Reboot required"
								}
								className={`badge ${onRebootHost && rebootUnavailableNote(host) ? "bg-secondary-100 text-secondary-700 dark:bg-secondary-700 dark:text-secondary-200" : "bg-warning-100 text-warning-800 dark:bg-warning-900 dark:text-warning-200"} gap-1 ${rebootClickable(host, onRebootHost) ? "cursor-pointer hover:brightness-95" : "cursor-help"} focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-1`}
								onClick={(e) => {
									e.preventDefault();
									if (!rebootClickable(host, onRebootHost)) return;
									e.stopPropagation();
									onRebootHost(host);
								}}
							>
								<RotateCcw className="h-3 w-3" />
								Required
							</button>
						</Tooltip>
					) : (
						<span className="badge bg-success-100 text-success-800 dark:bg-success-900 dark:text-success-200 gap-1">
							<CheckCircle className="h-3 w-3" />
							No
						</span>
					)}
				</div>
			);
		case "uptime": {
			const live = formatLiveUptime(host.boot_time, tickNow);
			return (
				<div className="text-sm text-secondary-900 dark:text-white">
					{live || host.system_uptime || "N/A"}
				</div>
			);
		}
		case "updates":
			return (
				<button
					type="button"
					onClick={() =>
						onNavigate(`/packages?host=${host.id}&filter=outdated`)
					}
					className={`text-sm font-medium hover:underline ${
						host.updatesCount > 0
							? "text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300"
							: "text-secondary-900 hover:text-secondary-700 dark:text-white dark:hover:text-secondary-200"
					}`}
					title="View outdated packages for this host"
				>
					{host.updatesCount || 0}
				</button>
			);
		case "security_updates":
			return (
				<button
					type="button"
					onClick={() =>
						onNavigate(`/packages?host=${host.id}&filter=security-updates`)
					}
					className={`text-sm font-medium hover:underline ${
						host.securityUpdatesCount > 0
							? "text-danger-600 hover:text-danger-700 dark:text-danger-400 dark:hover:text-danger-300"
							: "text-secondary-900 hover:text-secondary-700 dark:text-white dark:hover:text-secondary-200"
					}`}
					title="View security updates for this host"
				>
					{host.securityUpdatesCount || 0}
				</button>
			);
		case "last_update":
			return (
				<div className="text-sm text-secondary-500 dark:text-white">
					{formatRelativeTime(host.last_update)}
				</div>
			);
		case "last_patched":
			return (
				<div className="w-24 whitespace-normal text-sm text-secondary-500 dark:text-white">
					{host.last_patched_at ? formatDate(host.last_patched_at) : "Never"}
				</div>
			);
		case "last_patch_status":
			return host.last_patch_run ? (
				<LastPatchStatus host={host} />
			) : (
				<span className="text-xs text-secondary-400 dark:text-white">-</span>
			);
		case "ssg_version":
			return (
				<div className="text-sm text-secondary-500 dark:text-white">
					{host.ssg_version || " -"}
				</div>
			);
		case "notes":
			return (
				<div className="text-sm text-secondary-900 dark:text-white max-w-xs">
					{host.notes ? (
						<div className="truncate" title={host.notes}>
							{host.notes}
						</div>
					) : (
						<span className="text-secondary-400 dark:text-white italic">
							No notes
						</span>
					)}
				</div>
			);
		case "hypervisor":
			return (
				<div className="text-sm">
					{host.hypervisor ? (
						<HypervisorValue hypervisor={host.hypervisor} />
					) : (
						<NotLinked />
					)}
				</div>
			);
		case "guest_id":
			return (
				<div className="text-sm text-secondary-900 dark:text-white">
					{host.hypervisor ? (
						<span title={idLabel(host.hypervisor)}>
							<span className="font-mono">{host.hypervisor.external_id}</span>{" "}
							<span className="text-secondary-600 dark:text-secondary-300">
								{KIND_LABELS[host.hypervisor.kind]}
							</span>
						</span>
					) : (
						<NotLinked />
					)}
				</div>
			);
		case "actions":
			return (
				<div className="flex items-center justify-center gap-2">
					<Link
						to={`/hosts/${host.id}`}
						className="text-primary-600 hover:text-primary-900 flex items-center justify-center gap-1"
					>
						View
						<ExternalLink className="h-3 w-3" />
					</Link>
					<RebootRowButton host={host} onRebootHost={onRebootHost} />
				</div>
			);
		default:
			return null;
	}
};

const HostTableRowImpl = (props) => {
	const { host, columns, isSelected } = props;
	const sticky = getStickyColumns(columns);
	const isInactive = (host.effectiveStatus || host.status) === "inactive";
	let rowClasses = "row-hover";
	if (isSelected) {
		rowClasses = "row-selected";
	} else if (isInactive) {
		rowClasses += " bg-danger-50 dark:bg-danger-900/20";
	}
	rowClasses += " group-data-[selecting=true]/hosts:cursor-pointer";
	return (
		<tr
			data-host-row={host.id}
			aria-rowindex={props.rowIndex}
			className={rowClasses}
		>
			{columns.map((column, columnIndex) => {
				const stickyCell = stickyCellProps(sticky, column.id);
				return (
					<td
						key={column.id}
						style={stickyCell.style}
						className={`px-3 sm:px-4 py-2 whitespace-nowrap ${getColumnAlignment(column.id).text} ${cellDivider(columns, columnIndex)} ${stickyCell.className}`}
					>
						{renderHostCell(column, host, props)}
					</td>
				);
			})}
		</tr>
	);
};

export const HostTableRow = memo(HostTableRowImpl, rowPropsEqual);

const HostMobileCardImpl = ({
	host,
	columns: visibleColumns,
	isSelected,
	wsStatus,
	hostGroups,
	hostDownThresholdSeconds,
	updateIntervalMinutes,
	onSelect,
	onNavigate,
	onRebootHost,
	statusText,
	isFavourite,
	onToggleFavourite,
	favouritesLoaded,
	favouritesFull,
}) => {
	const has = (id) => visibleColumns.some((col) => col.id === id);
	const isInactive = (host.effectiveStatus || host.status) === "inactive";
	const groupIds =
		host.host_group_memberships?.map(
			(membership) => membership.host_groups.id,
		) || [];
	const groups = hostGroups?.filter((g) => groupIds.includes(g.id)) || [];
	return (
		<div
			data-host-row={host.id}
			className={`card p-4 space-y-3 group-data-[selecting=true]/hosts:cursor-pointer ${
				isSelected
					? "ring-2 ring-primary-500 !bg-primary-50 dark:!bg-primary-900/30"
					: isInactive
						? "bg-danger-50 dark:bg-danger-900/20"
						: ""
			}`}
		>
			<div className="flex items-center gap-2 min-w-0">
				{has("select") && (
					<button
						type="button"
						onClick={() => onSelect(host.id)}
						aria-label={`Select ${host.friendly_name}`}
						aria-pressed={isSelected}
						className="flex-shrink-0 min-w-[44px] min-h-[44px] flex items-center justify-center"
					>
						{isSelected ? (
							<CheckSquare className="h-5 w-5 text-primary-600" />
						) : (
							<Square className="h-5 w-5 text-secondary-400" />
						)}
					</button>
				)}
				<div className="flex-1 min-w-0">
					{has("host") && (
						<Link
							to={`/hosts/${host.id}`}
							className="text-base font-semibold text-secondary-900 dark:text-white hover:text-primary-600 dark:hover:text-primary-400 block break-words"
						>
							{host.friendly_name || "Unnamed Host"}
						</Link>
					)}
					{has("hostname") && host.hostname && (
						<div className="text-sm text-secondary-500 dark:text-white font-mono break-all">
							{host.hostname}
						</div>
					)}
				</div>
				<RowStar
					host={host}
					isFavourite={isFavourite}
					onToggleFavourite={onToggleFavourite}
					favouritesLoaded={favouritesLoaded}
					favouritesFull={favouritesFull}
				/>
			</div>
			{has("actions") && (
				<div className="flex items-center justify-end gap-2">
					<RebootRowButton host={host} onRebootHost={onRebootHost} mobile />
					<Link
						to={`/hosts/${host.id}`}
						className="btn-primary text-sm px-3 py-2 min-h-[44px] flex items-center gap-1"
					>
						View
						<ExternalLink className="h-4 w-4" />
					</Link>
				</div>
			)}

			<div className="flex items-center justify-between gap-2 flex-wrap">
				{has("os") && (
					<div className="flex items-center gap-2 text-sm">
						<OSIcon osType={host.os_type} className="h-4 w-4" />
						<span className="text-secondary-700 dark:text-white">
							{getOSDisplayName(host.os_type)}
						</span>
					</div>
				)}
				<HostStatusPills
					host={host}
					wsStatus={wsStatus}
					hostDownThresholdSeconds={hostDownThresholdSeconds}
					updateIntervalMinutes={updateIntervalMinutes}
					compact
					statusText={statusText}
					onRebootClick={onRebootHost}
					rebootUnavailableNote={
						onRebootHost ? rebootUnavailableNote(host) : undefined
					}
				/>
			</div>

			{(has("config_version") ||
				hasConfigVersionMismatch(host) ||
				hasHostIdMismatch(host) ||
				hasIdentityConflict(host)) && (
				<div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
					<div className="flex items-center gap-1.5">
						<span className="text-secondary-500 dark:text-white">Agent:</span>
						<span className="text-secondary-700 dark:text-white">
							{host.agent_version || "N/A"}
						</span>
						<AgentVersionIndicators host={host} />
					</div>
					{has("config_version") && (
						<div className="flex items-center gap-1.5">
							<span className="text-secondary-500 dark:text-white">
								Config:
							</span>
							<span className="text-secondary-700 dark:text-white">
								<ConfigVersionValue host={host} emptyLabel="N/A" />
							</span>
						</div>
					)}
				</div>
			)}

			{(has("hypervisor") || has("guest_id")) && host.hypervisor && (
				<div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm text-secondary-700 dark:text-white">
					{has("hypervisor") && (
						<span className="inline-flex items-center min-h-[44px]">
							<HypervisorValue hypervisor={host.hypervisor} />
						</span>
					)}
					{has("guest_id") && (
						<span>
							{idLabel(host.hypervisor)} {host.hypervisor.external_id},{" "}
							{KIND_LABELS[host.hypervisor.kind]}
						</span>
					)}
				</div>
			)}

			<div className="flex flex-wrap items-center gap-3 text-sm">
				{has("group") && groups.length > 0 && (
					<div className="flex items-center gap-1 flex-wrap">
						<span className="text-secondary-500 dark:text-white">Groups:</span>
						{groups.map((g, idx) => (
							<span key={g.id} className="text-secondary-700 dark:text-white">
								{g.name}
								{idx < groups.length - 1 ? "," : ""}
							</span>
						))}
					</div>
				)}
			</div>

			{(has("last_patched") ||
				(has("last_patch_status") && host.last_patch_run)) && (
				<div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
					{has("last_patched") && (
						<span className="text-secondary-700 dark:text-white">
							<span className="text-secondary-500 dark:text-white">
								Last patched:
							</span>{" "}
							{host.last_patched_at
								? formatDate(host.last_patched_at)
								: "Never"}
						</span>
					)}
					{has("last_patch_status") && host.last_patch_run && (
						<LastPatchStatus host={host} className="min-h-[44px]" />
					)}
				</div>
			)}

			<div className="flex items-center gap-4 pt-2 border-t border-secondary-200 dark:border-secondary-600">
				{has("updates") && (
					<button
						type="button"
						onClick={() =>
							onNavigate(`/packages?host=${host.id}&filter=outdated`)
						}
						className={`text-sm font-medium min-h-[44px] flex items-center ${
							host.updatesCount > 0
								? "text-primary-600 hover:text-primary-900 dark:text-primary-400 dark:hover:text-primary-300"
								: "text-secondary-900 hover:text-secondary-700 dark:text-white dark:hover:text-secondary-200"
						}`}
					>
						{host.updatesCount || 0}{" "}
						{host.updatesCount === 1 ? "Update" : "Updates"}
					</button>
				)}
				{has("security_updates") && (
					<button
						type="button"
						onClick={() =>
							onNavigate(`/packages?host=${host.id}&filter=security-updates`)
						}
						className={`text-sm font-medium min-h-[44px] flex items-center ${
							host.securityUpdatesCount > 0
								? "text-danger-600 hover:text-danger-700 dark:text-danger-400 dark:hover:text-danger-300"
								: "text-secondary-900 hover:text-secondary-700 dark:text-white dark:hover:text-secondary-200"
						}`}
					>
						{host.securityUpdatesCount || 0} Security
					</button>
				)}
				{has("last_update") && (
					<div className="text-xs text-secondary-500 dark:text-white ml-auto">
						Updated {formatRelativeTime(host.last_update)}
					</div>
				)}
			</div>
		</div>
	);
};

export const HostMobileCard = memo(HostMobileCardImpl, rowPropsEqual);

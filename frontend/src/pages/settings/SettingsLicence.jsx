import {
	useIsMutating,
	useMutation,
	useQueryClient,
} from "@tanstack/react-query";
import {
	AlertTriangle,
	Check,
	Clock,
	Copy,
	Download,
	Layers,
	RefreshCw,
	Server,
	Trash2,
	Upload,
	X,
} from "lucide-react";
import { useCallback, useEffect, useId, useRef, useState } from "react";
import { Link, useLocation, useNavigate } from "react-router-dom";
import CountUp from "../../components/glass/CountUp";
import PageHeader, {
	HeaderIconButton,
} from "../../components/layout/PageHeader";
import LicenceLimitLink from "../../components/licence/LicenceLimitLink";
import {
	LicencePageError,
	LicencePageLoading,
} from "../../components/licence/LicencePageState";
import PlanComparison, {
	currentPlan,
	LOOKUPS_POOL,
	planCells,
	planUsage,
} from "../../components/licence/PlanComparison";
import PortalButton from "../../components/licence/PortalButton";
import PurchaseWait from "../../components/licence/PurchaseWait";
import RefusedRenewalNotice from "../../components/licence/RefusedRenewalNotice";
import ModalPortal from "../../components/ui/ModalPortal";
import SegmentedControl from "../../components/ui/SegmentedControl";
import StatPill, { statPillGridClass } from "../../components/ui/StatPill";
import TableShell from "../../components/ui/TableShell";
import { useDialogFocus } from "../../components/ui/useDialogFocus";
import { useAuth } from "../../contexts/AuthContext";
import { useConfirm } from "../../contexts/ConfirmContext";
import { PortalLinks } from "../../contexts/PortalLinksContext";
import { useSettings } from "../../contexts/SettingsContext";
import { useToast } from "../../contexts/ToastContext";
import FleetMembershipCard from "../../ee/msp/fleet/FleetMembershipCard";
import { managedText, providedByText } from "../../ee/msp/fleet/providedText";
import { useInWorkspace } from "../../ee/msp/workspaces/useInWorkspace";
import WorkspaceLicence from "../../ee/msp/workspaces/WorkspaceLicence";
import { useLicenceAccount } from "../../hooks/useLicenceAccount";
import { usePurchaseWait } from "../../hooks/usePurchaseWait";
import { licenseEntitlementsQuery } from "../../queries/pageQueries";
import { licenseAPI } from "../../utils/api";
import {
	COMMUNITY_HOSTS,
	COMMUNITY_OFFER_TEXT,
	COMMUNITY_OFFER_TITLE,
} from "../../utils/communityOffer";
import {
	editionBadge,
	editionText,
	licenceLabel,
	planName,
} from "../../utils/edition";
import { clearLicenceClaim } from "../../utils/licenceClaimHandoff";
import {
	installUsage,
	licenceManageURL,
	portalBaseURL,
	SIGNUP_STATE_KEY,
	startSignup,
	takeSignupFromWizard,
} from "../../utils/licenceSignup";

export {
	installUsage,
	newSignupState,
	SIGNUP_STATE_KEY,
	signupURL,
} from "../../utils/licenceSignup";

import {
	countedTwiceText,
	countText,
	daysText,
	flagNotices,
	flagText,
	formatLicenceDate,
	isInactiveState,
	isUsableState,
	licenceDates,
	licenceLabelClass,
	limitTiles,
	limitValueText,
	moduleSourceText,
	moduleStateBadge,
	noticeText,
	overLimitNotice,
	poolIncludedText,
	poolUsageText,
	showsCloudNotice,
	sourceLabel,
	statusBadge,
	statusSummary,
	usageText,
	visibleLimits,
	visibleModules,
} from "../../utils/licenceDisplay";
import {
	LICENSE_QUERY_KEY,
	LICENSE_REFRESH_KEY,
	licenseErrorMessage,
} from "../../utils/license";
import { supportAccess } from "../../utils/supportAccess";

export const MAX_LICENCE_FILE_BYTES = 16 * 1024;

const clearSignupState = () => {
	try {
		sessionStorage.removeItem(SIGNUP_STATE_KEY);
	} catch {}
};

export const claimFromHash = (hash) => {
	const params = new URLSearchParams((hash ?? "").replace(/^#/, ""));
	const code = params.get("claim");
	return code ? { code, state: params.get("state") } : null;
};

export const claimConfirmOptions = (info, status) => {
	const plan =
		info?.plan_label ||
		(info?.plan_key === "custom" ? "Custom" : info?.plan_key);
	const licensee = info?.licensee;
	const current = status?.licence;
	const held = current && status?.source && status.source !== "none";
	const currentText = held
		? [current.label || current.plan, current.customer]
				.filter(Boolean)
				.join(", ")
		: "";
	return {
		title:
			plan && licensee
				? `Install the ${plan} licence for ${licensee}?`
				: "Install the licence from the PatchMon portal?",
		subtitle: null,
		message: [
			info?.licence_id_hint && `Licence ending ${info.licence_id_hint}.`,
			info?.plan_key !== "community" &&
				formatLicenceDate(info?.term_end) &&
				`Term ends ${formatLicenceDate(info.term_end)}.`,
			"Only continue if you started this from the PatchMon portal just now.",
		]
			.filter(Boolean)
			.join(" "),
		warning: held
			? currentText
				? `This replaces your current licence (${currentText}).`
				: "This replaces your current licence."
			: undefined,
		confirmLabel: "Install",
		cancelLabel: "Cancel",
		variant: "primary",
	};
};

const useClaimInstall = (status, onChanged) => {
	const toast = useToast();
	const confirm = useConfirm();
	const [inspecting, setInspecting] = useState(false);
	const mounted = useRef(true);
	useEffect(() => {
		mounted.current = true;
		return () => {
			mounted.current = false;
		};
	}, []);
	const redeem = useMutation({
		mutationFn: ({ code, entered }) => licenseAPI.redeemClaim(code, entered),
		onSuccess: () => {
			toast.success("Licence installed");
			onChanged();
		},
		onError: (error) =>
			toast.error(licenseErrorMessage(error, "Could not install the licence")),
	});
	const redeemAsync = redeem.mutateAsync;

	const confirmAndInstall = useCallback(
		async (code, entered) => {
			setInspecting(true);
			let info;
			try {
				info = (await licenseAPI.inspectClaim(code, entered)).data;
			} catch (error) {
				if (mounted.current) {
					toast.error(
						licenseErrorMessage(error, "Could not check the licence"),
					);
				}
				return false;
			} finally {
				if (mounted.current) setInspecting(false);
			}
			if (!mounted.current) return false;
			if (!(await confirm(claimConfirmOptions(info, status)))) return false;
			try {
				await redeemAsync({ code, entered });
				return true;
			} catch {
				return false;
			}
		},
		[toast, confirm, status, redeemAsync],
	);

	return {
		redeem: redeem.mutate,
		confirmAndInstall,
		inspecting,
		installing: redeem.isPending,
		busy: inspecting || redeem.isPending,
	};
};

const readSignupState = () => {
	try {
		return sessionStorage.getItem(SIGNUP_STATE_KEY);
	} catch {
		return null;
	}
};
const REQUEST_FILE_NAME = "patchmon-licence-request.json";

const copyToClipboard = async (text) => {
	if (navigator.clipboard && window.isSecureContext) {
		try {
			await navigator.clipboard.writeText(text);
			return true;
		} catch {}
	}
	const ta = document.createElement("textarea");
	ta.value = text;
	ta.style.position = "fixed";
	ta.style.left = "-999999px";
	document.body.appendChild(ta);
	ta.select();
	let ok = false;
	try {
		ok = document.execCommand("copy");
	} catch {
		ok = false;
	}
	document.body.removeChild(ta);
	return ok;
};

const readFileText = (file) =>
	typeof file.text === "function"
		? file.text()
		: new Promise((resolve, reject) => {
				const reader = new FileReader();
				reader.onload = () => resolve(String(reader.result ?? ""));
				reader.onerror = () => reject(reader.error);
				reader.readAsText(file);
			});

const blobErrorMessage = async (error, fallback) => {
	const data = error?.response?.data;
	if (data instanceof Blob) {
		try {
			const parsed = JSON.parse(await data.text());
			return licenseErrorMessage({ response: { data: parsed } }, fallback);
		} catch {
			return fallback;
		}
	}
	return licenseErrorMessage(error, fallback);
};

const fileNameFrom = (disposition) => {
	const match = /filename="?([^";]+)"?/i.exec(disposition || "");
	return match?.[1] || REQUEST_FILE_NAME;
};

const ButtonSpinner = ({ active }) =>
	active ? <RefreshCw className="h-4 w-4 animate-spin" /> : null;

const SectionTitle = ({ children }) => (
	<h2 className="text-lg font-medium text-secondary-900 dark:text-white">
		{children}
	</h2>
);

const Notice = ({ tone = "warning", children }) => {
	const cls =
		tone === "danger"
			? "bg-danger-50 border-danger-200 text-danger-800 dark:bg-danger-900/30 dark:border-danger-700 dark:text-danger-200"
			: "bg-warning-50 border-warning-200 text-warning-800 dark:bg-warning-900/30 dark:border-warning-700 dark:text-warning-200";
	return (
		<div
			className={`flex items-start gap-2 rounded-md border p-3 text-sm ${cls}`}
		>
			<AlertTriangle className="h-4 w-4 mt-0.5 flex-shrink-0" />
			<div className="min-w-0">{children}</div>
		</div>
	);
};

const StatusDetails = ({
	status,
	cloud,
	manager = null,
	withLabel = false,
	withExtras = false,
}) => {
	const licence = status.licence;
	const summary =
		manager && status.state === "unlicensed" ? null : statusSummary(status);
	const displayLabel = licence ? licenceLabel(licence.label, licence.plan) : "";
	const supportText = licence
		? supportAccess(
				{
					cloud,
					trial: status.trial,
					plan: isUsableState(status.state) ? licence.plan : undefined,
				},
				status.support_tier,
			).text
		: null;
	const planLine = status.provided_by
		? providedByText(status.provided_by)
		: licence
			? [licence.plan && `${planName(licence.plan)} plan`, licence.customer]
					.filter(Boolean)
					.join(" · ")
			: "";

	return (
		<div className="flex flex-col gap-1 text-sm text-secondary-700 dark:text-secondary-200">
			{withLabel && displayLabel ? (
				<p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-base font-medium text-secondary-900 dark:text-white">
					<span className={licenceLabelClass(licence.label_colour)}>
						{displayLabel}
					</span>
					{licence.customer && <span>{licence.customer}</span>}
				</p>
			) : (
				licence &&
				(displayLabel ? licence.customer : planLine) && (
					<p
						className={
							withLabel
								? "text-base font-medium text-secondary-900 dark:text-white"
								: "font-medium text-secondary-900 dark:text-white"
						}
					>
						{displayLabel ? licence.customer : planLine}
					</p>
				)
			)}
			{summary && <p>{summary}</p>}
			{manager && !status.provided_by && (
				<p className="[overflow-wrap:anywhere]">{managedText(manager)}</p>
			)}
			{licenceDates(status).map((line) => (
				<p key={line}>{line}</p>
			))}
			{withExtras && status.days_left?.grace != null && (
				<p>Grace left: {daysText(status.days_left.grace)}</p>
			)}
			{status.provided_by ? (
				<p>Ask them for support.</p>
			) : (
				supportText && <p>{supportText}</p>
			)}
			{withExtras && licence?.key_hint && (
				<p>Licence key ending {licence.key_hint}</p>
			)}
			{status.managed && <p>Your licence is managed by PatchMon Cloud.</p>}
			{status.source === "env_file" && (
				<p>
					Supplied by PATCHMON_LICENSE_FILE
					{status.env_file_path ? (
						<>
							{" "}
							at{" "}
							<span className="font-mono break-all">
								{status.env_file_path}
							</span>
						</>
					) : null}
					. Change the file and restart, or wait up to 15 minutes.
				</p>
			)}
		</div>
	);
};

const LicenceTile = ({
	icon: Icon,
	iconClass,
	label,
	value,
	valueClass = "text-secondary-900 dark:text-white",
	className = "",
}) => (
	<div className={`card flex min-w-0 flex-col gap-1 p-3 ${className}`}>
		<div className="flex flex-wrap items-center gap-x-2">
			<Icon className={`h-5 w-5 flex-shrink-0 ${iconClass}`} />
			<span className={`text-base font-semibold tabular-nums ${valueClass}`}>
				{value}
			</span>
		</div>
		<span className="break-words text-sm text-secondary-600 dark:text-secondary-200">
			{label}
		</span>
	</div>
);

const StatusCard = ({ status, cloud, onRelease, releasing }) => {
	const toast = useToast();
	const [copied, setCopied] = useState(false);
	const badge = statusBadge(status);
	const licence = status.licence;
	const mode = sourceLabel(status.source, licence?.mode);
	const installId = status.install?.install_id;
	const seats = status.seats ?? {};
	const limits = visibleLimits(status.limits);
	const notice = overLimitNotice(status, limits);
	const tiles = limitTiles(limits);
	const countedTwice = countedTwiceText(limits);

	const pillCount =
		1 + tiles.length + (status.days_left?.grace != null ? 1 : 0);

	const handleCopy = async () => {
		const ok = await copyToClipboard(installId);
		if (ok) {
			setCopied(true);
			setTimeout(() => setCopied(false), 2000);
		} else {
			toast.error("Could not copy the install ID");
		}
	};

	return (
		<div className="card p-4 sm:p-6 flex flex-col gap-4">
			<div className="flex flex-wrap items-center gap-2">
				<span className={badge.className}>{badge.label}</span>
				{mode && <span className="badge-primary">{mode}</span>}
			</div>

			<StatusDetails status={status} cloud={cloud} withLabel />

			{flagNotices(status).map(({ flag, text, detail }) => (
				<Notice
					key={flag}
					tone={flag === "clock_rollback" ? "danger" : "warning"}
				>
					<p>{text}</p>
					{detail && <p className="mt-1 break-words">{detail}</p>}
				</Notice>
			))}

			{(status.online?.notices ?? [])
				.filter((n) => showsCloudNotice(status, n))
				.map((n) => (
					<Notice key={n.code}>{n.message}</Notice>
				))}

			<div className={statPillGridClass(pillCount)}>
				<LicenceTile
					icon={Server}
					iconClass={
						seats.over
							? "text-danger-600 dark:text-danger-400"
							: "text-primary-600 dark:text-primary-400"
					}
					label="Hosts, last 30 days"
					value={
						<CountUp
							value={usageText(seats.active_hosts_30d, seats.max_hosts)}
						/>
					}
					valueClass={
						seats.over
							? "text-danger-600 dark:text-danger-400"
							: "text-secondary-900 dark:text-white"
					}
					className={seats.over ? "ring-2 ring-danger-500" : ""}
				/>
				{tiles.map((limit) => (
					<LicenceTile
						key={limit.key}
						icon={Layers}
						iconClass={
							limit.over
								? "text-danger-600 dark:text-danger-400"
								: "text-primary-600 dark:text-primary-400"
						}
						label={
							limit.enforced === false && !limit.flag
								? `${limit.label} (not enforced yet)`
								: limit.label
						}
						value={
							limit.flag ? (
								flagText(limit)
							) : (
								<CountUp value={limitValueText(limit)} />
							)
						}
						valueClass={
							limit.over
								? "text-danger-600 dark:text-danger-400"
								: "text-secondary-900 dark:text-white"
						}
						className={limit.over ? "ring-2 ring-danger-500" : ""}
					/>
				))}
				{status.days_left?.grace != null && (
					<LicenceTile
						icon={Clock}
						iconClass="text-warning-600 dark:text-warning-400"
						label="Grace left"
						value={daysText(status.days_left.grace)}
					/>
				)}
			</div>

			{countedTwice && (
				<p className="text-sm text-secondary-600 dark:text-secondary-300">
					{countedTwice}
				</p>
			)}

			{licence?.plan === "community" &&
				limits.some((l) => l.key === "pmvas_scans_day" && l.limit === 1) && (
					<p className="text-sm text-secondary-600 dark:text-secondary-300">
						Free: one scan per host a day
					</p>
				)}

			{(seats.over || limits.some((l) => l.over)) && (
				<Notice tone="danger">
					{notice.text}
					{notice.licenceLink && (
						<>
							{" "}
							<LicenceLimitLink />
						</>
					)}
				</Notice>
			)}

			<div className="flex flex-col gap-3 border-t border-secondary-200 dark:border-secondary-600 pt-4 sm:flex-row sm:items-end sm:justify-between">
				<dl className="flex flex-col gap-2 text-sm min-w-0">
					{installId && (
						<div>
							<dt className="text-secondary-500 dark:text-secondary-400">
								Install ID
							</dt>
							<dd className="flex items-start gap-2">
								<span className="font-mono break-all text-secondary-900 dark:text-white">
									{installId}
								</span>
								<button
									type="button"
									onClick={handleCopy}
									aria-label="Copy install ID"
									className="flex-shrink-0 rounded p-1 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center text-secondary-500 hover:bg-secondary-100 hover:text-secondary-700 dark:text-secondary-300 dark:hover:bg-secondary-700"
								>
									{copied ? (
										<Check className="h-4 w-4 text-success-600" />
									) : (
										<Copy className="h-4 w-4" />
									)}
								</button>
							</dd>
						</div>
					)}
					{licence?.key_hint && (
						<div>
							<dt className="text-secondary-500 dark:text-secondary-400">
								Licence key
							</dt>
							<dd className="text-secondary-900 dark:text-white">
								Ending {licence.key_hint}
							</dd>
						</div>
					)}
				</dl>
				{status.actions?.release && (
					<button
						type="button"
						onClick={onRelease}
						disabled={releasing}
						className="btn-danger flex items-center gap-2 min-h-[44px] self-start sm:self-auto disabled:opacity-50 disabled:cursor-not-allowed"
					>
						{releasing ? (
							<RefreshCw className="h-4 w-4 animate-spin" />
						) : (
							<Trash2 className="h-4 w-4" />
						)}
						{releasing ? "Removing..." : "Remove licence"}
					</button>
				)}
			</div>
		</div>
	);
};

const TABLE_LIMITS = ["pmvas", "pmvas_scans_day", "pmvas_live"];

const StatusBar = ({
	status,
	cloud,
	manager,
	managedLabel,
	onApply,
	canApply,
	onBuy,
	portalBase,
	lapsed,
	trialCanBuy,
	renewLink,
	onRenew,
}) => {
	const toast = useToast();
	const [copied, setCopied] = useState(false);
	const badge = statusBadge(status);
	const licence = status.licence;
	const licensed =
		isInactiveState(status.state) ||
		(status.state !== "unlicensed" && Boolean(licence));
	const mode = sourceLabel(status.source, licence?.mode);
	const installId = status.install?.install_id;
	const seats = status.seats ?? {};
	const limits = visibleLimits(status.limits);
	const pillLimits = limits.filter((l) => !TABLE_LIMITS.includes(l.key));
	const notice = overLimitNotice(status, limits);
	const displayLabel = licence ? licenceLabel(licence.label, licence.plan) : "";
	const namesLicence = !manager || Boolean(status.provided_by);

	const handleCopy = async () => {
		const ok = await copyToClipboard(installId);
		if (ok) {
			setCopied(true);
			setTimeout(() => setCopied(false), 2000);
		} else {
			toast.error("Could not copy the install ID");
		}
	};

	return (
		<div className="card p-4 sm:p-6 flex flex-col gap-4">
			<div className="flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
				<div className="flex flex-wrap items-center gap-x-4 gap-y-2 min-w-0">
					<span className="flex flex-wrap items-center gap-2">
						{manager && (
							<span className="badge-primary [overflow-wrap:anywhere]">
								{managedLabel}
							</span>
						)}
						{namesLicence && (
							<>
								<span className={badge.className}>{badge.label}</span>
								{displayLabel && (
									<span className={licenceLabelClass(licence.label_colour)}>
										{displayLabel}
									</span>
								)}
								{mode && <span className="badge-primary">{mode}</span>}
							</>
						)}
					</span>
					<span className="flex items-center gap-1.5 text-sm text-secondary-700 dark:text-secondary-200">
						<Server className="h-4 w-4 text-primary-600 dark:text-primary-400" />
						<span className="font-semibold text-secondary-900 dark:text-white tabular-nums">
							<CountUp
								value={usageText(seats.active_hosts_30d, seats.max_hosts)}
							/>
						</span>
						<span>hosts, last 30 days</span>
					</span>
					{installId && (
						<span className="flex min-w-0 items-center gap-1 text-sm">
							<span className="text-secondary-500 dark:text-secondary-400">
								Install ID
							</span>
							<span className="font-mono break-all text-secondary-900 dark:text-white">
								{installId}
							</span>
							<button
								type="button"
								onClick={handleCopy}
								aria-label="Copy install ID"
								className="flex-shrink-0 rounded p-1 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center text-secondary-500 hover:bg-secondary-100 hover:text-secondary-700 dark:text-secondary-300 dark:hover:bg-secondary-700"
							>
								{copied ? (
									<Check className="h-4 w-4 text-success-600" />
								) : (
									<Copy className="h-4 w-4" />
								)}
							</button>
						</span>
					)}
				</div>
				<div className="flex flex-wrap gap-2 flex-shrink-0">
					{canApply && (
						<button
							type="button"
							onClick={onApply}
							className="btn-outline min-h-[44px]"
						>
							Apply licence
						</button>
					)}
					{lapsed === "paid" && (
						<PortalButton href={renewLink} onClick={onRenew} primary>
							Pay or renew
						</PortalButton>
					)}
					{licensed && !status.provided_by && !manager && (
						<a
							href={portalBase}
							target="_blank"
							rel="noopener noreferrer"
							className="btn-outline min-h-[44px] inline-flex items-center"
						>
							Manage in portal
						</a>
					)}
					{lapsed === "trial" && !manager && (
						<button
							type="button"
							onClick={onBuy}
							disabled={!installId}
							className="btn-outline min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed"
						>
							Register free
						</button>
					)}
					{(!licensed || trialCanBuy) && !manager && (
						<button
							type="button"
							onClick={onBuy}
							disabled={!installId}
							className="btn-primary min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed"
						>
							Buy PRO
						</button>
					)}
				</div>
			</div>

			<StatusDetails
				status={status}
				cloud={cloud}
				manager={manager}
				withExtras
			/>

			{pillLimits.length > 0 && (
				<div className={statPillGridClass(pillLimits.length)}>
					{pillLimits.map((limit) => (
						<StatPill
							key={limit.key}
							icon={Layers}
							iconClass={
								limit.over
									? "text-danger-600 dark:text-danger-400"
									: "text-primary-600 dark:text-primary-400"
							}
							label={
								limit.enforced === false && !limit.flag
									? `${limit.label} (not enforced yet)`
									: limit.label
							}
							short={
								limit.enforced === false && !limit.flag
									? limit.label
									: undefined
							}
							value={
								limit.flag ? (
									flagText(limit)
								) : (
									<CountUp value={limitValueText(limit)} />
								)
							}
							valueClass={
								limit.over
									? "text-danger-600 dark:text-danger-400"
									: "text-secondary-900 dark:text-white"
							}
							className={limit.over ? "ring-2 ring-danger-500" : ""}
						/>
					))}
				</div>
			)}

			{flagNotices(status).map(({ flag, text, detail }) => (
				<Notice
					key={flag}
					tone={flag === "clock_rollback" ? "danger" : "warning"}
				>
					<p>{text}</p>
					{detail && <p className="mt-1 break-words">{detail}</p>}
				</Notice>
			))}

			{(status.online?.notices ?? [])
				.filter((n) => noticeText(status, n))
				.map((n) => (
					<Notice key={n.code}>{noticeText(status, n)}</Notice>
				))}

			{(seats.over || limits.some((l) => l.over)) && (
				<Notice tone="danger">
					{notice.text}
					{notice.licenceLink && (
						<>
							{" "}
							<LicenceLimitLink />
						</>
					)}
				</Notice>
			)}
		</div>
	);
};

const ApplyLicenceDialog = ({
	status,
	onChanged,
	onClose,
	onRelease,
	releasing,
}) => {
	const toast = useToast();
	const actions = status.actions ?? {};
	const onlineOff = status.online?.enabled === false;
	const [tab, setTab] = useState(
		!actions.activate && (actions.upload || actions.request_file)
			? "offline"
			: "key",
	);
	const panelRef = useRef(null);
	const titleId = useId();
	useDialogFocus(panelRef, { isOpen: true, onClose });
	const done = () => {
		onChanged();
		onClose();
	};
	const [key, setKey] = useState("");
	const [claimCode, setClaimCode] = useState("");
	const [downloading, setDownloading] = useState(false);
	const fileRef = useRef(null);
	const keyId = useId();
	const claimId = useId();

	const claim = useClaimInstall(status, done);

	const activate = useMutation({
		mutationFn: (licenceKey) => licenseAPI.activate(licenceKey),
		onSuccess: () => {
			setKey("");
			toast.success("Licence activated");
			done();
		},
		onError: (error) =>
			toast.error(licenseErrorMessage(error, "Could not activate the licence")),
	});

	const upload = useMutation({
		mutationFn: (text) => licenseAPI.upload(text),
		onSuccess: () => {
			toast.success("Licence file installed");
			done();
		},
		onError: (error) =>
			toast.error(
				licenseErrorMessage(error, "Could not install the licence file"),
			),
	});

	const handleActivate = (event) => {
		event.preventDefault();
		const trimmed = key.trim();
		if (!trimmed) return;
		activate.mutate(trimmed);
	};

	const handleFile = async (event) => {
		const file = event.target.files?.[0];
		event.target.value = "";
		if (!file) return;
		if (file.size > MAX_LICENCE_FILE_BYTES) {
			toast.error("That file is too large to be a licence (over 16 KiB).");
			return;
		}
		try {
			const text = await readFileText(file);
			upload.mutate(text);
		} catch {
			toast.error("Could not read that file");
		}
	};

	const handleDownload = async () => {
		setDownloading(true);
		try {
			const res = await licenseAPI.downloadRequestFile();
			const url = URL.createObjectURL(res.data);
			const a = document.createElement("a");
			a.href = url;
			a.download = fileNameFrom(res.headers?.["content-disposition"]);
			document.body.appendChild(a);
			a.click();
			document.body.removeChild(a);
			URL.revokeObjectURL(url);
		} catch (error) {
			toast.error(
				await blobErrorMessage(error, "Could not download the request file"),
			);
		} finally {
			setDownloading(false);
		}
	};

	const tabs = [
		{ id: "key", label: "Licence key" },
		{ id: "offline", label: "Offline file" },
		{ id: "claim", label: "Claim code" },
	];
	const onlineUnavailable = (
		<p className="text-sm text-secondary-600 dark:text-secondary-300">
			{onlineOff
				? "Online activation is turned off on this server."
				: "Online activation is not available here."}
		</p>
	);

	return (
		<ModalPortal>
			<div className="fixed inset-0 bg-black/50 flex items-center justify-center z-[120] p-4">
				<button
					type="button"
					onClick={onClose}
					className="fixed inset-0 cursor-default"
					aria-label="Close"
					tabIndex={-1}
				/>
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-lg w-full relative z-10 max-h-[calc(100dvh-2rem)] overflow-y-auto"
				>
					<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex items-center justify-between">
						<h3
							id={titleId}
							className="text-lg font-medium text-secondary-900 dark:text-white"
						>
							Apply licence
						</h3>
						<button
							type="button"
							onClick={onClose}
							aria-label="Close"
							className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center"
						>
							<X className="h-5 w-5" />
						</button>
					</div>
					<div className="px-6 py-4 flex flex-col gap-4">
						<SegmentedControl
							ariaLabel="How to apply the licence"
							value={tab}
							options={tabs.map((t) => ({ value: t.id, label: t.label }))}
							onChange={setTab}
						/>

						{tab === "key" &&
							(onlineOff || !actions.activate ? (
								onlineUnavailable
							) : (
								<form onSubmit={handleActivate} className="flex flex-col gap-2">
									<label htmlFor={keyId} className="label">
										Licence key
									</label>
									<div className="flex flex-col gap-2 sm:flex-row">
										<input
											id={keyId}
											type="text"
											value={key}
											onChange={(e) => setKey(e.target.value)}
											placeholder="PMK1-XXXX-XXXX-XXXX-XXXX"
											autoComplete="off"
											spellCheck={false}
											className="input font-mono flex-1 min-w-0 min-h-[44px] md:min-h-0"
										/>
										<button
											type="submit"
											disabled={!key.trim() || activate.isPending}
											className="btn-primary flex items-center justify-center gap-2 min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed"
										>
											<ButtonSpinner active={activate.isPending} />
											{activate.isPending ? "Activating..." : "Activate"}
										</button>
									</div>
									<p className="text-xs text-secondary-500 dark:text-secondary-400">
										This server will contact the PatchMon licence service once a
										day to renew.
									</p>
								</form>
							))}

						{tab === "claim" &&
							(onlineOff || !actions.activate) &&
							onlineUnavailable}

						{tab === "claim" && !onlineOff && actions.activate && (
							<form
								onSubmit={(e) => {
									e.preventDefault();
									const trimmed = claimCode.trim();
									if (!trimmed || claim.busy) return;
									claim.confirmAndInstall(trimmed, true).then((done) => {
										if (done) setClaimCode("");
									});
								}}
								className="flex flex-col gap-2"
							>
								<label htmlFor={claimId} className="label">
									Enter claim code
								</label>
								<div className="flex flex-col gap-2 sm:flex-row">
									<input
										id={claimId}
										type="text"
										value={claimCode}
										onChange={(e) => setClaimCode(e.target.value)}
										autoComplete="off"
										spellCheck={false}
										className="input font-mono flex-1 min-w-0 min-h-[44px] md:min-h-0"
									/>
									<button
										type="submit"
										disabled={!claimCode.trim() || claim.busy}
										className="btn-primary flex items-center justify-center gap-2 min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed"
									>
										<ButtonSpinner active={claim.busy} />
										{claim.installing
											? "Installing..."
											: claim.inspecting
												? "Checking..."
												: "Install"}
									</button>
								</div>
								<p className="text-xs text-secondary-500 dark:text-secondary-400">
									The PatchMon portal shows this code when it cannot send you
									back to this server.
								</p>
							</form>
						)}

						{tab === "offline" && (
							<div className="flex flex-col gap-3">
								<ol className="flex flex-col gap-3 text-sm text-secondary-700 dark:text-secondary-200 sm:flex-row sm:flex-wrap sm:items-center">
									{actions.request_file && (
										<li className="flex items-center gap-2">
											<span>1.</span>
											<button
												type="button"
												onClick={handleDownload}
												disabled={downloading}
												className="btn-outline flex items-center gap-2 min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed"
											>
												{downloading ? (
													<RefreshCw className="h-4 w-4 animate-spin" />
												) : (
													<Download className="h-4 w-4" />
												)}
												Download licence request
											</button>
										</li>
									)}
									{actions.request_file && (
										<li className="flex items-center gap-2">
											<span>2.</span>
											<span>Send it to us</span>
										</li>
									)}
									{actions.upload && (
										<li className="flex items-center gap-2">
											<span>{actions.request_file ? "3." : "1."}</span>
											<button
												type="button"
												onClick={() => fileRef.current?.click()}
												disabled={upload.isPending}
												className="btn-primary flex items-center gap-2 min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed"
											>
												{upload.isPending ? (
													<RefreshCw className="h-4 w-4 animate-spin" />
												) : (
													<Upload className="h-4 w-4" />
												)}
												{upload.isPending
													? "Uploading..."
													: "Upload licence file"}
											</button>
											<input
												ref={fileRef}
												type="file"
												accept=".pmlic,application/json,text/plain"
												onChange={handleFile}
												className="hidden"
												data-testid="licence-file-input"
											/>
										</li>
									)}
								</ol>
								{!actions.request_file && !actions.upload ? (
									<p className="text-sm text-secondary-600 dark:text-secondary-300">
										Offline licences are not available here.
									</p>
								) : (
									<p className="text-xs text-secondary-500 dark:text-secondary-400">
										An offline licence never contacts us. It lasts up to 12
										months.
									</p>
								)}
							</div>
						)}
						{status.actions?.release && onRelease && (
							<div className="flex justify-end border-t border-secondary-200 pt-3 dark:border-secondary-600">
								<button
									type="button"
									onClick={onRelease}
									disabled={releasing}
									className="inline-flex min-h-[44px] items-center text-xs font-medium text-danger-600 hover:text-danger-700 hover:underline disabled:cursor-not-allowed disabled:opacity-50 dark:text-danger-400 dark:hover:text-danger-300"
								>
									{releasing ? "Removing..." : "Remove licence"}
								</button>
							</div>
						)}
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

const PoolsCard = ({ pools }) => (
	<div className="card p-4 sm:p-6 flex flex-col gap-3">
		<SectionTitle>Included usage</SectionTitle>
		<p className="text-sm text-secondary-600 dark:text-secondary-300">
			These allowances are counted by the service that provides them. When one
			runs out, scanning and assessment keep working; only new details wait
			until it resets.
		</p>
		<ul className="flex flex-col gap-2">
			{pools.map((pool) => (
				<li
					key={pool.key}
					className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-1 rounded-lg border border-secondary-200 dark:border-secondary-600 p-3"
				>
					<span className="text-sm font-medium text-secondary-900 dark:text-white">
						{pool.label}
						{poolIncludedText(pool) && (
							<span className="ml-2 text-secondary-500 dark:text-secondary-300 font-normal">
								{poolIncludedText(pool)}
							</span>
						)}
					</span>
					<span className="flex items-center gap-2 text-sm text-secondary-700 dark:text-secondary-200">
						{poolUsageText(pool)}
						{pool.over_by > 0 && (
							<span className="badge-warning">
								Over by {countText(pool.over_by)}
							</span>
						)}
					</span>
				</li>
			))}
		</ul>
	</div>
);

const ModulesCard = ({ modules }) => (
	<div className="card p-4 sm:p-6 flex flex-col gap-4">
		<SectionTitle>Modules</SectionTitle>
		{modules.length === 0 ? (
			<p className="text-sm text-secondary-500 dark:text-secondary-400">
				No modules reported.
			</p>
		) : (
			<div className="flex flex-col gap-3">
				<TableShell className="hidden md:block" unbounded>
					<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
						<thead className="bg-secondary-50 dark:bg-secondary-700">
							<tr>
								<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
									Module
								</th>
								<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
									Edition
								</th>
								<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
									Status
								</th>
								<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
									Source
								</th>
							</tr>
						</thead>
						<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
							{modules.map((module) => {
								const badge = moduleStateBadge(module.state);
								return (
									<tr
										key={module.key}
										className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors"
									>
										<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm text-secondary-900 dark:text-white">
											{module.label}
										</td>
										<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm text-secondary-900 dark:text-white">
											{module.ee ? "PRO" : "Core"}
										</td>
										<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm">
											<span className={`${badge.className} w-fit`}>
												{badge.label}
											</span>
										</td>
										<td className="px-3 sm:px-4 py-2 text-sm text-secondary-700 dark:text-secondary-200">
											{moduleSourceText(module)}
										</td>
									</tr>
								);
							})}
						</tbody>
					</table>
				</TableShell>
				<div className="md:hidden flex flex-col gap-3" data-glass-table>
					{modules.map((module) => {
						const badge = moduleStateBadge(module.state);
						return (
							<div
								key={module.key}
								className="rounded-lg border border-secondary-200 dark:border-secondary-600 p-3 flex flex-col gap-2 min-h-[44px]"
							>
								<p className="text-base font-semibold text-secondary-900 dark:text-white">
									{module.label}
								</p>
								<div className="flex flex-wrap gap-2">
									<span className="badge-secondary">
										{module.ee ? "PRO" : "Core"}
									</span>
									<span className={badge.className}>{badge.label}</span>
								</div>
								<p className="text-sm text-secondary-600 dark:text-secondary-300">
									{moduleSourceText(module)}
								</p>
							</div>
						);
					})}
				</div>
			</div>
		)}
	</div>
);

const SecurityCard = ({ title, text, children }) => (
	<div className="card p-4 sm:p-6 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
		<div className="min-w-0">
			<SectionTitle>{title}</SectionTitle>
			<p className="text-sm text-secondary-700 dark:text-secondary-200">
				{text}
			</p>
		</div>
		<div className="flex-shrink-0">{children}</div>
	</div>
);

const CLOUD_FREE_HOSTS = 10;

const PacksCard = ({ hosts, href, onBuy }) => (
	<div className="card p-4 sm:p-6 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
		<p className="text-sm text-secondary-700 dark:text-secondary-200">
			Your plan includes {hosts} hosts. Add packs to cover more.
		</p>
		<PortalButton href={href} screen="add_packs" onClick={onBuy} primary>
			Add packs
		</PortalButton>
	</div>
);

const CloudPlan = ({ account, wait, canAddPacks }) => {
	const { entitlements, entitlementsQuery } = account;
	if (!entitlements && entitlementsQuery.error) {
		return (
			<LicencePageError
				title="Error loading licence"
				message={licenseErrorMessage(
					entitlementsQuery.error,
					"Your plan could not be loaded.",
				)}
				onRetry={() => entitlementsQuery.refetch()}
			/>
		);
	}
	if (!entitlements) return <LicencePageLoading />;
	return (
		<div className="flex flex-col gap-6">
			<PurchaseWait wait={wait} />
			<div className="card p-4 sm:p-6 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
				<div className="min-w-0">
					<SectionTitle>{editionBadge(entitlements).label}</SectionTitle>
					<p className="text-sm text-secondary-700 dark:text-secondary-200">
						Your licence is managed by PatchMon Cloud.
					</p>
				</div>
				{account.canManageBilling && (
					<Link
						to="/settings/billing"
						className="btn-outline min-h-[44px] w-fit"
					>
						Open Billing
					</Link>
				)}
			</div>
			{canAddPacks && (
				<PacksCard
					hosts={CLOUD_FREE_HOSTS}
					href={account.linkTo("addPacks")}
					onBuy={wait.start}
				/>
			)}
		</div>
	);
};

const OwnLicence = () => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const confirm = useConfirm();
	const { hasPermission } = useAuth();
	const { settings: publicSettings } = useSettings();
	const canManageLicence = hasPermission("can_manage_license");
	const account = useLicenceAccount();
	const wait = usePurchaseWait();
	const { status, entitlements } = account;
	const { isLoading, error, refetch } = account.statusQuery;
	const canAddCloudPacks =
		account.cloud &&
		entitlements?.plan === "cloud_free" &&
		publicSettings?.billing_portal === true;
	const location = useLocation();
	const navigate = useNavigate();
	const [urlClaim] = useState(() => claimFromHash(location.hash));
	const [applying, setApplying] = useState(false);
	const claimHandled = useRef(false);

	useEffect(() => {
		if (!claimFromHash(location.hash)) return;
		navigate(
			{ pathname: location.pathname, search: location.search, hash: "" },
			{ replace: true },
		);
	}, [location.search, location.pathname, location.hash, navigate]);

	const invalidate = () =>
		queryClient.invalidateQueries({ queryKey: LICENSE_QUERY_KEY });

	const statusState = status?.state;
	const statusLicenceID = status?.licence?.licence_id ?? "";
	const cachedState = entitlements?.state;
	const cachedLicenceID = entitlements?.licence_id ?? "";
	useEffect(() => {
		if (statusState === undefined || cachedState === undefined) return;
		if (statusState !== cachedState || statusLicenceID !== cachedLicenceID) {
			queryClient.invalidateQueries({
				queryKey: licenseEntitlementsQuery.queryKey,
			});
		}
	}, [statusState, statusLicenceID, cachedState, cachedLicenceID, queryClient]);

	const refresh = useMutation({
		mutationKey: LICENSE_REFRESH_KEY,
		mutationFn: () => licenseAPI.refresh(),
		onSuccess: () => {
			toast.success("Licence refreshed");
			invalidate();
		},
		onError: (err) => {
			toast.error(licenseErrorMessage(err, "Could not refresh the licence"));
			invalidate();
		},
	});

	const refreshing = useIsMutating({ mutationKey: LICENSE_REFRESH_KEY }) > 0;

	const release = useMutation({
		mutationFn: (localOnly) => licenseAPI.release(localOnly),
	});

	const urlClaimInstall = useClaimInstall(status, invalidate);
	const redeemClaimMutate = urlClaimInstall.redeem;
	const confirmAndInstallClaim = urlClaimInstall.confirmAndInstall;

	const statusLoaded = status !== undefined;
	useEffect(() => {
		if (!urlClaim || claimHandled.current) return;
		clearLicenceClaim();
		if (!canManageLicence) {
			claimHandled.current = true;
			clearSignupState();
			takeSignupFromWizard();
			return;
		}
		if (!statusLoaded) return;
		claimHandled.current = true;
		const stored = readSignupState();
		clearSignupState();
		const fromWizard = takeSignupFromWizard();
		const afterInstall = () => {
			if (fromWizard) navigate("/", { replace: true });
		};
		if (urlClaim.state && stored && urlClaim.state === stored) {
			redeemClaimMutate(
				{ code: urlClaim.code, entered: false },
				{ onSuccess: afterInstall },
			);
			return;
		}
		confirmAndInstallClaim(urlClaim.code, false).then((done) => {
			if (done) afterInstall();
		});
	}, [
		urlClaim,
		canManageLicence,
		statusLoaded,
		confirmAndInstallClaim,
		redeemClaimMutate,
		navigate,
	]);

	const handleRelease = async () => {
		const ok = await confirm({
			title: "Remove licence",
			message:
				"PRO modules stop working on this server. Their data is kept. Core features are unaffected.",
			confirmLabel: "Remove licence",
			variant: "danger",
		});
		if (!ok) return;
		try {
			await release.mutateAsync(false);
			toast.success("Licence removed");
			invalidate();
		} catch (err) {
			if (err?.response?.data?.code !== "license_server_unreachable") {
				toast.error(licenseErrorMessage(err, "Could not remove the licence"));
				return;
			}
			const local = await confirm({
				title: "Remove from this server only",
				message:
					"The PatchMon licence service could not be reached, so the licence stays assigned to this server on our side. Remove it from this server anyway? You may need to contact us before using it elsewhere.",
				confirmLabel: "Remove from this server only",
				variant: "danger",
			});
			if (!local) return;
			try {
				await release.mutateAsync(true);
				toast.success("Licence removed from this server");
				invalidate();
			} catch (err2) {
				toast.error(licenseErrorMessage(err2, "Could not remove the licence"));
			}
		}
	};

	const portalBase = portalBaseURL(publicSettings);

	if (!canManageLicence) {
		return (
			<PortalLinks enabled={account.usesPortal}>
				<CloudPlan
					account={account}
					wait={wait}
					canAddPacks={canAddCloudPacks}
				/>
			</PortalLinks>
		);
	}

	if (isLoading || account.entitlementsQuery.isLoading) {
		return <LicencePageLoading />;
	}

	if (!status) {
		return (
			<LicencePageError
				title="Error loading licence"
				message={licenseErrorMessage(
					error,
					"The licence status could not be loaded.",
				)}
				onRetry={() => refetch()}
			/>
		);
	}

	const managed = status.managed === true;
	const actions = managed ? {} : (status.actions ?? {});
	const viewStatus = { ...status, actions };
	const refreshButton = actions.refresh ? (
		<HeaderIconButton
			icon={RefreshCw}
			label="Refresh licence now"
			onClick={() => refresh.mutate()}
			disabled={refreshing || wait.checking}
			spinning={refresh.isPending}
		/>
	) : null;

	if (managed) {
		return (
			<PortalLinks enabled={account.usesPortal}>
				<div className="flex flex-col gap-6">
					<PageHeader actions={refreshButton} />
					<RefusedRenewalNotice account={account} />
					<PurchaseWait wait={wait} />
					<StatusCard
						status={viewStatus}
						cloud={account.cloud}
						onRelease={handleRelease}
						releasing={release.isPending}
					/>
					{canAddCloudPacks && !account.refused && (
						<PacksCard
							hosts={status.seats?.max_hosts ?? CLOUD_FREE_HOSTS}
							href={account.linkTo("addPacks")}
							onBuy={wait.start}
						/>
					)}
					{status.pools?.length > 0 && <PoolsCard pools={status.pools} />}
					<ModulesCard modules={visibleModules(status.modules)} />
				</div>
			</PortalLinks>
		);
	}

	const canApply = actions.activate || actions.upload || actions.request_file;
	const buy = () =>
		startSignup(portalBase, status.install?.install_id, installUsage(status));
	const plan = currentPlan(status);
	const offers =
		!isInactiveState(status.state) && !account.refused && !account.manager;
	const securityHosts =
		status.limits?.find((l) => l?.key === "pmvas")?.limit ?? COMMUNITY_HOSTS;
	const signupAction = (label, primary) => ({
		label,
		primary,
		onClick: buy,
		disabled: !status.install?.install_id,
	});
	const otherPools = (status.pools ?? []).filter(
		(p) => p?.key !== LOOKUPS_POOL || !plan || plan === "community",
	);
	const planActions = {
		...(offers && plan === "community"
			? {
					registered: signupAction("Register free", true),
					pro: signupAction("See prices", false),
				}
			: {}),
		...(offers && plan === "registered"
			? {
					pro: {
						label: "See prices",
						href: licenceManageURL(portalBase, {
							licenceId: status.licence?.licence_id,
							installId: status.install?.install_id,
						}),
						onClick: wait.start,
					},
				}
			: {}),
	};

	return (
		<div className="flex flex-col gap-6">
			<PageHeader actions={refreshButton} />

			<RefusedRenewalNotice account={account} />

			<PurchaseWait wait={wait} />

			<StatusBar
				status={viewStatus}
				cloud={account.cloud}
				manager={account.manager}
				managedLabel={editionText(entitlements)}
				onApply={() => setApplying(true)}
				canApply={canApply}
				onBuy={buy}
				portalBase={portalBase}
				lapsed={account.lapsed}
				trialCanBuy={account.trialCanBuy}
				renewLink={account.renewLink}
				onRenew={wait.start}
			/>

			{offers && plan === "community" && (
				<SecurityCard title={COMMUNITY_OFFER_TITLE} text={COMMUNITY_OFFER_TEXT}>
					<button
						type="button"
						onClick={buy}
						disabled={!status.install?.install_id}
						className="btn-primary min-h-[44px] w-fit disabled:opacity-50 disabled:cursor-not-allowed"
					>
						Register free
					</button>
				</SecurityCard>
			)}

			{offers && plan === "registered" && (
				<SecurityCard
					title={`Security is unlocked on ${countText(securityHosts)} hosts`}
					text="Add packs to cover more."
				>
					<PortalButton
						href={account.linkTo("addPacks")}
						onClick={wait.start}
						primary
					>
						Add packs
					</PortalButton>
				</SecurityCard>
			)}

			<FleetMembershipCard />

			{!account.provided && !account.manager && (
				<PlanComparison
					current={plan}
					notes={planUsage(status)}
					currentCells={planCells(status)}
					actions={planActions}
				/>
			)}

			{otherPools.length > 0 && <PoolsCard pools={otherPools} />}

			{applying && canApply && (
				<ApplyLicenceDialog
					status={viewStatus}
					onChanged={invalidate}
					onClose={() => setApplying(false)}
					onRelease={() => {
						setApplying(false);
						handleRelease();
					}}
					releasing={release.isPending}
				/>
			)}
		</div>
	);
};

const SettingsLicence = () =>
	useInWorkspace() ? <WorkspaceLicence /> : <OwnLicence />;

export default SettingsLicence;

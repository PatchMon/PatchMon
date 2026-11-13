import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	AlertTriangle,
	ExternalLink,
	RefreshCw,
	Save,
	Server,
	Trash2,
	X,
} from "lucide-react";
import { useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useConfirm } from "../../contexts/ConfirmContext";
import { useToast } from "../../contexts/ToastContext";
import {
	fieldErrors,
	policyKeys,
	policyOverridesAPI,
	refusalMessage,
} from "../../utils/policiesApi";
import {
	emptySettings,
	inheritedLoaded,
	integrationsChanged,
	scheduleSummary,
	setSetting,
	settingsEqual,
	settingsForWrite,
} from "../../utils/policySettings";
import { REBOOT_POLICY_OPTIONS } from "../../utils/rebootApi";
import { useGlassSegmented } from "../glass/useGlassSegmented";
import { refusalWithHosts } from "./AssignmentsPanel";
import InheritedNotice from "./InheritedNotice";
import PendingApplyBar from "./PendingApplyBar";
import {
	ApprovalSection,
	IntegrationsSection,
	RebootSection,
	RunOptionsSection,
	ScheduleSection,
} from "./PolicySettingsSections";
import { TargetPicker, useTargetNames } from "./targets";
import { useSingleFlight } from "./useSingleFlight";

const SECTIONS = [
	{ id: "schedule", label: "Schedule" },
	{ id: "reboots", label: "Reboots" },
	{ id: "run-options", label: "Run options" },
	{ id: "integrations", label: "Integrations" },
	{ id: "approval", label: "Approval" },
];

const SOURCE_LABEL = {
	host: "Host",
	group: "Group",
	default: "Default",
	host_lock: "Locked by host",
};

export const sourceText = (src) => {
	if (!src?.kind) return "Built-in";
	if (src.kind === "host" && !src.policy_id) return "This host's override";
	if (src.kind === "host")
		return `Policy ${src.policy_name} (assigned to host)`;
	if (src.kind === "group")
		return `Group ${src.group_name} via policy ${src.policy_name}`;
	if (src.kind === "default")
		return src.policy_name ? `Default policy` : "Built-in";
	if (src.kind === "host_lock") return "Blocked by policy.yaml on host";
	return SOURCE_LABEL[src.kind] ?? src.kind;
};

const isOverrideOwn = (src) => src?.kind === "host" && !src?.policy_id;

export const inheritedSchedule = (effective) => {
	const out = {};
	if (!effective?.schedule) return out;
	for (const key of ["trigger", "recurrence"]) {
		const value = effective.schedule[key];
		if (
			value !== null &&
			value !== undefined &&
			!isOverrideOwn(effective.sources?.[`schedule.${key}`])
		) {
			out[key] = value;
		}
	}
	return out;
};

const EffectiveSummary = ({ effective }) => {
	if (!effective) return null;
	const src = effective.sources || {};
	const rows = [
		[
			"Schedule",
			scheduleSummary({ schedule: effective.schedule }),
			src["schedule.trigger"],
		],
		[
			"Reboot after patching",
			REBOOT_POLICY_OPTIONS.find(
				(o) => o.value === effective.reboot?.reboot_policy,
			)?.label ?? effective.reboot?.reboot_policy,
			src["reboot.reboot_policy"],
		],
		[
			"CVE scanning",
			effective.integrations?.vuln_scanning_enabled === null ||
			effective.integrations?.vuln_scanning_enabled === undefined
				? "Left as it is"
				: effective.integrations.vuln_scanning_enabled
					? "On"
					: "Off",
			src["integrations.vuln_scanning_enabled"],
		],
		[
			"Four-eyes approval",
			effective.approval?.approver_must_differ ? "On" : "Off",
			src["approval.approver_must_differ"],
		],
	];
	return (
		<section className="card p-4 sm:p-6">
			<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
				Effective policy
			</h3>
			<dl className="mt-3 grid grid-cols-1 md:grid-cols-2 gap-3">
				{rows.map(([label, value, s]) => (
					<div key={label}>
						<dt className="text-xs text-secondary-500 dark:text-secondary-300">
							{label}
						</dt>
						<dd className="text-sm text-secondary-900 dark:text-white">
							{value ?? "Not set"}
							<span className="ml-2 text-xs text-secondary-500 dark:text-secondary-300">
								{sourceText(s)}
							</span>
						</dd>
					</div>
				))}
			</dl>
		</section>
	);
};

const OverrideEditor = ({ host, onClear }) => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const confirm = useConfirm();
	const { hostName } = useTargetNames();
	const { canManagePolicies, canManageHosts, canManageApprovalRules } =
		useAuth();
	const canWrite = canManagePolicies();
	const once = useSingleFlight();
	const [section, setSection] = useState("schedule");
	const [settings, setSettings] = useState(null);
	const [errors, setErrors] = useState({});
	const [pendingApply, setPendingApply] = useState(false);
	const [applyResult, setApplyResult] = useState(null);

	const override = useQuery({
		queryKey: policyKeys.override(host.id),
		queryFn: () => policyOverridesAPI.get(host.id),
	});
	const effective = useQuery({
		queryKey: policyKeys.effective(host.id),
		queryFn: () => policyOverridesAPI.effective(host.id),
	});
	const seg = useGlassSegmented([section, Boolean(override.data)]);
	const inheritedReady = inheritedLoaded(false, effective.isSuccess);

	const stored = override.data?.settings ?? emptySettings();
	const inherited = inheritedSchedule(effective.data);
	const current = settings ?? stored;
	const hasOverride = Boolean(override.data?.updated_at);
	const dirty = settings !== null && !settingsEqual(settings, stored);

	const invalidate = () => {
		queryClient.invalidateQueries({ queryKey: policyKeys.override(host.id) });
		queryClient.invalidateQueries({ queryKey: policyKeys.effective(host.id) });
	};

	const save = useMutation({
		mutationFn: () =>
			policyOverridesAPI.put(
				host.id,
				settingsForWrite(current, { override: true, inherited }),
			),
		onSuccess: (data) => {
			if (integrationsChanged(stored, data.settings)) {
				setPendingApply(true);
				setApplyResult(null);
			}
			setSettings(null);
			setErrors({});
			toast.success(`Override saved for ${host.name}`);
		},
		onError: (err) => {
			setErrors(fieldErrors(err));
			toast.error(
				refusalWithHosts(err, hostName, "Could not save the override"),
			);
		},
		onSettled: invalidate,
	});

	const clear = useMutation({
		mutationFn: () => policyOverridesAPI.delete(host.id),
		onSuccess: () => {
			setSettings(null);
			if (stored.integrations) setPendingApply(true);
			toast.success(`${host.name} follows its policy again`);
		},
		onError: (err) =>
			toast.error(
				refusalWithHosts(err, hostName, "Could not clear the override"),
			),
		onSettled: invalidate,
	});

	const apply = useMutation({
		mutationFn: () => policyOverridesAPI.applyPending(host.id),
		onSuccess: (data) => {
			setPendingApply(false);
			toast.success(data?.message || "Changes applied");
		},
		onError: (err) => {
			if (err?.response?.status === 400) {
				setPendingApply(false);
				toast.info("This host has no changes waiting.");
				return;
			}
			setApplyResult({
				kind: "error",
				text: refusalMessage(err, "Could not apply the changes"),
			});
		},
	});

	const askClear = async () => {
		const ok = await confirm({
			title: "Clear override",
			message: `Remove every override on ${host.name}? It then follows its policy for everything.`,
			confirmLabel: "Clear override",
		});
		if (ok) clear.mutate();
	};

	if (override.isLoading) {
		return (
			<div className="flex items-center justify-center h-40">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	}
	if (override.error) {
		return (
			<div className="bg-danger-50 dark:bg-danger-900 border border-danger-200 dark:border-danger-700 rounded-md p-4 flex gap-3">
				<AlertTriangle className="h-5 w-5 text-danger-400 flex-shrink-0" />
				<p className="text-sm text-danger-700 dark:text-danger-300">
					{refusalMessage(override.error, "Could not load the override")}
				</p>
			</div>
		);
	}

	const sectionProps = {
		settings: current,
		onChange: (sec, key, value) =>
			setSettings((s) => setSetting(s ?? stored, sec, key, value)),
		errors,
		mode: "override",
		disabled: !canWrite,
	};

	return (
		<div className="space-y-4">
			<div className="card p-4 flex flex-col md:flex-row md:items-center md:justify-between gap-3">
				<div className="flex items-center gap-3 min-w-0">
					<Server className="h-5 w-5 text-primary-600 flex-shrink-0" />
					<div className="min-w-0">
						<Link
							to={`/hosts/${host.id}`}
							className="text-base font-semibold text-secondary-900 dark:text-white hover:underline inline-flex items-center gap-1"
						>
							<span className="truncate">{host.name}</span>
							<ExternalLink className="h-3 w-3 flex-shrink-0" />
						</Link>
						<p className="text-sm text-secondary-500 dark:text-secondary-300">
							{hasOverride
								? "Has an override. Anything set here wins over its policy."
								: "No override. Everything comes from its policy."}
						</p>
					</div>
				</div>
				<div className="flex flex-wrap gap-2">
					<button
						type="button"
						onClick={onClear}
						className="btn-outline gap-2 min-h-[44px] md:min-h-0"
					>
						<X className="h-4 w-4" />
						Choose another host
					</button>
					{canWrite && hasOverride && (
						<button
							type="button"
							onClick={askClear}
							disabled={clear.isPending}
							className="btn-outline gap-2 text-danger-600 dark:text-danger-400 min-h-[44px] md:min-h-0"
						>
							<Trash2 className="h-4 w-4" />
							Clear override
						</button>
					)}
					{canWrite && (
						<button
							type="button"
							onClick={() => once(save)}
							disabled={!dirty || !inheritedReady || save.isPending}
							className="btn-primary gap-2 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
						>
							{save.isPending ? (
								<RefreshCw className="h-4 w-4 animate-spin" />
							) : (
								<Save className="h-4 w-4" />
							)}
							Save override
						</button>
					)}
				</div>
			</div>

			{canWrite && !inheritedReady && (
				<InheritedNotice
					failed={effective.isError}
					onRetry={() => effective.refetch()}
					what="this host's policy"
				/>
			)}

			{pendingApply && (
				<PendingApplyBar
					scope="this host"
					onApply={() => apply.mutate()}
					applying={apply.isPending}
					disabled={!canManageHosts()}
					disabledReason='Applying needs the "Manage Hosts" permission.'
					result={applyResult}
				/>
			)}

			<EffectiveSummary effective={effective.data} />

			<div
				ref={seg.ref}
				className="flex flex-wrap gap-1 glass-segmented"
				data-track
				data-tone="soft"
			>
				{seg.indicator}
				{SECTIONS.map((s) => (
					<button
						key={s.id}
						type="button"
						aria-pressed={section === s.id}
						onClick={() => setSection(s.id)}
						className={`rounded-md px-3 text-sm font-medium min-h-[44px] md:min-h-0 md:h-8 ${
							section === s.id
								? "bg-primary-100 text-primary-900 dark:bg-primary-600 dark:text-white"
								: "text-secondary-600 hover:text-secondary-900 hover:bg-secondary-100 dark:text-secondary-300 dark:hover:text-white dark:hover:bg-secondary-700"
						}`}
					>
						{s.label}
					</button>
				))}
			</div>

			{section === "schedule" && (
				<ScheduleSection {...sectionProps} inherited={inherited} />
			)}
			{section === "reboots" && <RebootSection {...sectionProps} />}
			{section === "run-options" && <RunOptionsSection {...sectionProps} />}
			{section === "integrations" && (
				<IntegrationsSection
					{...sectionProps}
					disabled={!canWrite || !canManageHosts()}
				/>
			)}
			{section === "approval" && (
				<ApprovalSection
					{...sectionProps}
					canManageApprovalRules={canManageApprovalRules()}
				/>
			)}
		</div>
	);
};

const HostOverrides = () => {
	const [searchParams, setSearchParams] = useSearchParams();
	const hostParam = searchParams.get("host");
	const { hostName } = useTargetNames();
	const [picked, setPicked] = useState(null);
	const host = hostParam
		? {
				id: hostParam,
				name: picked?.id === hostParam ? picked.name : hostName(hostParam),
			}
		: null;

	const choose = (t) => {
		setPicked(t);
		setSearchParams(
			(prev) => {
				const next = new URLSearchParams(prev);
				next.set("host", t.id);
				return next;
			},
			{ replace: true },
		);
	};
	const clearHost = () =>
		setSearchParams(
			(prev) => {
				const next = new URLSearchParams(prev);
				next.delete("host");
				return next;
			},
			{ replace: true },
		);

	if (host)
		return <OverrideEditor key={host.id} host={host} onClear={clearHost} />;

	return (
		<section className="card p-4 sm:p-6 space-y-4">
			<div>
				<h2 className="text-lg font-medium text-secondary-900 dark:text-white">
					Host overrides
				</h2>
				<p className="mt-1 text-sm text-secondary-600 dark:text-secondary-300">
					An override sets values for one host that win over its policy. Pick a
					host to see where its policy comes from and change it.
				</p>
			</div>
			<TargetPicker allowGroups={false} onPick={choose} label="Find a host" />
		</section>
	);
};

export default HostOverrides;

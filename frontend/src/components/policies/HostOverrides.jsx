import {
	keepPreviousData,
	useMutation,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import { ArrowLeft, ExternalLink, RefreshCw, Save, Trash2 } from "lucide-react";
import { useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useConfirm } from "../../contexts/ConfirmContext";
import { useToast } from "../../contexts/ToastContext";
import HostScanStatus from "../../ee/vulnerabilities/HostScanStatus";
import { invalidateVulnData } from "../../ee/vulnerabilities/vulnApi";
import { useReadinessNotice } from "../../hooks/useReadinessNotice";
import { adminHostsAPI, formatDate } from "../../utils/api";
import { isHostsNotReady } from "../../utils/hypervisorApi";
import { notReadySentences } from "../../utils/hypervisorText";
import { failedToLoad } from "../../utils/loadErrors";
import {
	fieldErrors,
	policyKeys,
	policyOverridesAPI,
	refusalMessage,
} from "../../utils/policiesApi";
import { formatValue, inheritanceFor } from "../../utils/policyInheritance";
import {
	actionsSummary,
	emptySettings,
	inheritedLoaded,
	scheduleScope,
	scheduleSummary,
	setActions,
	setSetting,
	settingsEqual,
	settingsForWrite,
} from "../../utils/policySettings";
import { REBOOT_POLICY_OPTIONS } from "../../utils/rebootApi";
import LoadError from "../LoadError";
import PageHeader from "../layout/PageHeader";
import TableShell from "../ui/TableShell";
import ActionsSection from "./ActionsSection";
import { refusalWithHosts } from "./AssignmentsPanel";
import InheritedNotice from "./InheritedNotice";
import { useNotReadyGate } from "./NotReadyModal";
import Pager, { PAGE_SIZE } from "./Pager";
import PendingApplyBar from "./PendingApplyBar";
import {
	ApprovalSection,
	IntegrationsSection,
	RebootSection,
	ReportingSection,
	RunOptionsSection,
	ScheduleSection,
} from "./PolicySettingsSections";
import { navEntries } from "./policyNav";
import SectionNav, { useSectionNav } from "./SectionNav";
import { TargetPicker, useTargetNames } from "./targets";
import { useSingleFlight } from "./useSingleFlight";
import { useUnsavedChangesGuard } from "./useUnsavedChangesGuard";

const SOURCE_LABEL = {
	host: "Host",
	group: "Group",
	default: "Default",
	host_lock: "Locked by host",
	alert_settings: "Global alert settings",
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

export const winningText = (win) => {
	if (!win) return "";
	if (win.via === "group")
		return `Follows ${win.name || "a policy"} through group ${win.group_name || "?"}`;
	if (win.via === "host")
		return `Follows ${win.name || "a policy"}, assigned to this host`;
	return win.name
		? `Follows ${win.name}, the Default policy`
		: "Follows the built-in defaults";
};

const EffectiveSummary = ({ effective }) => {
	if (!effective) return null;
	const win = effective.winning_policy;
	const src = effective.sources || {};
	const rows = [
		[
			"Schedule",
			scheduleSummary({ schedule: effective.schedule }),
			src["schedule.trigger"],
		],
		[
			"Snapshot before patching",
			actionsSummary(effective.actions),
			src.actions,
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
		[
			"Host agent down alerts",
			formatValue(
				"reporting.host_down_alerts",
				effective.reporting?.host_down_alerts,
			) ?? "Not set",
			src["reporting.host_down_alerts"],
		],
	];
	return (
		<section className="card p-4 sm:p-6">
			<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
				Effective policy
			</h3>
			{win && (
				<p className="mt-1 text-sm text-secondary-600 dark:text-secondary-300">
					{win.id ? (
						<Link
							to={`/policies/${encodeURIComponent(win.id)}`}
							className="text-primary-600 hover:underline dark:text-primary-400"
						>
							{winningText(win)}
						</Link>
					) : (
						winningText(win)
					)}
				</p>
			)}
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

const OVERRIDE_PREFIX = "override-";

const OverrideEditor = ({ host }) => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const confirm = useConfirm();
	const { hostName } = useTargetNames();
	const { canManagePolicies, canManageHosts, canManageApprovalRules } =
		useAuth();
	const canWrite = canManagePolicies();
	const once = useSingleFlight();
	const gate = useNotReadyGate();
	const noticeReadiness = useReadinessNotice();
	const [settings, setSettings] = useState(null);
	const [errors, setErrors] = useState({});
	const [applyResult, setApplyResult] = useState(null);

	const override = useQuery({
		queryKey: policyKeys.override(host.id),
		queryFn: () => policyOverridesAPI.get(host.id),
	});
	const effective = useQuery({
		queryKey: policyKeys.effective(host.id),
		queryFn: () => policyOverridesAPI.effective(host.id),
	});
	const integrations = useQuery({
		queryKey: ["host-integrations", host.id],
		queryFn: () =>
			adminHostsAPI.getIntegrations(host.id).then((res) => res.data),
		staleTime: 30 * 1000,
	});
	const pending = integrations.data?.pending_config_exists === true;
	const queued = integrations.data?.queued_for_next_check_in === true;
	const inheritedReady = inheritedLoaded(false, effective.isSuccess);

	const stored = override.data?.settings ?? emptySettings();
	const inherited = inheritedSchedule(effective.data);
	const current = settings ?? stored;
	const hasOverride = Boolean(override.data?.updated_at);
	const dirty = settings !== null && !settingsEqual(settings, stored);
	const inherit = inheritanceFor({
		mode: "override",
		effective: effective.data,
	});
	const entries = navEntries({
		prefix: OVERRIDE_PREFIX,
		override: true,
		showWindow:
			scheduleScope(current.schedule, { inherited, override: true }).trigger ===
			"recurring",
		errors,
	});
	const { active, goTo } = useSectionNav(entries.map((e) => e.id));
	useUnsavedChangesGuard(
		dirty && canWrite,
		"This host's override has changes that are not saved.",
	);

	const invalidate = () => {
		queryClient.invalidateQueries({ queryKey: policyKeys.override(host.id) });
		queryClient.invalidateQueries({ queryKey: policyKeys.effective(host.id) });
		queryClient.invalidateQueries({ queryKey: ["host-integrations", host.id] });
		queryClient.invalidateQueries({ queryKey: ["policies", "overrides"] });
		queryClient.invalidateQueries({ queryKey: ["snapshot-readiness"] });
		invalidateVulnData(queryClient);
	};

	const save = useMutation({
		mutationFn: (extra) =>
			policyOverridesAPI.put(
				host.id,
				settingsForWrite(current, { override: true, inherited }),
				extra,
			),
		onSuccess: () => {
			setApplyResult(null);
			setSettings(null);
			setErrors({});
			toast.success(`Override saved for ${host.name}`);
		},
		onError: (err, extra) => {
			if (isHostsNotReady(err)) {
				setErrors({});
				if (!extra) openNotReady(err);
				return;
			}
			setErrors(fieldErrors(err));
			toast.error(
				refusalWithHosts(err, hostName, "Could not save the override"),
			);
		},
		onSettled: invalidate,
	});

	const openNotReady = (error) =>
		gate.open(error, {
			verb: "Save",
			fallback: "Could not save the override",
			send: async (extra, counts) => {
				await save.mutateAsync(extra);
				const text = notReadySentences(counts).join(" ");
				if (text) toast.warning(text);
			},
			recheck: () => ({
				host_ids: [host.id],
				...(Array.isArray(current.actions) ? { actions: current.actions } : {}),
			}),
		});

	const clear = useMutation({
		mutationFn: () => policyOverridesAPI.delete(host.id),
		onSuccess: () => {
			setSettings(null);
			toast.success(`${host.name} follows its policy again`);
			noticeReadiness({ host_ids: [host.id] });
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
			setApplyResult(null);
			toast.success(data?.message || "Changes applied");
		},
		onError: (err) => {
			if (err?.response?.status === 400) {
				toast.info("This host has no changes waiting.");
				return;
			}
			setApplyResult({
				kind: "error",
				text: refusalMessage(err, "Could not apply the changes"),
			});
		},
		onSettled: () =>
			queryClient.invalidateQueries({
				queryKey: ["host-integrations", host.id],
			}),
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
	if (failedToLoad(override)) {
		return <LoadError query={override} what="the override" />;
	}

	const sectionProps = {
		settings: current,
		onChange: (sec, key, value) =>
			setSettings((s) => setSetting(s ?? stored, sec, key, value)),
		errors,
		mode: "override",
		disabled: !canWrite,
		inherit,
		idPrefix: OVERRIDE_PREFIX,
	};

	return (
		<div className="space-y-6">
			<PageHeader
				actions={
					canWrite && (
						<>
							{dirty && (
								<button
									type="button"
									onClick={() => {
										setSettings(null);
										setErrors({});
									}}
									className="btn-outline"
								>
									Discard
								</button>
							)}
							<button
								type="button"
								onClick={() => once(save)}
								disabled={!dirty || !inheritedReady || save.isPending}
								className="btn-primary gap-2 disabled:opacity-50 disabled:cursor-not-allowed"
							>
								{save.isPending ? (
									<RefreshCw className="h-4 w-4 animate-spin" />
								) : (
									<Save className="h-4 w-4" />
								)}
								{save.isPending ? "Saving" : "Save"}
							</button>
						</>
					)
				}
			/>

			<div className="flex flex-col md:flex-row md:items-start md:justify-between gap-4 pb-4 border-b border-secondary-200 dark:border-secondary-600">
				<div className="flex items-start gap-3 min-w-0 flex-1">
					<Link
						to="/policies?tab=overrides"
						aria-label="Back to Host overrides"
						className="mt-1 text-secondary-500 hover:text-secondary-700 dark:text-white dark:hover:text-secondary-200 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-start justify-center"
					>
						<ArrowLeft className="h-5 w-5" />
					</Link>
					<div className="min-w-0 flex-1 space-y-1">
						<h1 className="text-2xl font-semibold text-secondary-900 dark:text-white flex flex-wrap items-center gap-2 min-w-0">
							<span className="break-words">{host.name}</span>
							<span className="badge-secondary">Host override</span>
							<Link
								to={`/hosts/${host.id}`}
								aria-label={`Open host ${host.name}`}
								className="rounded p-1 text-secondary-400 hover:bg-secondary-100 hover:text-secondary-700 dark:hover:bg-secondary-700 dark:hover:text-white min-h-[44px] min-w-[44px] md:min-h-[32px] md:min-w-[32px] inline-flex items-center justify-center"
							>
								<ExternalLink className="h-4 w-4" />
							</Link>
						</h1>
						<p className="text-sm text-secondary-600 dark:text-white/80">
							{hasOverride
								? "Anything set here wins over the host's policy."
								: "No override yet. Everything comes from the host's policy."}
						</p>
					</div>
				</div>
				{canWrite && hasOverride && (
					<button
						type="button"
						onClick={askClear}
						disabled={clear.isPending}
						className="btn-outline gap-2 text-danger-600 dark:text-danger-400 min-h-[44px] md:min-h-0 flex-shrink-0 self-start md:self-auto"
					>
						<Trash2 className="h-4 w-4" />
						Clear override
					</button>
				)}
			</div>

			{canWrite && !inheritedReady && (
				<InheritedNotice
					failed={effective.isError}
					onRetry={() => effective.refetch()}
					what="this host's policy"
				/>
			)}

			{pending && (
				<PendingApplyBar
					scope="this host"
					detail={
						queued
							? "Integration changes for this host are already applied and go to its agent at next check-in."
							: undefined
					}
					onApply={() => apply.mutate()}
					applying={apply.isPending}
					disabled={!canManageHosts()}
					disabledReason='Applying needs the "Manage Hosts" permission.'
					result={applyResult}
				/>
			)}

			<EffectiveSummary effective={effective.data} />

			<div className="lg:grid lg:grid-cols-[12rem_minmax(0,1fr)] lg:gap-6 space-y-6 lg:space-y-0">
				<aside className="sticky top-[var(--app-header-h,3.5rem)] z-20 -mx-4 px-4 py-2 sm:-mx-6 sm:px-6 bg-white/70 dark:bg-black/50 backdrop-blur-md lg:mx-0 lg:px-0 lg:py-0 lg:bg-transparent lg:dark:bg-transparent lg:backdrop-blur-none lg:self-start lg:top-[calc(var(--app-header-h,3.5rem)+1rem)] lg:z-auto">
					<SectionNav
						sections={entries}
						active={active}
						onSelect={goTo}
						label="Override sections"
					/>
				</aside>
				<div className="space-y-6 min-w-0">
					<ScheduleSection {...sectionProps} inherited={inherited} />
					<ActionsSection
						{...sectionProps}
						onActionsChange={(actions) =>
							setSettings((s) => setActions(s ?? stored, actions))
						}
					/>
					<RebootSection {...sectionProps} />
					<RunOptionsSection {...sectionProps} />
					<IntegrationsSection
						{...sectionProps}
						disabled={!canWrite || !canManageHosts()}
						scanStatus={
							<HostScanStatus
								hostId={host.id}
								on={
									effective.data?.integrations?.vuln_scanning_enabled === true
								}
							/>
						}
					/>
					<ApprovalSection
						{...sectionProps}
						canManageApprovalRules={canManageApprovalRules()}
					/>
					<ReportingSection
						{...sectionProps}
						disabled={!canWrite || !canManageHosts()}
					/>
				</div>
			</div>
			{gate.modal}
		</div>
	);
};

const SECTION_NAMES = {
	schedule: "Schedule",
	reboot: "Reboots",
	run_options: "Run options",
	integrations: "Integrations",
	approval: "Approval",
	reporting: "Reporting",
	actions: "Snapshot before patching",
};

const sectionList = (sections) =>
	(sections || []).map((x) => SECTION_NAMES[x] ?? x).join(", ") || "Nothing";

const OverridesList = ({ onOpen }) => {
	const [offset, setOffset] = useState(0);
	const listQuery = useQuery({
		queryKey: policyKeys.overrides(offset),
		queryFn: () => policyOverridesAPI.list({ limit: PAGE_SIZE, offset }),
		placeholderData: keepPreviousData,
	});
	const { data, isLoading } = listQuery;
	const rows = data?.overrides ?? [];
	const total = data?.total ?? 0;
	const open = (row) =>
		onOpen({ id: row.host_id, name: row.friendly_name || row.host_id });
	return (
		<section className="card p-4 sm:p-6 space-y-4">
			<div>
				<h2 className="text-lg font-medium text-secondary-900 dark:text-white">
					Hosts with an override
				</h2>
				<p className="mt-1 text-sm text-secondary-600 dark:text-secondary-300">
					Values set here win over the host's policy.
				</p>
			</div>
			{isLoading ? (
				<div className="flex items-center justify-center h-24">
					<RefreshCw className="h-6 w-6 animate-spin text-primary-600" />
				</div>
			) : failedToLoad(listQuery) ? (
				<LoadError query={listQuery} what="the overrides" />
			) : rows.length === 0 ? (
				<p className="text-sm text-secondary-500 dark:text-white">
					No host has an override. Every host follows its policy.
				</p>
			) : (
				<>
					<TableShell className="hidden md:block" unbounded>
						<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
							<thead className="bg-secondary-50 dark:bg-secondary-700">
								<tr>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
										Host
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
										Overrides
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
										Last changed
									</th>
								</tr>
							</thead>
							<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
								{rows.map((row) => (
									<tr
										key={row.host_id}
										className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors"
									>
										<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm">
											<button
												type="button"
												onClick={() => open(row)}
												className="font-medium text-primary-600 hover:underline dark:text-primary-400"
											>
												{row.friendly_name || row.host_id}
											</button>
										</td>
										<td className="px-3 sm:px-4 py-2 text-sm text-secondary-700 dark:text-secondary-200">
											{sectionList(row.sections)}
										</td>
										<td className="px-3 sm:px-4 py-2 text-sm text-secondary-700 dark:text-secondary-200 xl:whitespace-nowrap">
											{row.updated_at ? formatDate(row.updated_at) : ""}
										</td>
									</tr>
								))}
							</tbody>
						</table>
					</TableShell>
					<div className="md:hidden flex flex-col gap-3" data-glass-table>
						{rows.map((row) => (
							<button
								key={row.host_id}
								type="button"
								onClick={() => open(row)}
								className="card p-4 text-left space-y-1 min-h-[44px]"
							>
								<p className="text-base font-semibold text-secondary-900 dark:text-white">
									{row.friendly_name || row.host_id}
								</p>
								<p className="text-sm text-secondary-500 dark:text-secondary-300">
									{sectionList(row.sections)}
								</p>
							</button>
						))}
					</div>
				</>
			)}
			<Pager
				offset={offset}
				total={total}
				onChange={setOffset}
				noun={total === 1 ? "host" : "hosts"}
			/>
		</section>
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
	if (host) return <OverrideEditor key={host.id} host={host} />;

	return (
		<div className="flex flex-col gap-4">
			<OverridesList onOpen={choose} />
			<section className="card p-4 sm:p-6 space-y-4">
				<div>
					<h2 className="text-lg font-medium text-secondary-900 dark:text-white">
						Find a host
					</h2>
					<p className="mt-1 text-sm text-secondary-600 dark:text-secondary-300">
						An override sets values for one host that win over its policy. Pick
						any host to see where its policy comes from and give it an override.
					</p>
				</div>
				<TargetPicker allowGroups={false} onPick={choose} label="Find a host" />
			</section>
		</div>
	);
};

export default HostOverrides;

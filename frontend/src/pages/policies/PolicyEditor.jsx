import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	AlertTriangle,
	ArrowLeft,
	CalendarClock,
	GitMerge,
	Layers,
	Plug,
	RefreshCw,
	RotateCcw,
	Save,
	SlidersHorizontal,
	Trash2,
	UserCheck,
	Users,
} from "lucide-react";
import { useEffect, useId, useState } from "react";
import {
	Link,
	useNavigate,
	useParams,
	useSearchParams,
} from "react-router-dom";
import PageHeader, { HeaderTabs } from "../../components/layout/PageHeader";
import AssignmentsPanel, {
	refusalWithHosts,
} from "../../components/policies/AssignmentsPanel";
import CoordinationRules from "../../components/policies/CoordinationRules";
import InheritedNotice from "../../components/policies/InheritedNotice";
import PendingApplyBar from "../../components/policies/PendingApplyBar";
import {
	controlClass,
	FieldError,
	NumberField,
} from "../../components/policies/PolicyFields";
import {
	ApprovalSection,
	IntegrationsSection,
	RebootSection,
	RunOptionsSection,
	ScheduleSection,
} from "../../components/policies/PolicySettingsSections";
import RingsPanel from "../../components/policies/RingsPanel";
import { useTargetNames } from "../../components/policies/targets";
import { useSingleFlight } from "../../components/policies/useSingleFlight";
import { useUnsavedChangesGuard } from "../../components/policies/useUnsavedChangesGuard";
import { useAuth } from "../../contexts/AuthContext";
import { useConfirm } from "../../contexts/ConfirmContext";
import { useToast } from "../../contexts/ToastContext";
import { useTabParam } from "../../hooks/useTabParam";
import { policiesListQuery } from "../../queries/pageQueries";
import {
	applyResultMessage,
	fieldErrors,
	pendingSummary,
	policiesAPI,
	policyKeys,
	refusalMessage,
} from "../../utils/policiesApi";
import {
	emptySettings,
	inheritedLoaded,
	setSetting,
	settingsEqual,
	updateBody,
} from "../../utils/policySettings";
import { invalidateHostScope } from "../../utils/queryScopes";

const TABS = [
	{ id: "schedule", label: "Schedule", icon: CalendarClock },
	{ id: "reboots", label: "Reboots", icon: RotateCcw },
	{ id: "coordination", label: "Coordination", icon: GitMerge },
	{ id: "run-options", label: "Run options", icon: SlidersHorizontal },
	{ id: "integrations", label: "Integrations", icon: Plug },
	{ id: "approval", label: "Approval", icon: UserCheck },
	{ id: "assignments", label: "Assignments", icon: Users },
	{ id: "rings", label: "Rings and rollouts", icon: Layers },
];

const SECTION_FOR_TAB = {
	schedule: "schedule",
	reboots: "reboot",
	"run-options": "run_options",
	integrations: "integrations",
	approval: "approval",
};

const formFrom = (p) => ({
	name: p?.name ?? "",
	description: p?.description ?? "",
	priority: p?.priority,
	settings:
		p?.settings && typeof p.settings === "object"
			? p.settings
			: emptySettings(),
});

const PolicyEditorRoute = () => {
	const { id } = useParams();
	return <PolicyEditor key={id} id={id} />;
};

const PolicyEditor = ({ id }) => {
	const navigate = useNavigate();
	const [searchParams, setSearchParams] = useSearchParams();
	const urlTab = searchParams.get("tab");
	const activeTab = TABS.some((t) => t.id === urlTab) ? urlTab : "schedule";
	useTabParam(activeTab);
	const setActiveTab = (tab) =>
		setSearchParams(() => new URLSearchParams({ tab }), { replace: true });
	const queryClient = useQueryClient();
	const toast = useToast();
	const confirm = useConfirm();
	const { hostName } = useTargetNames();
	const {
		canManagePolicies,
		canManageHosts,
		canManageApprovalRules,
		canManagePatching,
	} = useAuth();
	const canWrite = canManagePolicies();
	const nameId = useId();
	const descId = useId();

	const {
		data: policy,
		isLoading,
		error,
		refetch,
	} = useQuery({
		queryKey: policyKeys.detail(id),
		queryFn: () => policiesAPI.get(id),
	});
	const defaults = useQuery({
		...policiesListQuery,
		enabled: Boolean(policy) && !policy?.is_default,
	});
	const inheritedReady = inheritedLoaded(
		policy?.is_default,
		defaults.isSuccess,
	);
	const inherited = policy?.is_default
		? undefined
		: defaults.data?.find((p) => p.is_default)?.settings?.schedule;
	const { data: assignments } = useQuery({
		queryKey: policyKeys.assignments(id),
		queryFn: () => policiesAPI.listAssignments(id),
		enabled: Boolean(policy) && !policy?.is_default,
	});

	const [form, setForm] = useState(() => formFrom(policy));
	const once = useSingleFlight();
	const [dirty, setDirty] = useState(false);
	const [errors, setErrors] = useState({});
	const [saveError, setSaveError] = useState(null);
	const [applyResult, setApplyResult] = useState(null);

	useEffect(() => {
		if (policy && !dirty) setForm(formFrom(policy));
	}, [policy, dirty]);

	const mode = policy?.is_default ? "default" : "policy";
	const unchanged =
		!dirty ||
		!policy ||
		(settingsEqual(form.settings, policy.settings) &&
			form.name === policy.name &&
			(form.description || "") === (policy.description || "") &&
			form.priority === policy.priority);
	useUnsavedChangesGuard(!unchanged && canWrite);

	const onSettingChange = (section, key, value) => {
		setForm((f) => ({
			...f,
			settings: setSetting(f.settings, section, key, value),
		}));
		setDirty(true);
	};
	const setField = (key, value) => {
		setForm((f) => ({ ...f, [key]: value }));
		setDirty(true);
	};

	const save = useMutation({
		mutationFn: () =>
			policiesAPI.update(id, updateBody(policy, form, inherited)),
		onSuccess: (saved) => {
			queryClient.setQueryData(policyKeys.detail(id), (old) => ({
				...old,
				...saved,
			}));
			setDirty(false);
			setErrors({});
			setSaveError(null);
			setApplyResult(null);
			toast.success("Policy saved");
		},
		onError: (err) => {
			setErrors(fieldErrors(err));
			const text = refusalWithHosts(err, hostName, "Could not save the policy");
			setSaveError(text);
			toast.error(text);
		},
		onSettled: () => {
			queryClient.invalidateQueries({ queryKey: policyKeys.list });
			queryClient.invalidateQueries({ queryKey: policyKeys.detail(id) });
		},
	});

	const refreshPending = () => {
		queryClient.invalidateQueries({ queryKey: policyKeys.detail(id) });
		setTimeout(
			() => queryClient.invalidateQueries({ queryKey: policyKeys.detail(id) }),
			5000,
		);
	};

	const apply = useMutation({
		mutationFn: () => policiesAPI.applyPending(id),
		onSuccess: (result) => {
			const msg = applyResultMessage(result);
			setApplyResult(msg.kind === "warning" ? msg : null);
			if (msg.kind !== "warning") {
				toast[msg.kind === "success" ? "success" : "info"](msg.text);
			}
			invalidateHostScope(queryClient);
			refreshPending();
		},
		onError: (err) => {
			setApplyResult({
				kind: "error",
				text: refusalMessage(err, "Could not apply the changes"),
			});
		},
	});

	const remove = useMutation({
		mutationFn: () => policiesAPI.delete(id),
		onSuccess: () => {
			toast.success(`Policy "${policy.name}" deleted`);
			queryClient.removeQueries({ queryKey: policyKeys.detail(id) });
			navigate("/policies");
		},
		onError: (err) =>
			toast.error(
				refusalWithHosts(err, hostName, "Could not delete the policy"),
			),
		onSettled: () => {
			queryClient.invalidateQueries({ queryKey: policyKeys.list });
			invalidateHostScope(queryClient);
		},
	});

	const askDelete = async () => {
		const ok = await confirm({
			title: "Delete policy",
			message: `Delete "${policy.name}"? Its hosts fall back to the next policy that covers them, or the Default policy.`,
			confirmLabel: "Delete policy",
		});
		if (ok) remove.mutate();
	};

	const discard = () => {
		setForm(formFrom(policy));
		setDirty(false);
		setErrors({});
		setSaveError(null);
	};

	if (isLoading) {
		return (
			<div className="flex items-center justify-center h-64">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	}
	if (error || !policy) {
		return (
			<div className="space-y-4">
				<Link
					to="/policies"
					className="inline-flex items-center gap-2 text-sm text-secondary-600 hover:text-secondary-900 dark:text-secondary-300 dark:hover:text-white"
				>
					<ArrowLeft className="h-4 w-4" />
					Back to Host Policies
				</Link>
				<div className="bg-danger-50 dark:bg-danger-900 border border-danger-200 dark:border-danger-700 rounded-md p-4 flex gap-3">
					<AlertTriangle className="h-5 w-5 text-danger-400 flex-shrink-0" />
					<div>
						<h3 className="text-sm font-medium text-danger-800 dark:text-danger-200">
							Could not load the policy
						</h3>
						<p className="text-sm text-danger-700 dark:text-danger-300 mt-1">
							{error?.response?.status === 404
								? "This policy does not exist. It may have been deleted."
								: refusalMessage(error)}
						</p>
						<button
							type="button"
							onClick={() => refetch()}
							className="mt-2 btn-danger text-xs"
						>
							Try again
						</button>
					</div>
				</div>
			</div>
		);
	}

	const sectionProps = {
		settings: form.settings,
		onChange: onSettingChange,
		errors,
		mode,
		disabled: !canWrite,
	};

	const policyTargets = (assignments || []).map((a) => ({
		type: a.target_type,
		id: a.target_id,
		name: a.target_name || a.target_id,
	}));

	const tabBadge = (tabId) => {
		const section = SECTION_FOR_TAB[tabId];
		if (!section) return undefined;
		return Object.keys(errors).some((k) => k.startsWith(`${section}.`))
			? "!"
			: undefined;
	};

	return (
		<div className="space-y-6">
			<PageHeader
				tabs={
					<HeaderTabs
						tabs={TABS.map((t) => ({ ...t, badge: tabBadge(t.id) }))}
						active={activeTab}
						onChange={setActiveTab}
						label="Policy sections"
					/>
				}
				actions={
					canWrite && (
						<>
							{!unchanged && (
								<button type="button" onClick={discard} className="btn-outline">
									Discard
								</button>
							)}
							<button
								type="button"
								onClick={() => once(save)}
								disabled={unchanged || !inheritedReady || save.isPending}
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
				<div className="flex items-start gap-3 min-w-0">
					<Link
						to="/policies"
						aria-label="Back to Host Policies"
						className="mt-1 text-secondary-500 hover:text-secondary-700 dark:text-white dark:hover:text-secondary-200 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-start justify-center"
					>
						<ArrowLeft className="h-5 w-5" />
					</Link>
					<div className="min-w-0">
						<h1 className="text-2xl font-semibold text-secondary-900 dark:text-white flex flex-wrap items-center gap-2">
							<span className="truncate">{policy.name}</span>
							{policy.is_default && (
								<span className="badge-primary">Default</span>
							)}
						</h1>
						<p className="text-sm text-secondary-600 dark:text-white/80 mt-1">
							{policy.is_default
								? "Applies to every host no other policy covers, and fills in what other policies leave unset."
								: `Priority ${policy.priority}. A lower number wins when a host is in several groups.`}
						</p>
					</div>
				</div>
				{canWrite && !policy.is_default && (
					<button
						type="button"
						onClick={askDelete}
						disabled={remove.isPending}
						className="btn-outline gap-2 text-danger-600 dark:text-danger-400 min-h-[44px] md:min-h-0 flex-shrink-0"
					>
						<Trash2 className="h-4 w-4" />
						Delete policy
					</button>
				)}
			</div>

			{canWrite && !inheritedReady && (
				<InheritedNotice
					failed={defaults.isError}
					onRetry={() => defaults.refetch()}
					what="the Default policy"
				/>
			)}

			{saveError && (
				<div
					role="alert"
					className="p-3 bg-danger-50 dark:bg-danger-900 border border-danger-200 dark:border-danger-700 rounded-md flex gap-2"
				>
					<AlertTriangle className="h-5 w-5 text-danger-600 dark:text-danger-400 flex-shrink-0" />
					<p className="text-sm text-danger-700 dark:text-danger-300">
						{saveError}
					</p>
				</div>
			)}

			{(policy.pending_hosts ?? 0) > 0 && (
				<PendingApplyBar
					detail={pendingSummary(policy)}
					onApply={() => apply.mutate()}
					applying={apply.isPending}
					disabled={!canManageHosts()}
					disabledReason='Applying needs the "Manage Hosts" permission.'
					result={applyResult}
				/>
			)}

			{policy.is_default ? (
				<section className="card p-4 sm:p-6">
					<dl className="grid grid-cols-1 md:grid-cols-2 gap-4">
						<div>
							<dt className="text-sm font-medium text-secondary-700 dark:text-white">
								Name
							</dt>
							<dd className="mt-1 text-sm text-secondary-900 dark:text-white">
								{policy.name}
							</dd>
						</div>
						<div className="md:col-span-2">
							<dt className="text-sm font-medium text-secondary-700 dark:text-white">
								Description
							</dt>
							<dd className="mt-1 text-sm text-secondary-900 dark:text-white">
								{policy.description || "None"}
							</dd>
						</div>
					</dl>
					<p className="mt-3 text-xs text-secondary-500 dark:text-secondary-300">
						The Default policy's name and description are fixed. Its settings
						below can still be changed.
					</p>
				</section>
			) : (
				<section className="card p-4 sm:p-6">
					<div className="grid grid-cols-1 md:grid-cols-2 gap-4">
						<div>
							<label
								htmlFor={nameId}
								className="block text-sm font-medium text-secondary-700 dark:text-white mb-1"
							>
								Name <span className="text-danger-500 ml-0.5">*</span>
							</label>
							<input
								id={nameId}
								type="text"
								maxLength={100}
								value={form.name}
								disabled={!canWrite}
								onChange={(e) => setField("name", e.target.value)}
								className={controlClass(errors.name)}
							/>
							<FieldError error={errors.name} />
						</div>
						{!policy.is_default && (
							<NumberField
								label="Priority"
								min={0}
								max={1000000}
								value={form.priority}
								disabled={!canWrite}
								error={errors.priority}
								onChange={(v) => setField("priority", v)}
								help="Lower numbers win. Reordering the list renumbers them."
							/>
						)}
						<div className="md:col-span-2">
							<label
								htmlFor={descId}
								className="block text-sm font-medium text-secondary-700 dark:text-white mb-1"
							>
								Description
							</label>
							<textarea
								id={descId}
								rows={2}
								maxLength={1000}
								value={form.description}
								disabled={!canWrite}
								onChange={(e) => setField("description", e.target.value)}
								className={controlClass(errors.description)}
							/>
							<FieldError error={errors.description} />
						</div>
					</div>
				</section>
			)}

			{activeTab === "schedule" && (
				<ScheduleSection {...sectionProps} inherited={inherited} />
			)}
			{activeTab === "reboots" && <RebootSection {...sectionProps} />}
			{activeTab === "run-options" && <RunOptionsSection {...sectionProps} />}
			{activeTab === "integrations" && (
				<div className="space-y-4">
					{!canManageHosts() && canWrite && (
						<p className="text-sm text-warning-700 dark:text-warning-300">
							Changing integrations needs the "Manage Hosts" permission.
						</p>
					)}
					<IntegrationsSection
						{...sectionProps}
						disabled={!canWrite || !canManageHosts()}
					/>
				</div>
			)}
			{activeTab === "approval" && (
				<ApprovalSection
					{...sectionProps}
					canManageApprovalRules={canManageApprovalRules()}
				/>
			)}
			{activeTab === "coordination" && (
				<section className="space-y-4">
					{canWrite && !canManagePatching() && (
						<p className="text-sm text-warning-700 dark:text-warning-300">
							Changing coordination rules also needs the "Manage Patching"
							permission.
						</p>
					)}
					{policy.is_default ? (
						<>
							<p className="text-sm text-secondary-600 dark:text-secondary-300">
								Coordination rules name groups and hosts, not policies. These
								are every rule in this organisation.
							</p>
							<CoordinationRules />
						</>
					) : (
						<CoordinationRules
							filterTargets={policyTargets}
							shortcut={
								policyTargets.length > 0
									? {
											name: `${policy.name} hosts`.slice(0, 100),
											kind: "max_concurrent",
											limit_count: 1,
											targets: policyTargets.map((t) => ({
												type: t.type,
												id: t.id,
												role: "member",
											})),
										}
									: null
							}
						/>
					)}
				</section>
			)}
			{activeTab === "assignments" && (
				<AssignmentsPanel policy={policy} canWrite={canWrite} />
			)}
			{activeTab === "rings" && (
				<RingsPanel policy={policy} canWrite={canWrite} />
			)}
		</div>
	);
};

export default PolicyEditorRoute;

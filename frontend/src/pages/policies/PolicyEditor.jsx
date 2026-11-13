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
import { useEffect, useRef, useState } from "react";
import {
	Link,
	useNavigate,
	useParams,
	useSearchParams,
} from "react-router-dom";
import PageHeader from "../../components/layout/PageHeader";
import AssignmentsPanel, {
	refusalWithHosts,
} from "../../components/policies/AssignmentsPanel";
import CoordinationRules from "../../components/policies/CoordinationRules";
import InheritedNotice from "../../components/policies/InheritedNotice";
import InlineText from "../../components/policies/InlineText";
import PendingApplyBar from "../../components/policies/PendingApplyBar";
import {
	ApprovalSection,
	IntegrationsSection,
	RebootSection,
	RunOptionsSection,
	ScheduleSection,
} from "../../components/policies/PolicySettingsSections";
import RingsPanel from "../../components/policies/RingsPanel";
import SectionNav, {
	useSectionNav,
} from "../../components/policies/SectionNav";
import { useTargetNames } from "../../components/policies/targets";
import { useSingleFlight } from "../../components/policies/useSingleFlight";
import { useUnsavedChangesGuard } from "../../components/policies/useUnsavedChangesGuard";
import { useAuth } from "../../contexts/AuthContext";
import { useConfirm } from "../../contexts/ConfirmContext";
import { useToast } from "../../contexts/ToastContext";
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
	sectionHasError,
	setSetting,
	settingsEqual,
	updateBody,
} from "../../utils/policySettings";
import { invalidateHostScope } from "../../utils/queryScopes";

export const POLICY_SECTIONS = [
	{
		id: "schedule",
		label: "Schedule",
		icon: CalendarClock,
		settings: "schedule",
	},
	{ id: "reboots", label: "Reboots", icon: RotateCcw, settings: "reboot" },
	{
		id: "run-options",
		label: "Run options",
		icon: SlidersHorizontal,
		settings: "run_options",
	},
	{
		id: "integrations",
		label: "Integrations",
		icon: Plug,
		settings: "integrations",
	},
	{ id: "approval", label: "Approval", icon: UserCheck, settings: "approval" },
	{ id: "coordination", label: "Coordination", icon: GitMerge },
	{ id: "assignments", label: "Assignments", icon: Users },
	{ id: "rings", label: "Rings and rollouts", icon: Layers },
];

export const sectionDomId = (id) => `policy-section-${id}`;

const SECTION_CLASS =
	"space-y-6 scroll-mt-[calc(var(--app-header-h,3.5rem)+4.5rem)] lg:scroll-mt-[calc(var(--app-header-h,3.5rem)+1rem)]";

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
	const [searchParams] = useSearchParams();
	const urlTab = searchParams.get("tab");
	const sectionIds = POLICY_SECTIONS.map((s) => sectionDomId(s.id));
	const { active, goTo } = useSectionNav(sectionIds);
	const jumped = useRef(false);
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

	useEffect(() => {
		if (!policy || jumped.current) return;
		jumped.current = true;
		const fromHash = window.location.hash.replace(/^#policy-section-/, "");
		const target = [urlTab, fromHash].find((t) =>
			POLICY_SECTIONS.some((s) => s.id === t),
		);
		if (target) requestAnimationFrame(() => goTo(sectionDomId(target)));
	}, [policy, urlTab, goTo]);
	const unchanged =
		!dirty ||
		!policy ||
		(settingsEqual(form.settings, policy.settings) &&
			form.name === policy.name &&
			(form.description || "") === (policy.description || ""));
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

	const navSections = POLICY_SECTIONS.map((sec) => ({
		id: sectionDomId(sec.id),
		label: sec.label,
		icon: sec.icon,
		error: sectionHasError(sec, errors),
	}));

	const coordination = (
		<>
			{canWrite && !canManagePatching() && (
				<p className="text-sm text-warning-700 dark:text-warning-300">
					Changing coordination rules also needs the "Manage Patching"
					permission.
				</p>
			)}
			{policy.is_default ? (
				<>
					<p className="text-sm text-secondary-600 dark:text-secondary-300">
						Coordination rules name groups and hosts, not policies. These are
						every rule in this organisation.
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
		</>
	);

	return (
		<div className="space-y-6">
			<PageHeader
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
				<div className="flex items-start gap-3 min-w-0 flex-1">
					<Link
						to="/policies"
						aria-label="Back to Host Policies"
						className="mt-1 text-secondary-500 hover:text-secondary-700 dark:text-white dark:hover:text-secondary-200 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-start justify-center"
					>
						<ArrowLeft className="h-5 w-5" />
					</Link>
					<div className="min-w-0 flex-1 space-y-1">
						<InlineText
							label="Name"
							value={form.name}
							editable={canWrite && !policy.is_default}
							maxLength={100}
							error={errors.name}
							onChange={(v) => setField("name", v)}
							renderValue={(v) => (
								<h1 className="text-2xl font-semibold text-secondary-900 dark:text-white flex flex-wrap items-center gap-2 min-w-0">
									<span className="break-words">{v}</span>
									{policy.is_default && (
										<span className="badge-primary">Default</span>
									)}
								</h1>
							)}
						/>
						<InlineText
							label="Description"
							multiline
							value={form.description}
							editable={canWrite && !policy.is_default}
							maxLength={1000}
							placeholder="What this policy is for"
							error={errors.description}
							onChange={(v) => setField("description", v)}
							renderValue={(v) => (
								<p
									className={`text-sm break-words ${
										v
											? "text-secondary-700 dark:text-secondary-200"
											: "text-secondary-400 dark:text-secondary-400 italic"
									}`}
								>
									{v ||
										(canWrite && !policy.is_default ? "No description" : "")}
								</p>
							)}
						/>
						<p className="text-sm text-secondary-600 dark:text-white/80">
							{policy.is_default
								? "Applies to every host no other policy covers, and fills in what other policies leave unset. Its name and description are fixed."
								: `Priority ${policy.priority}. A lower number wins when a host is in several groups; reorder the list to change it.`}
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

			<div className="lg:grid lg:grid-cols-[12rem_minmax(0,1fr)] lg:gap-6 space-y-6 lg:space-y-0">
				<aside className="lg:self-start lg:sticky lg:top-[calc(var(--app-header-h,3.5rem)+1rem)]">
					<SectionNav
						sections={navSections}
						active={active}
						onSelect={goTo}
						label="Policy sections"
					/>
				</aside>
				<div className="space-y-10 min-w-0">
					<div id={sectionDomId("schedule")} className={SECTION_CLASS}>
						<ScheduleSection {...sectionProps} inherited={inherited} />
					</div>
					<div id={sectionDomId("reboots")} className={SECTION_CLASS}>
						<RebootSection {...sectionProps} />
					</div>
					<div id={sectionDomId("run-options")} className={SECTION_CLASS}>
						<RunOptionsSection {...sectionProps} />
					</div>
					<div id={sectionDomId("integrations")} className={SECTION_CLASS}>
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
					<div id={sectionDomId("approval")} className={SECTION_CLASS}>
						<ApprovalSection
							{...sectionProps}
							canManageApprovalRules={canManageApprovalRules()}
						/>
					</div>
					<section
						id={sectionDomId("coordination")}
						aria-labelledby={`${sectionDomId("coordination")}-title`}
						className={SECTION_CLASS}
					>
						<h2
							id={`${sectionDomId("coordination")}-title`}
							className="text-lg font-medium text-secondary-900 dark:text-white"
						>
							Coordination
						</h2>
						{coordination}
					</section>
					<div id={sectionDomId("assignments")} className={SECTION_CLASS}>
						<AssignmentsPanel policy={policy} canWrite={canWrite} />
					</div>
					<div id={sectionDomId("rings")} className={SECTION_CLASS}>
						<RingsPanel policy={policy} canWrite={canWrite} />
					</div>
				</div>
			</div>
		</div>
	);
};

export default PolicyEditorRoute;

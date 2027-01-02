import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	AlertTriangle,
	ArrowLeft,
	RefreshCw,
	Save,
	Trash2,
} from "lucide-react";
import { useEffect, useRef, useState } from "react";
import {
	Link,
	useNavigate,
	useParams,
	useSearchParams,
} from "react-router-dom";
import LoadError from "../../components/LoadError";
import PageHeader from "../../components/layout/PageHeader";
import ActionsSection from "../../components/policies/ActionsSection";
import AssignmentsPanel, {
	refusalWithHosts,
} from "../../components/policies/AssignmentsPanel";
import CoordinationRules from "../../components/policies/CoordinationRules";
import InheritedNotice from "../../components/policies/InheritedNotice";
import InlineText from "../../components/policies/InlineText";
import { useNotReadyGate } from "../../components/policies/NotReadyModal";
import NotReadyPanel from "../../components/policies/NotReadyPanel";
import PendingApplyBar from "../../components/policies/PendingApplyBar";
import { SECTION_SCROLL_CLASS } from "../../components/policies/PolicyFields";
import {
	ApprovalSection,
	IntegrationsSection,
	RebootSection,
	ReportingSection,
	RunOptionsSection,
	ScheduleSection,
} from "../../components/policies/PolicySettingsSections";
import {
	navEntries,
	sectionFromLink,
} from "../../components/policies/policyNav";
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
import { useReadinessChange } from "../../hooks/useReadinessNotice";
import { policiesListQuery } from "../../queries/pageQueries";
import { isHostsNotReady } from "../../utils/hypervisorApi";
import { notReadySentences } from "../../utils/hypervisorText";
import { failedToLoad } from "../../utils/loadErrors";
import {
	applyResultMessage,
	fieldErrors,
	pendingSummary,
	policiesAPI,
	policyKeys,
	refusalMessage,
} from "../../utils/policiesApi";
import { inheritanceFor } from "../../utils/policyInheritance";
import {
	emptySettings,
	inheritedLoaded,
	scheduleScope,
	setActions,
	setSetting,
	settingsEqual,
	updateBody,
	windowProblems,
} from "../../utils/policySettings";
import { invalidateHostScope } from "../../utils/queryScopes";

const PREFIX = "policy-";

const scrollSection = (extra = "") => `${SECTION_SCROLL_CLASS} ${extra}`.trim();

const formFrom = (p) => ({
	name: p?.name ?? "",
	description: p?.description ?? "",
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
	const assignmentsQuery = useQuery({
		queryKey: policyKeys.assignments(id),
		queryFn: () => policiesAPI.listAssignments(id),
		enabled: Boolean(policy) && !policy?.is_default,
	});

	const assignments = assignmentsQuery.data;

	const [form, setForm] = useState(() => formFrom(policy));
	const once = useSingleFlight();
	const gate = useNotReadyGate();
	const withReadiness = useReadinessChange();
	const [dirty, setDirty] = useState(false);
	const [errors, setErrors] = useState({});
	const [saveError, setSaveError] = useState(null);
	const [applyResult, setApplyResult] = useState(null);
	const [windowChecked, setWindowChecked] = useState(false);

	useEffect(() => {
		if (policy && !dirty) setForm(formFrom(policy));
	}, [policy, dirty]);

	const mode = policy?.is_default ? "default" : "policy";
	const defaultSettings = policy?.is_default
		? undefined
		: defaults.data?.find((p) => p.is_default)?.settings;
	const inherit = inheritanceFor({ mode, defaultSettings });
	const windowIssues = inheritedReady
		? windowProblems(form.settings?.schedule, inherited)
		: {};
	const storedIncomplete =
		inheritedReady &&
		Object.keys(windowProblems(policy?.settings?.schedule, inherited)).length >
			0;
	const windowBlocked = Object.keys(windowIssues).length > 0;
	const showWindowIssues = windowBlocked && (windowChecked || storedIncomplete);
	const shownErrors = showWindowIssues
		? { ...windowIssues, ...errors }
		: errors;
	const entries = navEntries({
		prefix: PREFIX,
		showWindow:
			scheduleScope(form.settings?.schedule, { inherited }).trigger ===
			"recurring",
		errors: shownErrors,
	});
	const { active, goTo } = useSectionNav(entries.map((e) => e.id));

	const entryKeys = entries.map((e) => e.key).join("|");
	// biome-ignore lint/correctness/useExhaustiveDependencies: entryKeys stands for entries
	useEffect(() => {
		if (!policy || jumped.current) return;
		const key = sectionFromLink(
			urlTab,
			window.location.hash,
			PREFIX,
			navEntries({ prefix: PREFIX, showWindow: true }),
		);
		if (!key) {
			jumped.current = true;
			window.scrollTo(0, 0);
			return;
		}
		if (entries.some((e) => e.key === key)) {
			jumped.current = true;
			requestAnimationFrame(() => goTo(`${PREFIX}${key}`, { settle: true }));
		} else if (inheritedReady) {
			jumped.current = true;
		}
	}, [policy, urlTab, goTo, entryKeys, inheritedReady]);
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
	const onActionsChange = (actions) => {
		setForm((f) => ({ ...f, settings: setActions(f.settings, actions) }));
		setDirty(true);
	};
	const setField = (key, value) => {
		setForm((f) => ({ ...f, [key]: value }));
		setDirty(true);
	};

	const save = useMutation({
		mutationFn: (extra) =>
			policiesAPI.update(id, {
				...updateBody(policy, form, inherited),
				...extra,
			}),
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
		onError: (err, extra) => {
			if (isHostsNotReady(err)) {
				setErrors({});
				setSaveError(null);
				if (!extra) openNotReady(err);
				return;
			}
			setErrors(fieldErrors(err));
			const text = refusalWithHosts(err, hostName, "Could not save the policy");
			setSaveError(text);
			toast.error(text);
		},
		onSettled: () => {
			queryClient.invalidateQueries({ queryKey: policyKeys.all });
			queryClient.invalidateQueries({ queryKey: ["snapshot-readiness"] });
		},
	});

	const openNotReady = (err) =>
		gate.open(err, {
			verb: "Save",
			fallback: "Could not save the policy",
			send: async (extra, counts) => {
				await save.mutateAsync(extra);
				const text = notReadySentences(counts).join(" ");
				if (text) toast.warning(text);
			},
			recheck: () => ({
				policy_id: id,
				actions: form.settings?.actions ?? defaultSettings?.actions ?? [],
			}),
		});

	const onSave = () => {
		if (windowBlocked) {
			setWindowChecked(true);
			goTo(`${PREFIX}recurring-window`);
			return;
		}
		once(save);
	};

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
		mutationFn: () =>
			withReadiness(() => policiesAPI.delete(id), { deletes: id }),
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
		setWindowChecked(false);
	};

	if (isLoading) {
		return (
			<div className="flex items-center justify-center h-64">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	}
	if (!policy) {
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
		inherit,
		idPrefix: PREFIX,
		settings: form.settings,
		onChange: onSettingChange,
		errors: shownErrors,
		mode,
		disabled: !canWrite,
	};

	const policyTargets = (assignments || []).map((a) => ({
		type: a.target_type,
		id: a.target_id,
		name: a.target_name || a.target_id,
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
					<CoordinationRules embedded />
				</>
			) : failedToLoad(assignmentsQuery) ? (
				<LoadError query={assignmentsQuery} what="this policy's assignments" />
			) : (
				<CoordinationRules
					embedded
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
								onClick={onSave}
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
									{v ? (
										<span className="break-words">{v}</span>
									) : (
										<span className="text-secondary-400 dark:text-secondary-500 italic">
											Untitled
										</span>
									)}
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
								? "Fills in what other policies leave unset. Its name and description are fixed."
								: `Priority ${policy.priority}. A lower number wins when a host is in several groups; reorder the list to change it.`}
						</p>
					</div>
				</div>
				{canWrite && !policy.is_default && (
					<button
						type="button"
						onClick={askDelete}
						disabled={remove.isPending}
						className="btn-outline gap-2 text-danger-600 dark:text-danger-400 min-h-[44px] md:min-h-0 flex-shrink-0 self-start md:self-auto"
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

			{showWindowIssues && (
				<div
					role="alert"
					className="p-3 bg-warning-50 dark:bg-warning-900 border border-warning-200 dark:border-warning-700 rounded-md flex gap-2"
				>
					<AlertTriangle className="h-5 w-5 text-warning-600 dark:text-warning-400 flex-shrink-0" />
					<p className="text-sm text-warning-800 dark:text-warning-200">
						{storedIncomplete && !windowChecked
							? "This policy's recurring window is missing settings it needs, so its hosts are not patched on the schedule you expect. Fill in the highlighted fields, or choose another trigger."
							: "This recurring window is missing settings it needs. Fill in the highlighted fields, or choose another trigger, before saving."}
					</p>
				</div>
			)}

			<NotReadyPanel policyId={id} count={policy.not_ready_count ?? 0} />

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
				<aside className="sticky top-[var(--app-header-h,3.5rem)] z-20 -mx-4 px-4 py-2 sm:-mx-6 sm:px-6 bg-white/70 dark:bg-black/50 backdrop-blur-md lg:mx-0 lg:px-0 lg:py-0 lg:bg-transparent lg:dark:bg-transparent lg:backdrop-blur-none lg:self-start lg:top-[calc(var(--app-header-h,3.5rem)+1rem)] lg:z-auto">
					<SectionNav
						sections={entries}
						active={active}
						onSelect={goTo}
						label="Policy sections"
					/>
				</aside>
				<div className="space-y-6 min-w-0">
					<ScheduleSection {...sectionProps} inherited={inherited} />
					<ActionsSection {...sectionProps} onActionsChange={onActionsChange} />
					<RebootSection {...sectionProps} />
					<RunOptionsSection {...sectionProps} />
					{!canManageHosts() && canWrite && (
						<p className="text-sm text-warning-700 dark:text-warning-300">
							Changing integrations or reporting needs the "Manage Hosts"
							permission.
						</p>
					)}
					<IntegrationsSection
						{...sectionProps}
						disabled={!canWrite || !canManageHosts()}
					/>
					<ApprovalSection
						{...sectionProps}
						canManageApprovalRules={canManageApprovalRules()}
					/>
					<ReportingSection
						{...sectionProps}
						disabled={!canWrite || !canManageHosts()}
					/>
					<section
						id={`${PREFIX}coordination`}
						aria-labelledby={`${PREFIX}coordination-title`}
						className={`card p-4 sm:p-6 space-y-4 ${scrollSection()}`}
					>
						<h2
							id={`${PREFIX}coordination-title`}
							className="text-lg font-medium text-secondary-900 dark:text-white"
						>
							Coordination
						</h2>
						{coordination}
					</section>
					<div id={`${PREFIX}assignments`} className={scrollSection()}>
						<AssignmentsPanel
							policy={policy}
							canWrite={canWrite}
							inherited={inherited}
							actions={policy.settings?.actions ?? defaultSettings?.actions}
							ready={inheritedReady}
						/>
					</div>
					<RingsPanel policy={policy} canWrite={canWrite} idPrefix={PREFIX} />
				</div>
			</div>
			{gate.modal}
		</div>
	);
};

export default PolicyEditorRoute;

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	AlertTriangle,
	ChevronDown,
	GitMerge,
	ListOrdered,
	Plus,
	RefreshCw,
	ScrollText,
	Server,
	X,
} from "lucide-react";
import { useId, useRef, useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import PageHeader, {
	HeaderIconButton,
	HeaderTabs,
} from "../components/layout/PageHeader";
import { refusalWithHosts } from "../components/policies/AssignmentsPanel";
import CoordinationRules from "../components/policies/CoordinationRules";
import HostOverrides from "../components/policies/HostOverrides";
import { controlClass, FieldError } from "../components/policies/PolicyFields";
import PolicyList from "../components/policies/PolicyList";
import { useTargetNames } from "../components/policies/targets";
import ModalPortal from "../components/ui/ModalPortal";
import { useDialogFocus } from "../components/ui/useDialogFocus";
import { useAuth } from "../contexts/AuthContext";
import { useToast } from "../contexts/ToastContext";
import { usePageRefresh } from "../hooks/usePageRefresh";
import { useReadinessChange } from "../hooks/useReadinessNotice";
import { useTabParam } from "../hooks/useTabParam";
import {
	policiesListQuery,
	policyUpgradeNotesQuery,
} from "../queries/pageQueries";
import {
	fieldErrors,
	policiesAPI,
	policyKeys,
	refusalMessage,
} from "../utils/policiesApi";
import {
	emptySettings,
	formatMinutes,
	moveItem,
	reorderIds,
	sortPolicies,
	withNewPriorities,
} from "../utils/policySettings";

const TABS = [
	{ id: "policies", label: "Policies", icon: ListOrdered },
	{ id: "coordination", label: "Coordination", icon: GitMerge },
	{ id: "overrides", label: "Host overrides", icon: Server },
];

const EXCLUSION_OUTCOMES = {
	set_to_manual: "Its trigger is now Manual.",
	ring: "Not changed, because a rollout ring names this host: it is patched with its ring.",
	own_schedule:
		"Not changed, because its override has a schedule of its own: it is patched by it.",
	not_applied:
		"Not changed, because that policy does not apply to it now. It would be patched if that changes.",
};

const startWords = (start) => {
	switch (start?.start) {
		case "delayed":
			return `${formatMinutes(start.minutes)} after someone starts them`;
		case "fixed_time":
			return `at ${start.time} (${start.timezone || "organisation time zone"})`;
		default:
			return "immediately";
	}
};

const startChange = (note) => {
	const before =
		note.outcome === "ambiguous"
			? "it depended on which of its groups came first"
			: startWords(note.old_start);
	const where = note.policy_name || "its host override";
	const now =
		note.new_start?.start === "refused"
			? `refused, because ${where} sets no start time`
			: `${startWords(note.new_start)}, set in ${where}`;
	return `Before: ${before}. Now: ${now}.`;
};

const NOTE_KINDS = {
	start_changed: {
		title: (n) =>
			`Manual patch runs start at another time on ${n} ${n === 1 ? "host" : "hosts"}`,
		body: "When a run that a person or an AI assistant starts begins is now set in Host Policies, no longer in the old patch policies. On these hosts that gives another start time than before. Check the new time, and change Manual patch runs start in the policy or host override if it is not what you want.",
		detail: startChange,
	},
	delay_missing: {
		title: (n) =>
			`Manual patch runs are refused on ${n} ${n === 1 ? "host" : "hosts"} until a start time is set`,
		body: "The host override or policy delays runs that people start, but does not say how long. PatchMon did not put the number back where it was not certain, or where it would also have delayed automatic runs. Set the delay in the override or policy, or choose Immediately there. Until then a run starts only with Run immediately.",
		detail: startChange,
	},
	patch_exclusion: {
		title: (n) =>
			`${n} ${n === 1 ? "host was" : "hosts were"} excluded from a patch policy before the upgrade`,
		body: "Host Policies have no exclusions. Where the policy a host was excluded from now applies to it, the upgrade set its trigger to Manual in a host override, so no policy patches it on its own. Some hosts were left as they are: the list says which and why. Set the trigger of a host to Manual if no policy should patch it, or to Inherit if it should follow its policy.",
		detail: (note) =>
			`Was excluded from ${note.policy_name}. ${EXCLUSION_OUTCOMES[note.outcome] ?? EXCLUSION_OUTCOMES.set_to_manual}`,
	},
	multi_group: {
		title: (n) =>
			`${n} ${n === 1 ? "host" : "hosts"} changed policy in the upgrade`,
		body: "These hosts were in several groups whose patch policies differed. Each now follows the group policy with the lowest priority number. Where that would have changed its timing, the old timing is kept as a host override.",
		detail: (note) =>
			`Now follows ${note.policy_name || "its group policy"}${note.legacy_timing_kept ? ", old timing kept" : ""}`,
	},
	legacy_integrations: {
		title: (n) =>
			`${n} ${n === 1 ? "host keeps its" : "hosts keep their"} integration settings from before the upgrade`,
		body: "The upgrade copied each host's Docker, compliance mode, OpenSCAP and Docker Bench settings into a host override, so nothing changed on the host. While the override sets them, the integration settings of the host's policies do not apply to it. To let a host follow its policy, remove those settings from its override, or remove the override. Removing the override also removes a Manual trigger set in it.",
		detail: () => "Integration settings kept in its host override",
	},
};

const UpgradeNoteGroup = ({ kind, notes, total, canWrite }) => {
	const toast = useToast();
	const queryClient = useQueryClient();
	const [open, setOpen] = useState(false);
	const listId = useId();
	const ack = useMutation({
		mutationFn: () => policiesAPI.acknowledgeUpgradeNotesOfKind(kind),
		onSuccess: (data) =>
			toast.success(
				`${data?.acknowledged ?? 0} ${data?.acknowledged === 1 ? "note" : "notes"} acknowledged`,
			),
		onError: (err) =>
			toast.error(refusalMessage(err, "Could not acknowledge the notes")),
		onSettled: () =>
			queryClient.invalidateQueries({ queryKey: policyKeys.upgradeNotes }),
	});
	const titleId = useId();
	const text = NOTE_KINDS[kind];
	const n = Math.max(total, notes.length);
	return (
		<section
			aria-labelledby={titleId}
			className="card p-4 border-l-4 border-l-warning-500 space-y-3"
		>
			<div className="flex flex-col md:flex-row md:items-start md:justify-between gap-3">
				<div className="flex items-start gap-3">
					<AlertTriangle className="h-5 w-5 text-warning-600 dark:text-warning-400 flex-shrink-0 mt-0.5" />
					<div>
						<p
							id={titleId}
							className="text-sm font-medium text-secondary-900 dark:text-white"
						>
							{text.title(n)}
						</p>
						<p className="text-sm text-secondary-600 dark:text-secondary-300">
							{text.body}
						</p>
					</div>
				</div>
				<div className="flex flex-wrap gap-2 flex-shrink-0">
					<button
						type="button"
						aria-expanded={open}
						aria-controls={listId}
						onClick={() => setOpen((v) => !v)}
						className="btn-outline gap-2 min-h-[44px] md:min-h-0"
					>
						<ChevronDown
							className={`h-4 w-4 transition-transform duration-200 ${open ? "rotate-180" : ""}`}
						/>
						{open ? "Hide hosts" : "Show hosts"}
					</button>
					{canWrite && (
						<button
							type="button"
							onClick={() => ack.mutate()}
							disabled={ack.isPending}
							className="btn-primary gap-2 min-h-[44px] md:min-h-0"
						>
							{ack.isPending && <RefreshCw className="h-4 w-4 animate-spin" />}
							Acknowledge
						</button>
					)}
				</div>
			</div>
			{open && (
				<ul
					id={listId}
					className="divide-y divide-secondary-200 dark:divide-secondary-600 rounded-md border border-secondary-200 dark:border-secondary-600"
				>
					{notes.map((note) => (
						<li
							key={note.id}
							className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-1 px-3 py-2 text-sm"
						>
							<Link
								to={`/policies?tab=overrides&host=${encodeURIComponent(note.host_id)}`}
								className="font-medium text-primary-600 hover:underline dark:text-primary-400"
							>
								{note.friendly_name || note.host_id}
							</Link>
							<span className="text-secondary-600 dark:text-secondary-300">
								{text.detail(note)}
							</span>
						</li>
					))}
					{n > notes.length && (
						<li className="px-3 py-2 text-sm text-secondary-600 dark:text-secondary-300">
							And {n - notes.length} more.{" "}
							<Link
								to="/policies?tab=overrides"
								className="text-primary-600 hover:underline dark:text-primary-400"
							>
								See all host overrides
							</Link>
						</li>
					)}
				</ul>
			)}
		</section>
	);
};

const openNoteCount = (data) =>
	Object.keys(NOTE_KINDS).reduce(
		(sum, kind) => sum + (data?.counts?.[kind] ?? 0),
		0,
	);

export const UpgradeNotes = ({ canWrite }) => {
	const { data } = useQuery(policyUpgradeNotesQuery);
	const notes = data?.notes;
	if (!notes || notes.length === 0) return null;
	const byKind = new Map();
	for (const note of notes) {
		if (!NOTE_KINDS[note.kind]) continue;
		if (!byKind.has(note.kind)) byKind.set(note.kind, []);
		byKind.get(note.kind).push(note);
	}
	return (
		<div className="flex flex-col gap-4">
			{Object.keys(NOTE_KINDS)
				.filter((kind) => byKind.has(kind))
				.map((kind) => (
					<UpgradeNoteGroup
						key={kind}
						kind={kind}
						notes={byKind.get(kind)}
						total={data.counts?.[kind] ?? 0}
						canWrite={canWrite}
					/>
				))}
		</div>
	);
};

export const NewPolicyModal = ({ isOpen, onClose }) => {
	const panelRef = useRef(null);
	const titleId = useId();
	const nameId = useId();
	const descId = useId();
	const navigate = useNavigate();
	const toast = useToast();
	const queryClient = useQueryClient();
	const [name, setName] = useState("");
	const [description, setDescription] = useState("");
	const [errors, setErrors] = useState({});
	useDialogFocus(panelRef, { isOpen, onClose });
	const create = useMutation({
		mutationFn: () =>
			policiesAPI.create({
				name,
				description: description || undefined,
				settings: emptySettings(),
			}),
		onSuccess: (p) => {
			toast.success(`Policy "${p.name}" created`);
			queryClient.invalidateQueries({ queryKey: policyKeys.list });
			navigate(`/policies/${p.id}`);
		},
		onError: (err) => {
			setErrors(fieldErrors(err));
			toast.error(refusalMessage(err, "Could not create the policy"));
		},
	});
	if (!isOpen) return null;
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
				<form
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					onSubmit={(e) => {
						e.preventDefault();
						create.mutate();
					}}
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-lg w-full relative z-10"
				>
					<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex items-center justify-between">
						<h3
							id={titleId}
							className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2"
						>
							<ScrollText className="h-5 w-5 text-primary-600" />
							New policy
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
					<div className="px-6 py-4 space-y-4">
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
								value={name}
								onChange={(e) => setName(e.target.value)}
								className={controlClass(errors.name)}
							/>
							<FieldError error={errors.name} />
						</div>
						<div>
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
								value={description}
								onChange={(e) => setDescription(e.target.value)}
								className={controlClass(errors.description)}
							/>
							<FieldError error={errors.description} />
						</div>
						<p className="text-xs text-secondary-500 dark:text-secondary-300">
							A new policy goes to the end of the list and inherits everything
							from the Default policy until you change it.
						</p>
					</div>
					<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex flex-col-reverse sm:flex-row sm:justify-end gap-3">
						<button
							type="button"
							onClick={onClose}
							className="btn-outline min-h-[44px] md:min-h-0"
						>
							Cancel
						</button>
						<button
							type="submit"
							disabled={!name.trim() || create.isPending}
							className="btn-primary gap-2 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
						>
							{create.isPending && (
								<RefreshCw className="h-4 w-4 animate-spin" />
							)}
							Create policy
						</button>
					</div>
				</form>
			</div>
		</ModalPortal>
	);
};

const PoliciesTab = ({ canWrite }) => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const { hostName } = useTargetNames();
	const { data, isLoading, error, refetch } = useQuery(policiesListQuery);
	const policies = sortPolicies(data);
	const withReadiness = useReadinessChange();

	const reorder = useMutation({
		mutationFn: (ordered) =>
			withReadiness(() => policiesAPI.reorder(reorderIds(ordered))),
		onMutate: async (ordered) => {
			await queryClient.cancelQueries({ queryKey: policyKeys.list });
			const previous = queryClient.getQueryData(policyKeys.list);
			queryClient.setQueryData(policyKeys.list, withNewPriorities(ordered));
			return { previous };
		},
		onError: (err, _v, ctx) => {
			if (ctx?.previous)
				queryClient.setQueryData(policyKeys.list, ctx.previous);
			toast.error(
				refusalWithHosts(err, hostName, "Could not reorder the policies"),
			);
		},
		onSettled: () =>
			queryClient.invalidateQueries({ queryKey: policyKeys.all }),
	});

	if (isLoading) {
		return (
			<div className="flex items-center justify-center h-64">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	}
	if (error && !data) {
		return (
			<div className="bg-danger-50 dark:bg-danger-900 border border-danger-200 dark:border-danger-700 rounded-md p-4 flex gap-3">
				<AlertTriangle className="h-5 w-5 text-danger-400 flex-shrink-0" />
				<div>
					<h3 className="text-sm font-medium text-danger-800 dark:text-danger-200">
						Could not load policies
					</h3>
					<p className="text-sm text-danger-700 dark:text-danger-300 mt-1">
						{refusalMessage(error)}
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
		);
	}

	const onReorder = (from, to) => {
		const others = policies.filter((p) => !p.is_default);
		const defaults = policies.filter((p) => p.is_default);
		reorder.mutate([...moveItem(others, from, to), ...defaults]);
	};

	return (
		<div className="flex flex-col gap-4">
			<UpgradeNotes canWrite={canWrite} />
			<p className="text-sm text-secondary-600 dark:text-secondary-300">
				A host takes its policy from its own override, then a policy assigned to
				the host, then the highest policy in this list among its groups, then
				the Default policy. Settings are never mixed between two group policies.
				{canWrite && (
					<>
						<span className="hidden md:inline">
							{" "}
							Drag a row, or use the arrows, to change the order.
						</span>
						<span className="md:hidden">
							{" "}
							Use the arrows to change the order.
						</span>
					</>
				)}
			</p>
			<PolicyList
				policies={policies}
				canWrite={canWrite}
				onReorder={onReorder}
				busy={reorder.isPending}
			/>
		</div>
	);
};

const Policies = () => {
	const [searchParams, setSearchParams] = useSearchParams();
	const urlTab = searchParams.get("tab");
	const activeTab = TABS.some((t) => t.id === urlTab) ? urlTab : "policies";
	const editingOverride =
		activeTab === "overrides" && Boolean(searchParams.get("host"));
	useTabParam(activeTab);
	const setActiveTab = (tab) =>
		setSearchParams(() => new URLSearchParams({ tab }));
	const { canManagePolicies, canManagePatching } = useAuth();
	const canWrite = canManagePolicies();
	const [creating, setCreating] = useState(false);
	const { refresh, isRefreshing } = usePageRefresh([
		policyKeys.all,
		policyKeys.coordination,
	]);
	const { data: notesData } = useQuery(policyUpgradeNotesQuery);
	const openNotes = openNoteCount(notesData);

	if (editingOverride) return <HostOverrides />;

	return (
		<div className="space-y-4">
			<PageHeader
				tabs={
					<HeaderTabs
						tabs={TABS.map((t) =>
							t.id === "policies" && openNotes > 0
								? { ...t, badge: openNotes }
								: t,
						)}
						active={activeTab}
						onChange={setActiveTab}
						label="Host Policies sections"
					/>
				}
				actions={
					<>
						<HeaderIconButton
							icon={RefreshCw}
							label="Refresh host policies"
							onClick={refresh}
							disabled={isRefreshing}
							spinning={isRefreshing}
						/>
						{activeTab === "policies" && canWrite && (
							<button
								type="button"
								onClick={() => setCreating(true)}
								className="btn-primary gap-2"
							>
								<Plus className="h-4 w-4" />
								<span className="hidden sm:inline">New policy</span>
								<span className="sm:hidden">New</span>
							</button>
						)}
					</>
				}
			/>
			{activeTab === "policies" && <PoliciesTab canWrite={canWrite} />}
			{activeTab === "coordination" && (
				<>
					{canWrite && !canManagePatching() && (
						<p className="text-sm text-warning-700 dark:text-warning-300">
							Changing coordination rules also needs the "Manage Patching"
							permission.
						</p>
					)}
					<CoordinationRules />
				</>
			)}
			{activeTab === "overrides" && <HostOverrides />}
			<NewPolicyModal
				key={creating ? "open" : "closed"}
				isOpen={creating}
				onClose={() => setCreating(false)}
			/>
		</div>
	);
};

export default Policies;

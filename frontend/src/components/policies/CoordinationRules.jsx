import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	AlertTriangle,
	Edit,
	GitMerge,
	Plus,
	RefreshCw,
	Trash2,
	X,
} from "lucide-react";
import { useId, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useConfirm } from "../../contexts/ConfirmContext";
import { useToast } from "../../contexts/ToastContext";
import { coordinationRulesQuery } from "../../queries/pageQueries";
import {
	coordinationAPI,
	cyclePath,
	fieldErrors,
	policyKeys,
	refusalMessage,
} from "../../utils/policiesApi";
import PageHeader, { HeaderActionButton } from "../layout/PageHeader";
import ModalPortal from "../ui/ModalPortal";
import TableShell from "../ui/TableShell";
import Toggle from "../ui/Toggle";
import { useDialogFocus } from "../ui/useDialogFocus";
import {
	controlClass,
	FieldError,
	NumberField,
	SegmentedField,
} from "./PolicyFields";
import {
	FixedTargetPicker,
	TargetChip,
	TargetPicker,
	useTargetNames,
} from "./targets";
import { useSingleFlight } from "./useSingleFlight";

export const KIND_LABELS = {
	max_concurrent: "At most N at once",
	mutually_exclusive: "One at a time",
	after: "After other hosts",
};

export const CycleBadge = ({ value }) => {
	if (value === true)
		return <span className="badge-danger w-fit">Loop found</span>;
	if (value === false)
		return <span className="badge-success w-fit">No loop</span>;
	return <span className="badge-secondary w-fit">Not checked</span>;
};

export const ruleBody = (rule) => ({
	name: rule.name,
	kind: rule.kind,
	limit_count:
		rule.kind === "max_concurrent"
			? (rule.limit_count ?? undefined)
			: undefined,
	reboots_only: Boolean(rule.reboots_only),
	wait_minutes: rule.wait_minutes ?? undefined,
	enabled: rule.enabled !== false,
	targets: (rule.targets || []).map((t) => ({
		type: t.type,
		id: t.id,
		role: t.role || "member",
	})),
});

const ruleOptions = (rule) => {
	const parts = [];
	if (rule.kind === "max_concurrent" && rule.limit_count)
		parts.push(`Limit ${rule.limit_count}`);
	if (rule.reboots_only) parts.push("Reboots only");
	if (rule.wait_minutes) parts.push(`Waits up to ${rule.wait_minutes} min`);
	return parts.length ? parts.join(", ") : "Defaults";
};

const RuleTargets = ({ rule, nameOf }) => {
	const members = (rule.targets || []).filter((t) => t.role !== "predecessor");
	const preds = (rule.targets || []).filter((t) => t.role === "predecessor");
	return (
		<div className="flex flex-col gap-1">
			<div className="flex flex-wrap gap-1">
				{members.map((t) => (
					<TargetChip
						key={`${t.type}:${t.id}`}
						type={t.type}
						name={nameOf(t.type, t.id)}
					/>
				))}
			</div>
			{preds.length > 0 && (
				<div className="flex flex-wrap items-center gap-1">
					<span className="text-xs text-secondary-500 dark:text-secondary-300">
						after
					</span>
					{preds.map((t) => (
						<TargetChip
							key={`p:${t.type}:${t.id}`}
							type={t.type}
							name={nameOf(t.type, t.id)}
							tone="predecessor"
						/>
					))}
				</div>
			)}
		</div>
	);
};

export const RuleModal = ({ isOpen, initial, onClose, allowedTargets }) => {
	const panelRef = useRef(null);
	const titleId = useId();
	const nameId = useId();
	const toast = useToast();
	const queryClient = useQueryClient();
	const { hostName, nameOf } = useTargetNames();
	const [form, setForm] = useState(() => ({
		name: initial?.name ?? "",
		kind: initial?.kind ?? "max_concurrent",
		limit_count: initial?.limit_count ?? 1,
		reboots_only: Boolean(initial?.reboots_only),
		wait_minutes: initial?.wait_minutes ?? undefined,
		enabled: initial?.enabled !== false,
		targets: (initial?.targets || []).map((t) => ({
			...t,
			role: t.role || "member",
		})),
	}));
	const once = useSingleFlight();
	const [errors, setErrors] = useState({});
	const [refusal, setRefusal] = useState(null);
	useDialogFocus(panelRef, { isOpen, onClose });

	const save = useMutation({
		mutationFn: (body) =>
			initial?.id
				? coordinationAPI.update(initial.id, body)
				: coordinationAPI.create(body),
		onSuccess: () => {
			toast.success(initial?.id ? "Rule saved" : "Rule created");
			onClose();
		},
		onError: (err) => {
			setErrors(fieldErrors(err));
			const cycle = cyclePath(err);
			setRefusal({
				text: refusalMessage(err, "Could not save the rule"),
				cycle,
			});
		},
		onSettled: () =>
			queryClient.invalidateQueries({ queryKey: policyKeys.coordination }),
	});

	if (!isOpen) return null;

	const set = (key, value) => setForm((f) => ({ ...f, [key]: value }));
	const members = form.targets.filter((t) => t.role === "member");
	const preds = form.targets.filter((t) => t.role === "predecessor");
	const addTarget = (role) => (t) =>
		setForm((f) => ({
			...f,
			targets: [
				...f.targets.filter((x) => !(x.type === t.type && x.id === t.id)),
				{ type: t.type, id: t.id, role },
			],
		}));
	const removeTarget = (t) =>
		setForm((f) => ({
			...f,
			targets: f.targets.filter(
				(x) => !(x.type === t.type && x.id === t.id && x.role === t.role),
			),
		}));
	const submit = (e) => {
		e.preventDefault();
		setErrors({});
		setRefusal(null);
		const body = ruleBody(form);
		if (form.kind !== "after") {
			body.targets = body.targets.filter((t) => t.role === "member");
		}
		once(save, body);
	};
	const targetError = Object.entries(errors)
		.filter(([k]) => k.startsWith("targets"))
		.map(([, v]) => v)
		.join("; ");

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
					onSubmit={submit}
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-2xl w-full relative z-10 max-h-[85vh] flex flex-col"
				>
					<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex items-center justify-between flex-shrink-0">
						<h3
							id={titleId}
							className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2"
						>
							<GitMerge className="h-5 w-5 text-primary-600" />
							{initial?.id ? "Edit coordination rule" : "New coordination rule"}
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
					<div className="px-6 py-4 flex-1 overflow-y-auto space-y-4">
						{refusal && (
							<div className="p-3 bg-danger-50 dark:bg-danger-900 border border-danger-200 dark:border-danger-700 rounded-md">
								<p className="text-sm text-danger-700 dark:text-danger-300">
									{refusal.text}
								</p>
								{refusal.cycle.length > 0 && (
									<p className="mt-1 text-xs text-danger-700 dark:text-danger-300">
										Loop:{" "}
										{refusal.cycle
											.map((step, i) => (i % 2 === 1 ? hostName(step) : step))
											.join(" waits on ")}
									</p>
								)}
							</div>
						)}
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
								onChange={(e) => set("name", e.target.value)}
								className={controlClass(errors.name)}
							/>
							<FieldError error={errors.name} />
						</div>
						<div className="grid grid-cols-1 md:grid-cols-2 gap-4">
							<SegmentedField
								wide
								label="Kind"
								value={form.kind}
								options={Object.entries(KIND_LABELS).map(([value, label]) => ({
									value,
									label,
								}))}
								onChange={(v) => set("kind", v)}
								error={errors.kind}
							/>
							{form.kind === "max_concurrent" && (
								<NumberField
									label="Limit"
									min={1}
									max={1000}
									suffix="hosts at once"
									value={form.limit_count}
									onChange={(v) => set("limit_count", v)}
									error={errors.limit_count}
								/>
							)}
							<NumberField
								label="Longest wait"
								min={1}
								max={10080}
								suffix="minutes"
								placeholder="Default"
								value={form.wait_minutes}
								onChange={(v) => set("wait_minutes", v)}
								error={errors.wait_minutes}
								help="How long a held job waits before it fails. Default: the end of its window, or 2 hours."
							/>
						</div>
						<Toggle
							checked={form.reboots_only}
							onChange={(v) => set("reboots_only", v)}
							label="Reboots only"
							description="Only reboots count and only reboots are held; patch runs are not."
						/>
						<Toggle
							checked={form.enabled}
							onChange={(v) => set("enabled", v)}
							label="Enabled"
						/>
						<div>
							<h4 className="text-sm font-medium text-secondary-700 dark:text-white mb-2">
								{form.kind === "after" ? "Hosts that wait" : "Members"}
							</h4>
							<div className="flex flex-wrap gap-1 mb-2">
								{members.length === 0 && (
									<span className="text-sm text-secondary-500 dark:text-secondary-300">
										None yet
									</span>
								)}
								{members.map((t) => (
									<TargetChip
										key={`${t.type}:${t.id}`}
										type={t.type}
										name={nameOf(t.type, t.id)}
										onRemove={() => removeTarget(t)}
									/>
								))}
							</div>
							{allowedTargets ? (
								<FixedTargetPicker
									options={allowedTargets}
									picked={members}
									onPick={addTarget("member")}
									label="This policy's groups and hosts"
								/>
							) : (
								<TargetPicker picked={members} onPick={addTarget("member")} />
							)}
						</div>
						{form.kind === "after" && (
							<div>
								<h4 className="text-sm font-medium text-secondary-700 dark:text-white mb-2">
									Wait for (predecessors)
								</h4>
								<div className="flex flex-wrap gap-1 mb-2">
									{preds.length === 0 && (
										<span className="text-sm text-secondary-500 dark:text-secondary-300">
											None yet
										</span>
									)}
									{preds.map((t) => (
										<TargetChip
											key={`p:${t.type}:${t.id}`}
											type={t.type}
											name={nameOf(t.type, t.id)}
											tone="predecessor"
											onRemove={() => removeTarget(t)}
										/>
									))}
								</div>
								{allowedTargets ? (
									<FixedTargetPicker
										options={allowedTargets}
										picked={preds}
										onPick={addTarget("predecessor")}
										label="This policy's groups and hosts"
									/>
								) : (
									<TargetPicker
										picked={preds}
										onPick={addTarget("predecessor")}
									/>
								)}
							</div>
						)}
						<FieldError error={targetError} />
						{allowedTargets && (
							<p className="text-xs text-secondary-500 dark:text-secondary-300">
								A rule made from a policy names only that policy's groups and
								hosts, so it always shows on the policy. To name other groups or
								hosts, use{" "}
								<Link
									to="/policies?tab=coordination"
									className="text-primary-600 hover:underline dark:text-primary-400"
								>
									Host Policies, Coordination
								</Link>
								.
							</p>
						)}
					</div>
					<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex flex-col-reverse sm:flex-row sm:justify-end gap-3 flex-shrink-0">
						<button
							type="button"
							onClick={onClose}
							className="btn-outline min-h-[44px] md:min-h-0"
						>
							Cancel
						</button>
						<button
							type="submit"
							disabled={save.isPending}
							className="btn-primary gap-2 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
						>
							{save.isPending && <RefreshCw className="h-4 w-4 animate-spin" />}
							{save.isPending ? "Saving" : "Save rule"}
						</button>
					</div>
				</form>
			</div>
		</ModalPortal>
	);
};

const matchesAny = (rule, targets) =>
	(rule.targets || []).some((t) =>
		targets.some((x) => x.type === t.type && x.id === t.id),
	);

const CoordinationRules = ({
	filterTargets,
	shortcut,
	embedded = false,
	inHeader = false,
}) => {
	const surface = embedded
		? "rounded-lg border border-secondary-200 dark:border-secondary-600"
		: "card";
	const allowedTargets = filterTargets ?? null;
	const {
		data: allRules,
		isLoading,
		error,
		refetch,
	} = useQuery(coordinationRulesQuery);
	const { canManagePolicies, canManagePatching } = useAuth();
	const canWrite = canManagePolicies() && canManagePatching();
	const { nameOf } = useTargetNames();
	const toast = useToast();
	const confirm = useConfirm();
	const queryClient = useQueryClient();
	const [editing, setEditing] = useState(null);

	const rules = filterTargets
		? (allRules || []).filter((r) => matchesAny(r, filterTargets))
		: allRules || [];

	const toggle = useMutation({
		mutationFn: (rule) => coordinationAPI.update(rule.id, ruleBody(rule)),
		onMutate: async (rule) => {
			await queryClient.cancelQueries({ queryKey: policyKeys.coordination });
			const previous = queryClient.getQueryData(policyKeys.coordination);
			queryClient.setQueryData(policyKeys.coordination, (old) =>
				(old || []).map((r) =>
					r.id === rule.id ? { ...r, enabled: rule.enabled } : r,
				),
			);
			return { previous };
		},
		onError: (err, _rule, ctx) => {
			if (ctx?.previous)
				queryClient.setQueryData(policyKeys.coordination, ctx.previous);
			toast.error(refusalMessage(err, "Could not change the rule"));
		},
		onSettled: () =>
			queryClient.invalidateQueries({ queryKey: policyKeys.coordination }),
	});

	const remove = useMutation({
		mutationFn: (rule) => coordinationAPI.delete(rule.id),
		onSuccess: () => toast.success("Rule deleted"),
		onError: (err) =>
			toast.error(refusalMessage(err, "Could not delete the rule")),
		onSettled: () =>
			queryClient.invalidateQueries({ queryKey: policyKeys.coordination }),
	});

	const askDelete = async (rule) => {
		const ok = await confirm({
			title: "Delete coordination rule",
			message: `Delete "${rule.name}"? Jobs it holds back are released.`,
			confirmLabel: "Delete rule",
		});
		if (ok) remove.mutate(rule);
	};

	const openNew = () =>
		setEditing(shortcut ? { ...shortcut, isNew: true } : { isNew: true });

	if (isLoading) {
		return (
			<div className="flex items-center justify-center h-40">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	}
	if (error && !allRules) {
		return (
			<div className="bg-danger-50 dark:bg-danger-900 border border-danger-200 dark:border-danger-700 rounded-md p-4 flex gap-3">
				<AlertTriangle className="h-5 w-5 text-danger-400 flex-shrink-0" />
				<div>
					<h3 className="text-sm font-medium text-danger-800 dark:text-danger-200">
						Could not load coordination rules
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

	const actionButtons = (rule) =>
		canWrite && (
			<div className="flex items-center gap-1">
				<button
					type="button"
					onClick={() => setEditing(rule)}
					aria-label={`Edit ${rule.name}`}
					className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-500 hover:text-secondary-700 dark:text-secondary-300 dark:hover:text-white min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center"
				>
					<Edit className="h-4 w-4" />
				</button>
				<button
					type="button"
					onClick={() => askDelete(rule)}
					aria-label={`Delete ${rule.name}`}
					className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-danger-400 hover:text-danger-600 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center"
				>
					<Trash2 className="h-4 w-4" />
				</button>
			</div>
		);

	const mayAdd = canWrite && (!allowedTargets || allowedTargets.length > 0);

	return (
		<div className="flex flex-col gap-4">
			{mayAdd && inHeader && (
				<PageHeader
					actions={
						<HeaderActionButton
							icon={Plus}
							label="New rule"
							onClick={openNew}
							primary
						/>
					}
				/>
			)}
			<div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-3">
				<p className="text-sm text-secondary-600 dark:text-secondary-300">
					{filterTargets
						? "Rules that name this policy's groups or hosts. Every rule a host is in applies, whichever policy started the work."
						: "Rules limit how many hosts are disrupted at once, whichever policy, ring or person started the work."}
				</p>
				{mayAdd && !inHeader && (
					<button
						type="button"
						onClick={openNew}
						className={`${embedded ? "btn-outline" : "btn-primary"} gap-2 min-h-[44px] md:min-h-0 flex-shrink-0 self-start sm:self-auto`}
					>
						<Plus className="h-4 w-4" />
						{shortcut ? "Make a rule for this policy's hosts" : "New rule"}
					</button>
				)}
			</div>

			{rules.length === 0 ? (
				<div className={`${surface} text-center py-8 px-4`}>
					<GitMerge className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
					<p className="text-secondary-500 dark:text-white">
						{allowedTargets
							? "No coordination rules name this policy's groups or hosts"
							: "No coordination rules yet"}
					</p>
					<p className="text-sm text-secondary-400 dark:text-white mt-2">
						{allowedTargets && allowedTargets.length === 0
							? "Assign groups or hosts to this policy first, then make a rule for them here."
							: "Without a rule, each policy's own batch limit is the only limit."}
					</p>
				</div>
			) : (
				<>
					<TableShell className={`hidden md:block ${embedded ? "" : "card"}`}>
						<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
							<thead className="bg-secondary-50 dark:bg-secondary-700">
								<tr>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
										Name
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
										Kind
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
										Targets
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
										Options
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
										Loop check
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
										Enabled
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
										<span className="sr-only">Actions</span>
									</th>
								</tr>
							</thead>
							<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
								{rules.map((rule) => (
									<tr
										key={rule.id}
										className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors"
									>
										<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm font-medium text-secondary-900 dark:text-white">
											{rule.name}
										</td>
										<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm text-secondary-900 dark:text-white">
											{KIND_LABELS[rule.kind] ?? rule.kind}
										</td>
										<td className="px-3 sm:px-4 py-2 text-sm">
											<RuleTargets rule={rule} nameOf={nameOf} />
										</td>
										<td className="px-3 sm:px-4 py-2 text-sm text-secondary-700 dark:text-secondary-200 xl:whitespace-nowrap">
											{ruleOptions(rule)}
										</td>
										<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm">
											{rule.kind === "after" ? (
												<CycleBadge value={rule.cycle_warning} />
											) : (
												<span className="text-secondary-400">Not needed</span>
											)}
										</td>
										<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm">
											<Toggle
												size="sm"
												checked={rule.enabled}
												disabled={!canWrite}
												ariaLabel={`Enable ${rule.name}`}
												onChange={(v) => toggle.mutate({ ...rule, enabled: v })}
											/>
										</td>
										<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm">
											{actionButtons(rule)}
										</td>
									</tr>
								))}
							</tbody>
						</table>
					</TableShell>
					<div className="md:hidden flex flex-col gap-3" data-glass-table>
						{rules.map((rule) => (
							<div key={rule.id} className={`${surface} p-4 space-y-3`}>
								<div className="flex items-start justify-between gap-2">
									<div className="min-w-0">
										<p className="text-base font-semibold text-secondary-900 dark:text-white truncate">
											{rule.name}
										</p>
										<p className="text-sm text-secondary-500 dark:text-secondary-300">
											{KIND_LABELS[rule.kind] ?? rule.kind}
										</p>
									</div>
									<Toggle
										size="sm"
										checked={rule.enabled}
										disabled={!canWrite}
										ariaLabel={`Enable ${rule.name}`}
										onChange={(v) => toggle.mutate({ ...rule, enabled: v })}
									/>
								</div>
								<RuleTargets rule={rule} nameOf={nameOf} />
								<div className="flex flex-wrap items-center gap-2 text-sm text-secondary-700 dark:text-secondary-200">
									<span>{ruleOptions(rule)}</span>
									{rule.kind === "after" && (
										<CycleBadge value={rule.cycle_warning} />
									)}
								</div>
								{canWrite && (
									<div className="pt-2 border-t border-secondary-200 dark:border-secondary-600 flex justify-end">
										{actionButtons(rule)}
									</div>
								)}
							</div>
						))}
					</div>
				</>
			)}

			{allowedTargets && (
				<p className="text-sm text-secondary-600 dark:text-secondary-300">
					A rule can also cover these hosts through another group or host. See
					every rule in{" "}
					<Link
						to="/policies?tab=coordination"
						className="text-primary-600 hover:underline dark:text-primary-400"
					>
						Host Policies, Coordination
					</Link>
					.
				</p>
			)}

			{editing && (
				<RuleModal
					isOpen
					initial={editing.isNew ? { ...editing, id: undefined } : editing}
					allowedTargets={allowedTargets ?? undefined}
					onClose={() => setEditing(null)}
				/>
			)}
		</div>
	);
};

export default CoordinationRules;

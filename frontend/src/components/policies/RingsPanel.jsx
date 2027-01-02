import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	ArrowDown,
	ArrowUp,
	Ban,
	Clock,
	Eye,
	FastForward,
	Layers,
	Play,
	Plus,
	RefreshCw,
	SkipForward,
	Trash2,
	X,
} from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useConfirm } from "../../contexts/ConfirmContext";
import { useToast } from "../../contexts/ToastContext";
import { formatDate } from "../../utils/api";
import { failedToLoad } from "../../utils/loadErrors";
import {
	fieldErrors,
	policiesAPI,
	policyKeys,
	refusalMessage,
	rolloutsAPI,
} from "../../utils/policiesApi";
import { moveItem } from "../../utils/policySettings";
import LoadError from "../LoadError";
import ModalPortal from "../ui/ModalPortal";
import TableShell from "../ui/TableShell";
import { useDialogFocus } from "../ui/useDialogFocus";
import { FieldError, NumberField, SECTION_SCROLL_CLASS } from "./PolicyFields";
import { TargetChip, TargetPicker, useTargetNames } from "./targets";
import { useSingleFlight } from "./useSingleFlight";
import { useUnsavedChangesGuard } from "./useUnsavedChangesGuard";

export const ROLLOUT_STATUS = {
	running: { label: "Running", badge: "badge-primary" },
	soaking: { label: "Soaking", badge: "badge-warning" },
	halted: { label: "Halted", badge: "badge-danger" },
	completed: { label: "Completed", badge: "badge-success" },
	cancelled: { label: "Cancelled", badge: "badge-secondary" },
};

const HOST_STATUS = {
	pending: { label: "Pending", badge: "badge-secondary" },
	running: { label: "Running", badge: "badge-primary" },
	succeeded: { label: "Succeeded", badge: "badge-success" },
	failed: { label: "Failed", badge: "badge-danger" },
	skipped: { label: "Skipped", badge: "badge-secondary" },
};

export const ACTIVE_ROLLOUT = ["running", "soaking", "halted"];

const StatusBadge = ({ map, value }) => {
	const meta = map[value] ?? { label: value, badge: "badge-secondary" };
	return <span className={`${meta.badge} w-fit`}>{meta.label}</span>;
};

const fmt = (iso) => (iso ? formatDate(iso) : "");

const ringCount = (ro) => {
	if (Array.isArray(ro?.rings)) return ro.rings.length;
	const fromHosts = (ro?.hosts || []).reduce(
		(m, h) => Math.max(m, h.ring || 0),
		0,
	);
	return fromHosts || null;
};

const toDraft = (rings) =>
	(rings || []).map((r) => ({
		targets: (Array.isArray(r.targets) ? r.targets : []).map((t) => ({
			type: t.type,
			id: t.id,
		})),
		soak_minutes: r.soak_minutes ?? 0,
		wait_minutes: r.wait_minutes ?? undefined,
	}));

const RolloutModal = ({ rolloutId, onClose, canWrite }) => {
	const panelRef = useRef(null);
	const titleId = useId();
	const toast = useToast();
	const confirm = useConfirm();
	const queryClient = useQueryClient();
	const { hostName } = useTargetNames();
	useDialogFocus(panelRef, { isOpen: true, onClose });
	const rolloutQuery = useQuery({
		queryKey: policyKeys.rollout(rolloutId),
		queryFn: () => rolloutsAPI.get(rolloutId),
		refetchInterval: (q) =>
			ACTIVE_ROLLOUT.includes(q.state.data?.status) ? 15000 : false,
	});

	const { data: ro, isLoading } = rolloutQuery;

	const act = useMutation({
		mutationFn: ({ kind, hostId }) => {
			const ring = ro.current_ring;
			if (kind === "resume") return rolloutsAPI.resume(rolloutId, ring);
			if (kind === "override") return rolloutsAPI.override(rolloutId, ring);
			if (kind === "cancel") return rolloutsAPI.cancel(rolloutId, ring);
			return rolloutsAPI.skipHost(rolloutId, ring, hostId);
		},
		onSuccess: (data, { kind }) => {
			queryClient.setQueryData(policyKeys.rollout(rolloutId), data);
			toast.success(
				{
					resume: "Rollout resumed",
					override: "Next ring started",
					cancel: "Rollout cancelled",
					skip: "Host skipped",
				}[kind],
			);
		},
		onError: (err) => {
			toast.error(
				err?.response?.status === 409
					? `${refusalMessage(err)}. The rollout has moved on; check its current ring.`
					: refusalMessage(err, "The rollout action failed"),
			);
		},
		onSettled: () => {
			queryClient.invalidateQueries({
				queryKey: policyKeys.rollout(rolloutId),
			});
			if (ro?.policy_id)
				queryClient.invalidateQueries({
					queryKey: policyKeys.rollouts(ro.policy_id),
				});
		},
	});

	const ask = async (kind, hostId) => {
		const ring = ro.current_ring;
		const texts = {
			resume: {
				title: "Resume rollout",
				message: `Failed hosts in ring ${ring} get a new run, and the ring's wait starts again.`,
				confirmLabel: "Resume",
				variant: "primary",
				subtitle: null,
			},
			override: {
				title: "Start the next ring now",
				message: `Ring ${ring} has not passed. Start ring ${ring + 1} anyway? Its hosts install only versions that ring 1 verified. A host for which ring 1 verified none is skipped.`,
				confirmLabel: "Start next ring",
				variant: "primary",
				subtitle: null,
			},
			cancel: {
				title: "Cancel rollout",
				message:
					"Hosts not yet started are skipped. Runs already queued are left to finish, and the policy can start a new rollout.",
				confirmLabel: "Cancel rollout",
				cancelLabel: "Keep rollout",
			},
			skip: {
				title: "Skip host",
				message: `Skip ${hostName(hostId)} in ring ${ring}? The ring no longer waits for it.`,
				confirmLabel: "Skip host",
				variant: "primary",
				subtitle: null,
			},
		}[kind];
		if (await confirm(texts)) act.mutate({ kind, hostId });
	};

	const active = ACTIVE_ROLLOUT.includes(ro?.status);
	const total = ringCount(ro);
	const byRing = new Map();
	for (const h of ro?.hosts || []) {
		if (!byRing.has(h.ring)) byRing.set(h.ring, []);
		byRing.get(h.ring).push(h);
	}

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
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-2xl w-full relative z-10 max-h-[85vh] flex flex-col"
				>
					<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex items-center justify-between flex-shrink-0">
						<h3
							id={titleId}
							className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2"
						>
							<Layers className="h-5 w-5 text-primary-600" />
							Rollout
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
						{failedToLoad(rolloutQuery) ? (
							<LoadError query={rolloutQuery} what="the rollout" />
						) : isLoading || !ro ? (
							<div className="flex items-center justify-center h-32">
								<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
							</div>
						) : (
							<>
								<div className="flex flex-wrap items-center gap-2">
									<StatusBadge map={ROLLOUT_STATUS} value={ro.status} />
									<span className="text-sm text-secondary-700 dark:text-secondary-200">
										Ring {ro.current_ring}
										{total ? ` of ${total}` : ""}
									</span>
									<span className="text-sm text-secondary-500 dark:text-secondary-300">
										Started {fmt(ro.created_at)}
									</span>
								</div>
								{ro.halted_reason && (
									<div className="p-3 bg-danger-50 dark:bg-danger-900 border border-danger-200 dark:border-danger-700 rounded-md">
										<p className="text-sm text-danger-700 dark:text-danger-300">
											{ro.halted_reason}
										</p>
									</div>
								)}
								{ro.status === "soaking" && ro.soak_until && (
									<p className="text-sm text-secondary-600 dark:text-secondary-300">
										Soaking until {fmt(ro.soak_until)}.
									</p>
								)}
								{ro.package_set_counts && (
									<p className="text-sm text-secondary-600 dark:text-secondary-300">
										Verified by ring 1:{" "}
										{Object.entries(ro.package_set_counts)
											.map(([p, n]) => `${p} (${n})`)
											.join(", ")}
									</p>
								)}
								{canWrite && active && (
									<div className="flex flex-wrap gap-2">
										{ro.status === "halted" && (
											<button
												type="button"
												onClick={() => ask("resume")}
												disabled={act.isPending}
												className="btn-primary gap-2 min-h-[44px] md:min-h-0"
											>
												<Play className="h-4 w-4" />
												Resume
											</button>
										)}
										{(!total || ro.current_ring < total) && (
											<button
												type="button"
												onClick={() => ask("override")}
												disabled={act.isPending}
												className="btn-outline gap-2 min-h-[44px] md:min-h-0"
											>
												<FastForward className="h-4 w-4" />
												Start next ring now
											</button>
										)}
										<button
											type="button"
											onClick={() => ask("cancel")}
											disabled={act.isPending}
											className="btn-danger gap-2 min-h-[44px] md:min-h-0"
										>
											<Ban className="h-4 w-4" />
											Cancel rollout
										</button>
									</div>
								)}
								{[...byRing.entries()]
									.sort(([a], [b]) => a - b)
									.map(([ring, hosts]) => (
										<div key={ring}>
											<h4 className="text-sm font-medium text-secondary-700 dark:text-white mb-2">
												Ring {ring}
											</h4>
											<ul className="divide-y divide-secondary-200 dark:divide-secondary-600 rounded-md border border-secondary-200 dark:border-secondary-600">
												{hosts.map((h) => {
													const canSkip =
														canWrite &&
														active &&
														ring === ro.current_ring &&
														["pending", "running", "failed"].includes(h.status);
													return (
														<li
															key={h.host_id}
															className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2 px-3 py-2"
														>
															<div className="min-w-0">
																<Link
																	to={`/hosts/${h.host_id}`}
																	className="text-sm font-medium text-primary-600 hover:underline dark:text-primary-400"
																>
																	{hostName(h.host_id)}
																</Link>
																{h.detail && (
																	<p className="text-xs text-secondary-500 dark:text-secondary-300">
																		{h.detail}
																	</p>
																)}
																{h.waiting_reason && (
																	<p className="flex items-center gap-1 text-xs text-secondary-500 dark:text-secondary-300">
																		<Clock className="h-3 w-3 flex-shrink-0" />
																		<span>
																			{h.waiting_reason
																				.charAt(0)
																				.toUpperCase() +
																				h.waiting_reason.slice(1)}
																		</span>
																	</p>
																)}
															</div>
															<div className="flex items-center gap-2">
																<StatusBadge
																	map={HOST_STATUS}
																	value={h.status}
																/>
																{h.patch_run_id && (
																	<Link
																		to={`/patching/runs/${h.patch_run_id}`}
																		className="text-xs text-primary-600 hover:underline dark:text-primary-400"
																	>
																		Run
																	</Link>
																)}
																{canSkip && (
																	<button
																		type="button"
																		onClick={() => ask("skip", h.host_id)}
																		disabled={act.isPending}
																		className="btn-outline gap-1 px-2 py-1 text-xs min-h-[44px] md:min-h-0"
																	>
																		<SkipForward className="h-3 w-3" />
																		Skip
																	</button>
																)}
															</div>
														</li>
													);
												})}
											</ul>
										</div>
									))}
								{(ro.events || []).length > 0 && (
									<div>
										<h4 className="text-sm font-medium text-secondary-700 dark:text-white mb-2">
											Events
										</h4>
										<ul className="space-y-1">
											{ro.events.map((e) => (
												<li
													key={e.id}
													className="text-xs text-secondary-600 dark:text-secondary-300"
												>
													<span className="font-mono">{fmt(e.created_at)}</span>{" "}
													{String(e.event).replaceAll("_", " ")}
													{e.host_id ? `, ${hostName(e.host_id)}` : ""}
												</li>
											))}
										</ul>
									</div>
								)}
							</>
						)}
					</div>
					<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex justify-end flex-shrink-0">
						<button
							type="button"
							onClick={onClose}
							className="btn-outline min-h-[44px] md:min-h-0"
						>
							Close
						</button>
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

const RolloutsList = ({ policyId, canWrite, id }) => {
	const { canManagePatching } = useAuth();
	const canAct = canWrite && canManagePatching();
	const [open, setOpen] = useState(null);
	const rolloutsQuery = useQuery({
		queryKey: policyKeys.rollouts(policyId),
		queryFn: () => policiesAPI.listRollouts(policyId),
		refetchInterval: (q) =>
			(q.state.data || []).some((r) => ACTIVE_ROLLOUT.includes(r.status))
				? 30000
				: false,
	});
	const { data: rollouts, isLoading } = rolloutsQuery;
	return (
		<section
			id={id}
			className={`card p-4 sm:p-6 space-y-4 ${SECTION_SCROLL_CLASS}`}
		>
			<h2 className="text-lg font-medium text-secondary-900 dark:text-white">
				Rollouts
			</h2>
			{isLoading ? (
				<div className="flex items-center justify-center h-24">
					<RefreshCw className="h-6 w-6 animate-spin text-primary-600" />
				</div>
			) : failedToLoad(rolloutsQuery) ? (
				<LoadError query={rolloutsQuery} what="the rollouts" />
			) : (rollouts || []).length === 0 ? (
				<p className="text-sm text-secondary-500 dark:text-white">
					No rollouts yet. One starts when the schedule fires for a policy with
					rings.
				</p>
			) : (
				<>
					<TableShell className="hidden md:block" unbounded>
						<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
							<thead className="bg-secondary-50 dark:bg-secondary-700">
								<tr>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
										Started
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
										Status
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
										Ring
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
										Note
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
										<span className="sr-only">Actions</span>
									</th>
								</tr>
							</thead>
							<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
								{rollouts.map((ro) => {
									const total = ringCount(ro);
									return (
										<tr
											key={ro.id}
											className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors"
										>
											<td className="px-3 sm:px-4 py-2 text-sm text-secondary-900 dark:text-white xl:whitespace-nowrap">
												{fmt(ro.created_at)}
											</td>
											<td className="px-3 sm:px-4 py-2 text-sm">
												<StatusBadge map={ROLLOUT_STATUS} value={ro.status} />
											</td>
											<td className="px-3 sm:px-4 py-2 text-sm text-secondary-900 dark:text-white whitespace-nowrap">
												{ro.current_ring}
												{total ? ` of ${total}` : ""}
											</td>
											<td className="px-3 sm:px-4 py-2 text-sm text-secondary-600 dark:text-secondary-300">
												{ro.halted_reason ||
													(ro.status === "soaking" && ro.soak_until
														? `Soaking until ${fmt(ro.soak_until)}`
														: "")}
											</td>
											<td className="px-3 sm:px-4 py-2 text-sm text-right">
												<button
													type="button"
													onClick={() => setOpen(ro.id)}
													className="btn-outline gap-1 px-2 py-1 text-xs"
												>
													<Eye className="h-3 w-3" />
													View
												</button>
											</td>
										</tr>
									);
								})}
							</tbody>
						</table>
					</TableShell>
					<div className="md:hidden flex flex-col gap-3" data-glass-table>
						{rollouts.map((ro) => {
							const total = ringCount(ro);
							return (
								<button
									key={ro.id}
									type="button"
									onClick={() => setOpen(ro.id)}
									className="card p-4 text-left space-y-2 min-h-[44px]"
								>
									<div className="flex items-center justify-between gap-2">
										<StatusBadge map={ROLLOUT_STATUS} value={ro.status} />
										<span className="text-sm text-secondary-700 dark:text-secondary-200">
											Ring {ro.current_ring}
											{total ? ` of ${total}` : ""}
										</span>
									</div>
									<p className="text-sm text-secondary-500 dark:text-secondary-300">
										{fmt(ro.created_at)}
									</p>
									{ro.halted_reason && (
										<p className="text-sm text-danger-600 dark:text-danger-400">
											{ro.halted_reason}
										</p>
									)}
								</button>
							);
						})}
					</div>
				</>
			)}
			{open && (
				<RolloutModal
					rolloutId={open}
					canWrite={canAct}
					onClose={() => setOpen(null)}
				/>
			)}
		</section>
	);
};

const RingsPanel = ({ policy, canWrite: mayWrite, idPrefix = "" }) => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const { nameOf } = useTargetNames();
	const ringsQuery = useQuery({
		queryKey: policyKeys.rings(policy.id),
		queryFn: () => policiesAPI.getRings(policy.id),
	});
	const { data: rings, isLoading } = ringsQuery;
	const canWrite = mayWrite && rings !== undefined;
	const once = useSingleFlight();
	const [draft, setDraft] = useState(null);
	const [errors, setErrors] = useState({});
	const [adding, setAdding] = useState(null);
	const dirty =
		draft !== null && JSON.stringify(draft) !== JSON.stringify(toDraft(rings));
	useUnsavedChangesGuard(
		dirty && canWrite,
		"This policy's rings have changes that are not saved.",
	);

	useEffect(() => {
		if (!dirty) setAdding(null);
	}, [dirty]);

	const current = draft ?? toDraft(rings);
	const update = (fn) => setDraft(fn(current.map((r) => ({ ...r }))));

	const save = useMutation({
		mutationFn: (body) => policiesAPI.putRings(policy.id, body),
		onSuccess: (data) => {
			queryClient.setQueryData(policyKeys.rings(policy.id), data);
			setDraft(null);
			setErrors({});
			toast.success("Rings saved. They apply from the next rollout.");
		},
		onError: (err) => {
			setErrors(fieldErrors(err));
			toast.error(refusalMessage(err, "Could not save the rings"));
		},
		onSettled: () =>
			queryClient.invalidateQueries({ queryKey: policyKeys.rings(policy.id) }),
	});

	return (
		<div className="space-y-6">
			<section
				id={idPrefix ? `${idPrefix}rollout-rings` : undefined}
				className={`card p-4 sm:p-6 space-y-4 ${SECTION_SCROLL_CLASS}`}
			>
				<div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-3">
					<div>
						<h2 className="text-lg font-medium text-secondary-900 dark:text-white">
							Rollout rings
						</h2>
						<p className="mt-1 text-sm text-secondary-600 dark:text-secondary-300">
							Patch a few hosts first, then the rest. Later rings install only
							the versions ring 1 verified. A host in no ring is not patched by
							this policy.
						</p>
					</div>
					{canWrite && (
						<button
							type="button"
							onClick={() =>
								update((list) => [
									...list,
									{ targets: [], soak_minutes: 0, wait_minutes: undefined },
								])
							}
							className="btn-outline gap-2 min-h-[44px] md:min-h-0 flex-shrink-0"
						>
							<Plus className="h-4 w-4" />
							Add ring
						</button>
					)}
				</div>
				{isLoading ? (
					<div className="flex items-center justify-center h-24">
						<RefreshCw className="h-6 w-6 animate-spin text-primary-600" />
					</div>
				) : failedToLoad(ringsQuery) ? (
					<LoadError query={ringsQuery} what="the rings" />
				) : current.length === 0 ? (
					<p className="text-sm text-secondary-500 dark:text-white">
						No rings. The policy patches all its hosts at once.
					</p>
				) : (
					<ol className="space-y-4">
						{current.map((ring, i) => (
							<li
								// biome-ignore lint/suspicious/noArrayIndexKey: rings are positional
								key={i}
								className="rounded-lg border border-secondary-200 dark:border-secondary-600 p-4 space-y-3"
							>
								<div className="flex items-center justify-between gap-2">
									<h3 className="text-sm font-semibold text-secondary-900 dark:text-white">
										Ring {i + 1}
									</h3>
									{canWrite && (
										<div className="flex items-center gap-1">
											<button
												type="button"
												disabled={i === 0}
												onClick={() => update((l) => moveItem(l, i, i - 1))}
												aria-label={`Move ring ${i + 1} up`}
												className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-500 dark:text-secondary-300 disabled:opacity-40 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center"
											>
												<ArrowUp className="h-4 w-4" />
											</button>
											<button
												type="button"
												disabled={i === current.length - 1}
												onClick={() => update((l) => moveItem(l, i, i + 1))}
												aria-label={`Move ring ${i + 1} down`}
												className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-500 dark:text-secondary-300 disabled:opacity-40 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center"
											>
												<ArrowDown className="h-4 w-4" />
											</button>
											<button
												type="button"
												onClick={() =>
													update((l) => l.filter((_, j) => j !== i))
												}
												aria-label={`Remove ring ${i + 1}`}
												className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-danger-400 hover:text-danger-600 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center"
											>
												<Trash2 className="h-4 w-4" />
											</button>
										</div>
									)}
								</div>
								<div className="flex flex-wrap gap-1">
									{ring.targets.length === 0 && (
										<span className="text-sm text-secondary-500 dark:text-secondary-300">
											No groups or hosts yet
										</span>
									)}
									{ring.targets.map((t) => (
										<TargetChip
											key={`${t.type}:${t.id}`}
											type={t.type}
											name={nameOf(t.type, t.id)}
											onRemove={
												canWrite
													? () =>
															update((l) => {
																l[i] = {
																	...l[i],
																	targets: l[i].targets.filter(
																		(x) =>
																			!(x.type === t.type && x.id === t.id),
																	),
																};
																return l;
															})
													: undefined
											}
										/>
									))}
								</div>
								<FieldError error={errors[`rings[${i}].targets`]} />
								{canWrite &&
									(adding === i ? (
										<TargetPicker
											picked={ring.targets}
											onPick={(t) =>
												update((l) => {
													l[i] = {
														...l[i],
														targets: [
															...l[i].targets,
															{ type: t.type, id: t.id },
														],
													};
													return l;
												})
											}
										/>
									) : (
										<button
											type="button"
											onClick={() => setAdding(i)}
											className="btn-outline gap-1 px-3 py-1 text-sm min-h-[44px] md:min-h-0"
										>
											<Plus className="h-4 w-4" />
											Add groups or hosts
										</button>
									))}
								<div className="grid grid-cols-1 md:grid-cols-2 gap-4">
									<NumberField
										label="Soak after the ring passes"
										min={0}
										max={43200}
										suffix="minutes"
										disabled={!canWrite}
										value={ring.soak_minutes}
										error={errors[`rings[${i}].soak_minutes`]}
										onChange={(v) =>
											update((l) => {
												l[i] = { ...l[i], soak_minutes: v ?? 0 };
												return l;
											})
										}
									/>
									<NumberField
										label="Longest the ring may take"
										min={1}
										max={10080}
										suffix="minutes"
										inheritHint="Built-in: 120 minutes."
										disabled={!canWrite}
										value={ring.wait_minutes}
										error={errors[`rings[${i}].wait_minutes`]}
										onChange={(v) =>
											update((l) => {
												l[i] = { ...l[i], wait_minutes: v };
												return l;
											})
										}
									/>
								</div>
							</li>
						))}
					</ol>
				)}
				{canWrite && dirty && (
					<div className="flex flex-col-reverse sm:flex-row sm:justify-end gap-3 pt-2 border-t border-secondary-200 dark:border-secondary-600">
						<button
							type="button"
							onClick={() => {
								setDraft(null);
								setErrors({});
							}}
							className="btn-outline min-h-[44px] md:min-h-0"
						>
							Discard
						</button>
						<button
							type="button"
							disabled={save.isPending}
							onClick={() => once(save, current)}
							className="btn-primary gap-2 min-h-[44px] md:min-h-0 disabled:opacity-50"
						>
							{save.isPending && <RefreshCw className="h-4 w-4 animate-spin" />}
							Save rings
						</button>
					</div>
				)}
			</section>
			<RolloutsList
				policyId={policy.id}
				canWrite={mayWrite}
				id={idPrefix ? `${idPrefix}rollouts` : undefined}
			/>
		</div>
	);
};

export default RingsPanel;

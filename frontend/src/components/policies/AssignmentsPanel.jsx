import {
	keepPreviousData,
	useMutation,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import { Eye, RefreshCw, Trash2, Users, X } from "lucide-react";
import { useId, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { useConfirm } from "../../contexts/ConfirmContext";
import { useToast } from "../../contexts/ToastContext";
import { useReadinessChange } from "../../hooks/useReadinessNotice";
import { getGlobalTimezone } from "../../utils/api";
import { isHostsNotReady } from "../../utils/hypervisorApi";
import { notReadySentences } from "../../utils/hypervisorText";
import { failedToLoad } from "../../utils/loadErrors";
import {
	policiesAPI,
	policyKeys,
	refusalMessage,
	refusedHostIds,
} from "../../utils/policiesApi";
import {
	AUTOMATIC_TRIGGERS,
	resolvedSchedule,
	scheduleSummary,
	windowProblems,
} from "../../utils/policySettings";
import { invalidateHostScope } from "../../utils/queryScopes";
import LoadError from "../LoadError";
import ModalPortal from "../ui/ModalPortal";
import TableShell from "../ui/TableShell";
import { useDialogFocus } from "../ui/useDialogFocus";
import { useNotReadyGate } from "./NotReadyModal";
import Pager, { PAGE_SIZE } from "./Pager";
import { TargetChip, TargetPicker, useTargetNames } from "./targets";

export const refusalWithHosts = (err, hostName, fallback) => {
	const base = refusalMessage(err, fallback);
	const ids = refusedHostIds(err);
	if (ids.length === 0) return base;
	const label = (id) => {
		const name = hostName(id);
		return !name || name === "Unknown host" ? id : name;
	};
	const names = ids.slice(0, 5).map(label).join(", ");
	const more = ids.length > 5 ? ` and ${ids.length - 5} more` : "";
	return `${base} Hosts affected: ${names}${more}.`;
};

export const PreviewHostsModal = ({ isOpen, onClose, policy }) => {
	const panelRef = useRef(null);
	const titleId = useId();
	const [offset, setOffset] = useState(0);
	useDialogFocus(panelRef, { isOpen, onClose });
	const hostsQuery = useQuery({
		queryKey: policyKeys.hosts(policy?.id, offset),
		queryFn: () =>
			policiesAPI.governedHosts(policy.id, { limit: PAGE_SIZE, offset }),
		enabled: isOpen && Boolean(policy?.id),
		placeholderData: keepPreviousData,
	});
	const { data, isLoading, isFetching } = hostsQuery;
	if (!isOpen) return null;
	const hosts = data?.hosts ?? [];
	const total = data?.total ?? 0;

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
							<Users className="h-5 w-5 text-primary-600" />
							Affected hosts
							{isFetching && !isLoading && (
								<RefreshCw className="h-4 w-4 animate-spin text-secondary-400" />
							)}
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
					<div className="px-6 py-4 flex-1 overflow-y-auto space-y-3">
						<p className="text-sm text-secondary-600 dark:text-secondary-300">
							{policy?.is_default
								? "Hosts no other policy covers. The Default policy also fills in what other policies leave unset."
								: "Hosts whose policy this is, after precedence is worked out."}
						</p>
						{isLoading ? (
							<div className="flex items-center justify-center h-24">
								<RefreshCw className="h-6 w-6 animate-spin text-primary-600" />
							</div>
						) : failedToLoad(hostsQuery) ? (
							<LoadError query={hostsQuery} what="the hosts" />
						) : hosts.length === 0 ? (
							<p className="text-sm text-secondary-500 dark:text-white">
								No hosts follow this policy.
							</p>
						) : (
							<ul className="divide-y divide-secondary-200 dark:divide-secondary-600 rounded-md border border-secondary-200 dark:border-secondary-600">
								{hosts.map((h) => (
									<li
										key={h.id}
										className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-1 px-3 py-2"
									>
										<Link
											to={`/hosts/${h.id}`}
											className="text-sm font-medium text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 hover:underline"
										>
											{h.friendly_name || h.id}
										</Link>
										<span className="text-xs text-secondary-500 dark:text-secondary-300">
											{viaText(h)}
										</span>
									</li>
								))}
							</ul>
						)}
						<Pager
							offset={offset}
							total={total}
							onChange={setOffset}
							noun={total === 1 ? "host" : "hosts"}
						/>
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

const windowWarning = (own, inherited) => {
	const keys = Object.keys(windowProblems(own, inherited));
	if (keys.length === 0) return undefined;
	if (keys.length === 1 && keys[0] === "schedule.window_start")
		return "This policy's recurring window has no start time, so it opens at midnight.";
	return "This policy's recurring window is incomplete, so these hosts will not be patched on a schedule until it is finished.";
};

const hostsPhrase = (n) => `${n} ${n === 1 ? "host" : "hosts"}`;

export const automaticAssignConfirm = ({
	policy,
	inherited,
	target,
	hostCount,
	orgTimezone,
}) => {
	const own = policy?.settings?.schedule;
	const sc = resolvedSchedule(own, inherited);
	if (!AUTOMATIC_TRIGGERS.includes(sc.trigger)) return null;
	const when = scheduleSummary(
		{ schedule: sc },
		{
			fallbackZone: orgTimezone
				? `organisation time zone, ${orgTimezone}`
				: "organisation time zone",
		},
	);
	const what = sc.scope === "security" ? "security updates" : "all updates";
	const approval =
		sc.approval === "approve_first"
			? " Each run waits for approval before it starts."
			: "";
	let who;
	if (target.type === "host") who = `host ${target.name}`;
	else if (hostCount === undefined) who = `the hosts in group ${target.name}`;
	else if (hostCount === 0)
		who = `group ${target.name} (no hosts yet; hosts added later follow it too)`;
	else who = `the ${hostsPhrase(hostCount)} in group ${target.name}`;
	return {
		title: "Turn on automatic patching?",
		subtitle: "Applies as soon as you confirm",
		message: `"${policy.name}" will install ${what} on ${who} without anyone starting a run. Schedule: ${when}.${approval} A host that a policy higher in the list already covers keeps that policy.`,
		warning: windowWarning(own, inherited),
		confirmLabel: "Assign and patch automatically",
		variant: "primary",
	};
};

export const viaText = (row) => {
	if (row?.via === "group")
		return row.group_name ? `Group ${row.group_name}` : "Group assignment";
	if (row?.via === "host") return "Assigned to the host";
	if (row?.via === "default") return "Default policy";
	return row?.reason || "";
};

const AssignmentsPanel = ({
	policy,
	canWrite,
	inherited,
	actions,
	ready = true,
}) => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const confirm = useConfirm();
	const { hostName, nameOf, groups } = useTargetNames();
	const [preview, setPreview] = useState(false);
	const gate = useNotReadyGate();
	const withReadiness = useReadinessChange();
	const assignmentsQuery = useQuery({
		queryKey: policyKeys.assignments(policy.id),
		queryFn: () => policiesAPI.listAssignments(policy.id),
		enabled: !policy.is_default,
	});

	const { data: assignments, isLoading } = assignmentsQuery;

	const settled = () => {
		queryClient.invalidateQueries({
			queryKey: policyKeys.assignments(policy.id),
		});
		queryClient.invalidateQueries({ queryKey: policyKeys.list });
		queryClient.invalidateQueries({ queryKey: policyKeys.detail(policy.id) });
		queryClient.invalidateQueries({ queryKey: ["snapshot-readiness"] });
		invalidateHostScope(queryClient);
	};

	const add = useMutation({
		mutationFn: ({ target, extra }) =>
			policiesAPI.addAssignment(
				policy.id,
				target.type,
				target.id,
				...(extra ? [extra] : []),
			),
		onSuccess: (_d, { target }) => toast.success(`Assigned to ${target.name}`),
		onError: (err, { target, extra }) => {
			if (isHostsNotReady(err)) {
				if (!extra) openNotReady(err, target);
				return;
			}
			toast.error(
				refusalWithHosts(err, hostName, "Could not add the assignment"),
			);
		},
		onSettled: settled,
	});
	const openNotReady = (error, target) =>
		gate.open(error, {
			verb: "Assign",
			fallback: "Could not add the assignment",
			send: async (extra, counts) => {
				await add.mutateAsync({ target, extra });
				const text = notReadySentences(counts).join(" ");
				if (text) toast.warning(text);
			},
			recheck: (report) => ({
				host_ids: report.hosts.map((h) => h.host_id),
				actions: actions ?? [],
			}),
		});
	const remove = useMutation({
		mutationFn: (a) =>
			withReadiness(() => policiesAPI.removeAssignment(policy.id, a.id)),
		onSuccess: () => toast.success("Assignment removed"),
		onError: (err) =>
			toast.error(
				refusalWithHosts(err, hostName, "Could not remove the assignment"),
			),
		onSettled: settled,
	});

	const askAdd = async (t) => {
		const ask = automaticAssignConfirm({
			policy,
			inherited,
			target: t,
			hostCount:
				t.type === "group"
					? groups.find((g) => g.id === t.id)?._count?.hosts
					: 1,
			orgTimezone: getGlobalTimezone(),
		});
		if (ask && !(await confirm(ask))) return;
		add.mutate({ target: t });
	};

	const askRemove = async (a) => {
		const name = a.target_name || nameOf(a.target_type, a.target_id);
		const ok = await confirm({
			title: "Remove assignment",
			message: `Stop applying "${policy.name}" to ${a.target_type === "group" ? "group" : "host"} ${name}?`,
			subtitle: "Its hosts fall back to the next policy that covers them",
			confirmLabel: "Remove",
		});
		if (ok) remove.mutate(a);
	};

	const previewButton = (
		<button
			type="button"
			onClick={() => setPreview(true)}
			className="btn-outline gap-2 min-h-[44px] md:min-h-0"
		>
			<Eye className="h-4 w-4" />
			Preview affected hosts
		</button>
	);

	if (policy.is_default) {
		return (
			<section className="card p-4 sm:p-6 space-y-4">
				<h2 className="text-lg font-medium text-secondary-900 dark:text-white">
					Assignments
				</h2>
				<p className="text-sm text-secondary-600 dark:text-secondary-300">
					The Default policy is never assigned. It applies to every host no
					other policy covers, and fills in what the winning policy leaves
					unset.
				</p>
				{previewButton}
				<PreviewHostsModal
					isOpen={preview}
					onClose={() => setPreview(false)}
					policy={policy}
				/>
			</section>
		);
	}

	const picked = (assignments || []).map((a) => ({
		type: a.target_type,
		id: a.target_id,
	}));

	return (
		<section className="card p-4 sm:p-6 space-y-4">
			<div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-3">
				<div>
					<h2 className="text-lg font-medium text-secondary-900 dark:text-white">
						Assignments
					</h2>
					<p className="mt-1 text-sm text-secondary-600 dark:text-secondary-300">
						Groups and hosts this policy applies to. Changes here apply straight
						away; they are not part of Save.
					</p>
				</div>
				{previewButton}
			</div>
			{isLoading ? (
				<div className="flex items-center justify-center h-24">
					<RefreshCw className="h-6 w-6 animate-spin text-primary-600" />
				</div>
			) : failedToLoad(assignmentsQuery) ? (
				<LoadError query={assignmentsQuery} what="the assignments" />
			) : (assignments || []).length === 0 ? (
				<p className="text-sm text-secondary-500 dark:text-white">
					Not assigned yet. Until it is, this policy applies to no hosts.
				</p>
			) : (
				<>
					<TableShell className="hidden md:block" unbounded>
						<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
							<thead className="bg-secondary-50 dark:bg-secondary-700">
								<tr>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
										Target
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
										Type
									</th>
									<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white">
										<span className="sr-only">Actions</span>
									</th>
								</tr>
							</thead>
							<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
								{assignments.map((a) => (
									<tr
										key={a.id}
										className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors"
									>
										<td className="px-3 sm:px-4 py-2 text-sm text-secondary-900 dark:text-white">
											{a.target_type === "host" ? (
												<Link
													to={`/hosts/${a.target_id}`}
													className="text-primary-600 hover:underline dark:text-primary-400"
												>
													{a.target_name || hostName(a.target_id)}
												</Link>
											) : (
												a.target_name || nameOf("group", a.target_id)
											)}
										</td>
										<td className="px-3 sm:px-4 py-2 text-sm text-secondary-700 dark:text-secondary-200">
											{a.target_type === "group" ? "Group" : "Host"}
										</td>
										<td className="px-3 sm:px-4 py-2 text-sm text-right">
											{canWrite && (
												<button
													type="button"
													onClick={() => askRemove(a)}
													aria-label={`Remove ${a.target_name || "assignment"}`}
													className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-danger-400 hover:text-danger-600"
												>
													<Trash2 className="h-4 w-4" />
												</button>
											)}
										</td>
									</tr>
								))}
							</tbody>
						</table>
					</TableShell>
					<div className="md:hidden flex flex-wrap gap-2" data-glass-table>
						{assignments.map((a) => (
							<TargetChip
								key={a.id}
								type={a.target_type}
								name={a.target_name || nameOf(a.target_type, a.target_id)}
								onRemove={canWrite ? () => askRemove(a) : undefined}
							/>
						))}
					</div>
				</>
			)}
			{canWrite && (
				<div className="pt-2 border-t border-secondary-200 dark:border-secondary-600">
					<h3 className="text-sm font-medium text-secondary-700 dark:text-white mb-2">
						Assign to
					</h3>
					<TargetPicker
						picked={picked}
						disabled={add.isPending || !ready}
						onPick={askAdd}
					/>
				</div>
			)}
			<PreviewHostsModal
				isOpen={preview}
				onClose={() => setPreview(false)}
				policy={policy}
			/>
			{gate.modal}
		</section>
	);
};

export default AssignmentsPanel;

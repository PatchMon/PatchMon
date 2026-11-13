import {
	useMutation,
	useQueries,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import { Eye, RefreshCw, Trash2, Users, X } from "lucide-react";
import { useId, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { useConfirm } from "../../contexts/ConfirmContext";
import { useToast } from "../../contexts/ToastContext";
import {
	groupHostsAPI,
	policiesAPI,
	policyKeys,
	refusalMessage,
	refusedHostIds,
} from "../../utils/policiesApi";
import { invalidateHostScope } from "../../utils/queryScopes";
import ModalPortal from "../ui/ModalPortal";
import TableShell from "../ui/TableShell";
import { useDialogFocus } from "../ui/useDialogFocus";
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

export const PreviewHostsModal = ({ isOpen, onClose, policy, assignments }) => {
	const panelRef = useRef(null);
	const titleId = useId();
	const { hostName } = useTargetNames();
	useDialogFocus(panelRef, { isOpen, onClose });
	const groupTargets = (assignments || []).filter(
		(a) => a.target_type === "group",
	);
	const groupQueries = useQueries({
		queries: groupTargets.map((a) => ({
			queryKey: policyKeys.groupHosts(a.target_id),
			queryFn: () => groupHostsAPI.list(a.target_id),
			enabled: isOpen,
		})),
	});
	if (!isOpen) return null;

	const loading = groupQueries.some((q) => q.isLoading);
	const hosts = new Map();
	for (const a of assignments || []) {
		if (a.target_type === "host") {
			hosts.set(a.target_id, {
				id: a.target_id,
				name: a.target_name || hostName(a.target_id),
				via: ["Assigned directly"],
			});
		}
	}
	groupTargets.forEach((a, i) => {
		for (const h of groupQueries[i]?.data || []) {
			const entry = hosts.get(h.id) || {
				id: h.id,
				name: h.friendly_name || h.hostname || h.id,
				via: [],
			};
			entry.via.push(`Group ${a.target_name || ""}`.trim());
			hosts.set(h.id, entry);
		}
	});
	const list = [...hosts.values()].sort((a, b) => a.name.localeCompare(b.name));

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
						{policy?.is_default ? (
							<p className="text-sm text-secondary-700 dark:text-secondary-200">
								The Default policy covers every host that no other policy
								covers, and supplies any setting the winning policy leaves
								unset.
							</p>
						) : (
							<p className="text-sm text-secondary-600 dark:text-secondary-300">
								Hosts this policy is assigned to, directly or through a group. A
								host in several groups follows the policy with the lowest
								priority number, so a host listed here can follow a policy
								higher in the list instead.
							</p>
						)}
						{loading && (
							<div className="flex items-center justify-center h-24">
								<RefreshCw className="h-6 w-6 animate-spin text-primary-600" />
							</div>
						)}
						{!loading && !policy?.is_default && list.length === 0 && (
							<p className="text-sm text-secondary-500 dark:text-white">
								No hosts yet. Assign a group or a host first.
							</p>
						)}
						{!loading && list.length > 0 && (
							<ul className="divide-y divide-secondary-200 dark:divide-secondary-600 rounded-md border border-secondary-200 dark:border-secondary-600">
								{list.map((h) => (
									<li
										key={h.id}
										className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-1 px-3 py-2"
									>
										<Link
											to={`/hosts/${h.id}`}
											className="text-sm font-medium text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 hover:underline"
										>
											{h.name}
										</Link>
										<span className="text-xs text-secondary-500 dark:text-secondary-300">
											{h.via.join(", ")}
										</span>
									</li>
								))}
							</ul>
						)}
						{!loading && list.length > 0 && (
							<p className="text-xs text-secondary-500 dark:text-secondary-300">
								{list.length} {list.length === 1 ? "host" : "hosts"}
							</p>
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

const AssignmentsPanel = ({ policy, canWrite }) => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const confirm = useConfirm();
	const { hostName, nameOf } = useTargetNames();
	const [preview, setPreview] = useState(false);
	const { data: assignments, isLoading } = useQuery({
		queryKey: policyKeys.assignments(policy.id),
		queryFn: () => policiesAPI.listAssignments(policy.id),
		enabled: !policy.is_default,
	});

	const settled = () => {
		queryClient.invalidateQueries({
			queryKey: policyKeys.assignments(policy.id),
		});
		queryClient.invalidateQueries({ queryKey: policyKeys.list });
		invalidateHostScope(queryClient);
	};

	const add = useMutation({
		mutationFn: (t) => policiesAPI.addAssignment(policy.id, t.type, t.id),
		onSuccess: (_d, t) => toast.success(`Assigned to ${t.name}`),
		onError: (err) =>
			toast.error(
				refusalWithHosts(err, hostName, "Could not add the assignment"),
			),
		onSettled: settled,
	});
	const remove = useMutation({
		mutationFn: (a) => policiesAPI.removeAssignment(policy.id, a.id),
		onSuccess: () => toast.success("Assignment removed"),
		onError: (err) =>
			toast.error(
				refusalWithHosts(err, hostName, "Could not remove the assignment"),
			),
		onSettled: settled,
	});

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
					assignments={[]}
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
						Groups and hosts this policy applies to.
					</p>
				</div>
				{previewButton}
			</div>
			{isLoading ? (
				<div className="flex items-center justify-center h-24">
					<RefreshCw className="h-6 w-6 animate-spin text-primary-600" />
				</div>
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
						disabled={add.isPending}
						onPick={(t) => add.mutate(t)}
					/>
				</div>
			)}
			<PreviewHostsModal
				isOpen={preview}
				onClose={() => setPreview(false)}
				policy={policy}
				assignments={assignments}
			/>
		</section>
	);
};

export default AssignmentsPanel;

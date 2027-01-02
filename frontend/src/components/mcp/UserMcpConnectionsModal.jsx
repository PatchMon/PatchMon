import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Link2, RefreshCw, Unlink, X } from "lucide-react";
import { useId, useRef } from "react";
import { useConfirm } from "../../contexts/ConfirmContext";
import { useToast } from "../../contexts/ToastContext";
import { apiErrorMessage, mcpAPI, mcpKeys } from "../../utils/mcpApi";
import ModalPortal from "../ui/ModalPortal";
import { useDialogFocus } from "../ui/useDialogFocus";
import McpConnectionsTable from "./McpConnectionsTable";
import { useRevokeConnection } from "./useRevokeConnection";

const UserMcpConnectionsModal = ({ user, onClose }) => {
	const titleId = useId();
	const panelRef = useRef(null);
	const queryClient = useQueryClient();
	const confirm = useConfirm();
	const toast = useToast();
	const queryKey = mcpKeys.userConnections(user.id);

	useDialogFocus(panelRef, { isOpen: true, onClose });

	const { data, isLoading, isError, refetch } = useQuery({
		queryKey,
		queryFn: () =>
			mcpAPI.listUserConnections(user.id).then((res) => res.data ?? []),
	});

	const revoke = useRevokeConnection({
		queryKey,
		revoke: (id) => mcpAPI.revokeUserConnection(user.id, id),
		whose: `on behalf of ${user.username}`,
	});

	const revokeAll = useMutation({
		mutationFn: () => mcpAPI.revokeAllUserConnections(user.id),
		onMutate: async () => {
			await queryClient.cancelQueries({ queryKey });
			const previous = queryClient.getQueryData(queryKey);
			queryClient.setQueryData(queryKey, []);
			return { previous };
		},
		onError: (err, _vars, context) => {
			queryClient.setQueryData(queryKey, context?.previous);
			toast.error(apiErrorMessage(err, "Failed to revoke connections"));
		},
		onSuccess: (res) => {
			const n = res?.data?.revoked ?? 0;
			toast.success(
				`Revoked ${n} ${n === 1 ? "connection" : "connections"} for ${user.username}`,
			);
		},
		onSettled: () => queryClient.invalidateQueries({ queryKey }),
	});

	const handleRevokeAll = async () => {
		const ok = await confirm({
			title: "Revoke all connections",
			subtitle: null,
			message: `Every AI assistant connected to ${user.username}'s account will be signed out straight away.`,
			confirmLabel: "Revoke all",
		});
		if (ok) revokeAll.mutate();
	};

	return (
		<ModalPortal>
			<div className="fixed inset-0 bg-black/50 flex items-center justify-center p-4 z-[120]">
				<button
					type="button"
					onClick={onClose}
					className="fixed inset-0 cursor-default"
					aria-label="Close"
				/>
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-4xl w-full relative z-10 max-h-[85vh] flex flex-col"
				>
					<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex-shrink-0 flex items-center justify-between gap-3">
						<h3
							id={titleId}
							className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2 min-w-0"
						>
							<Link2 className="h-5 w-5 text-primary-600 flex-shrink-0" />
							<span className="truncate">
								AI assistant connections for {user.username}
							</span>
						</h3>
						<button
							type="button"
							onClick={onClose}
							className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 dark:hover:text-secondary-200 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center"
							aria-label="Close"
						>
							<X className="h-5 w-5" />
						</button>
					</div>

					<div className="px-6 py-4 overflow-y-auto flex-1">
						{isLoading ? (
							<div className="flex items-center justify-center py-8">
								<RefreshCw className="h-6 w-6 animate-spin text-primary-600" />
							</div>
						) : isError && !data ? (
							<div className="bg-danger-50 dark:bg-danger-900/30 border border-danger-200 dark:border-danger-700 rounded-md p-4 flex">
								<AlertTriangle className="h-5 w-5 text-danger-400 flex-shrink-0" />
								<div className="ml-3">
									<p className="text-sm font-medium text-danger-800 dark:text-danger-200">
										Unable to load connections
									</p>
									<button
										type="button"
										onClick={() => refetch()}
										className="mt-2 btn-danger text-xs min-h-[44px] md:min-h-0"
									>
										Try again
									</button>
								</div>
							</div>
						) : data?.length ? (
							<McpConnectionsTable
								connections={data}
								onRevoke={revoke}
								label={`Connections for ${user.username}`}
							/>
						) : (
							<div className="text-center py-8">
								<Link2 className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
								<p className="text-secondary-500 dark:text-white">
									{user.username} has no connected applications
								</p>
							</div>
						)}
					</div>

					<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex-shrink-0 flex flex-col-reverse sm:flex-row sm:justify-end gap-3">
						<button
							type="button"
							onClick={onClose}
							className="btn-outline min-h-[44px] md:min-h-0"
						>
							Close
						</button>
						{data?.length > 0 && (
							<button
								type="button"
								onClick={handleRevokeAll}
								disabled={revokeAll.isPending}
								className="btn-danger min-h-[44px] md:min-h-0 flex items-center justify-center gap-2 disabled:opacity-50 disabled:cursor-not-allowed"
							>
								<Unlink className="h-4 w-4" />
								Revoke all
							</button>
						)}
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

export default UserMcpConnectionsModal;

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, AppWindow, Plus, RefreshCw } from "lucide-react";
import { useConfirm } from "../../contexts/ConfirmContext";
import { useToast } from "../../contexts/ToastContext";
import { mcpClientsQuery } from "../../queries/pageQueries";
import { formatDate } from "../../utils/api";
import {
	apiErrorMessage,
	describeClientSource,
	mcpAPI,
	mcpKeys,
} from "../../utils/mcpApi";
import { hasSetupSteps } from "../../utils/mcpClientSetup";
import InfoTooltip from "../ui/InfoTooltip";
import Toggle from "../ui/Toggle";
import McpDataTable from "./McpDataTable";

const MUTED = "text-secondary-500 dark:text-secondary-400";

const useClientToggle = () => {
	const queryClient = useQueryClient();
	const confirm = useConfirm();
	const toast = useToast();
	const queryKey = mcpKeys.clients;

	const mutation = useMutation({
		mutationFn: ({ client, enabled }) =>
			mcpAPI.setClientEnabled(client.id, enabled),
		onMutate: async ({ client, enabled }) => {
			await queryClient.cancelQueries({ queryKey });
			const previous = queryClient.getQueryData(queryKey);
			queryClient.setQueryData(queryKey, (old) =>
				Array.isArray(old)
					? old.map((c) => (c.id === client.id ? { ...c, enabled } : c))
					: old,
			);
			return { previous };
		},
		onError: (err, _vars, context) => {
			queryClient.setQueryData(queryKey, context?.previous);
			toast.error(apiErrorMessage(err, "Failed to update the client"));
		},
		onSuccess: (_data, { client, enabled }) => {
			toast.success(
				enabled
					? `Enabled ${client.name}`
					: `Disabled ${client.name} and revoked its connections`,
			);
		},
		onSettled: () => {
			queryClient.invalidateQueries({ queryKey });
			queryClient.invalidateQueries({ queryKey: mcpKeys.activity });
		},
	});

	return async (client, enabled) => {
		if (!enabled) {
			const ok = await confirm({
				title: `Disable ${client.name}`,
				subtitle: null,
				message:
					"Users will not be able to connect this client until you enable it again.",
				warning:
					"Disabling revokes every existing connection to this client. Users will need to approve it again after you re-enable it.",
				confirmLabel: "Disable client",
			});
			if (!ok) return;
		}
		mutation.mutate({ client, enabled });
	};
};

const McpClients = ({ onRegister, onSetup }) => {
	const { data, isLoading, isError, refetch } = useQuery(mcpClientsQuery);
	const toggle = useClientToggle();

	if (isLoading) {
		return (
			<div className="flex items-center justify-center h-64">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	}

	if (isError && !data) {
		return (
			<div className="bg-danger-50 dark:bg-danger-900/30 border border-danger-200 dark:border-danger-700 rounded-md p-4 flex">
				<AlertTriangle className="h-5 w-5 text-danger-400 flex-shrink-0" />
				<div className="ml-3">
					<p className="text-sm font-medium text-danger-800 dark:text-danger-200">
						Unable to load clients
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
		);
	}

	if (!data?.length) {
		return (
			<div className="text-center py-12">
				<AppWindow className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
				<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-2">
					No clients yet
				</h3>
				<p className="text-secondary-600 dark:text-white mb-6">
					Clients appear here when an assistant connects or when you register
					one.
				</p>
				<button
					type="button"
					onClick={onRegister}
					className="btn-primary flex items-center gap-2 mx-auto min-h-[44px] md:min-h-0"
				>
					<Plus className="h-4 w-4" />
					Register client
				</button>
			</div>
		);
	}

	const columns = [
		{
			key: "name",
			label: "Client",
			render: (c) => (
				<div className="min-w-0">
					<div className="font-medium">{c.name}</div>
					<div
						className={`text-xs font-mono ${MUTED} [overflow-wrap:anywhere]`}
					>
						{c.id}
					</div>
				</div>
			),
		},
		{
			key: "redirect_uris",
			label: "Redirect URIs",
			wide: true,
			render: (c) =>
				c.redirect_uris?.length ? (
					<ul className="flex flex-col gap-0.5 font-mono text-xs">
						{c.redirect_uris.map((uri) => (
							<li key={uri}>{uri}</li>
						))}
					</ul>
				) : (
					<span className={MUTED}>None</span>
				),
		},
		{
			key: "source",
			label: "Source",
			nowrap: true,
			render: (c) => (
				<span className="badge-secondary">
					{describeClientSource(c.source)}
				</span>
			),
		},
		{
			key: "created_at",
			label: "Added",
			render: (c) =>
				c.created_at ? (
					formatDate(c.created_at)
				) : (
					<span className={MUTED}>-</span>
				),
		},
		{
			key: "setup",
			label: "Set-up",
			nowrap: true,
			render: (c) =>
				hasSetupSteps(c) ? (
					<button
						type="button"
						onClick={() => onSetup(c)}
						aria-label={`Set-up steps for ${c.name}`}
						className="btn-outline text-xs min-h-[44px] md:min-h-0"
					>
						Set-up steps
					</button>
				) : (
					<span className={MUTED}>-</span>
				),
		},
		{
			key: "enabled",
			label: "Enabled",
			nowrap: true,
			render: (c) =>
				c.source === "environment" ? (
					<div className="flex items-center gap-1.5">
						<Toggle
							checked={c.enabled}
							onChange={() => {}}
							disabled
							size="sm"
							ariaLabel={`${c.name} is managed in the server environment`}
						/>
						<InfoTooltip
							content="Set by MCP_CLIENTS in the server environment, so it cannot be changed here."
							label={`About ${c.name}`}
						/>
					</div>
				) : (
					<Toggle
						checked={c.enabled}
						onChange={(enabled) => toggle(c, enabled)}
						size="sm"
						ariaLabel={`Enable ${c.name}`}
					/>
				),
		},
	];

	return (
		<McpDataTable
			columns={columns}
			rows={data}
			rowKey={(c) => c.id}
			label="AI assistant clients"
		/>
	);
};

export default McpClients;

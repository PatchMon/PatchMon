import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Check, Copy } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useSettings } from "../../contexts/SettingsContext";
import { useToast } from "../../contexts/ToastContext";
import { useInWorkspace } from "../../ee/msp/workspaces/useInWorkspace";
import { mcpActivityQuery } from "../../queries/pageQueries";
import { formatDate } from "../../utils/api";
import { copyText } from "../../utils/clipboard";
import {
	apiErrorMessage,
	mcpAPI,
	mcpKeys,
	recentUnreachableClient,
} from "../../utils/mcpApi";
import Toggle from "../ui/Toggle";

const CopyField = ({ value, label }) => {
	const toast = useToast();
	const [copied, setCopied] = useState(false);
	const timer = useRef(null);

	useEffect(() => () => window.clearTimeout(timer.current), []);

	const handleCopy = async () => {
		if (await copyText(value)) {
			setCopied(true);
			window.clearTimeout(timer.current);
			timer.current = window.setTimeout(() => setCopied(false), 2000);
		} else {
			toast.error("Could not copy. Select the text and copy it manually.");
		}
	};

	return (
		<div className="flex flex-col sm:flex-row gap-2">
			<code className="flex-1 min-w-0 px-3 py-2 rounded-md bg-secondary-50 dark:bg-secondary-900 border border-secondary-200 dark:border-secondary-600 text-sm font-mono text-secondary-900 dark:text-white [overflow-wrap:anywhere]">
				{value}
			</code>
			<button
				type="button"
				onClick={handleCopy}
				aria-label={`Copy ${label}`}
				className="btn-outline flex items-center justify-center gap-2 min-h-[44px] sm:min-h-0 flex-shrink-0"
			>
				{copied ? (
					<Check className="h-4 w-4 text-success-600 dark:text-success-400" />
				) : (
					<Copy className="h-4 w-4" />
				)}
				{copied ? "Copied" : "Copy"}
			</button>
		</div>
	);
};

const StatusBadge = ({ status, settings }) => {
	if (!status.licensed)
		return <span className="badge-warning">Not licensed</span>;
	if (settings.enabled) return <span className="badge-success">On</span>;
	return <span className="badge-secondary">Off</span>;
};

const UnreachableNotice = () => {
	const { data } = useQuery({ ...mcpActivityQuery, staleTime: 0 });
	const { settings } = useSettings();
	const inWorkspace = useInWorkspace();
	const failure = recentUnreachableClient(data?.audit);
	if (!failure) return null;
	return (
		<div className="flex gap-3 p-4 rounded-lg border border-warning-200 dark:border-warning-700 bg-warning-50 dark:bg-warning-900/30">
			<AlertTriangle className="h-5 w-5 text-warning-600 dark:text-warning-400 flex-shrink-0 mt-0.5" />
			<div className="min-w-0 text-sm text-warning-800 dark:text-warning-200">
				<p className="font-medium">
					PatchMon could not check an application that tried to connect
				</p>
				<p className="mt-1 [overflow-wrap:anywhere]">
					On {formatDate(failure.at)} the server could not fetch{" "}
					{failure.client_id} ({failure.detail}). Register the application by
					hand in the Clients tab, or{" "}
					{inWorkspace
						? "ask your provider to let the server reach that address."
						: settings?.admin_mode
							? "contact support about access to that address."
							: "let the server reach that address over HTTPS."}
				</p>
			</div>
		</div>
	);
};

const McpOverview = ({ status, settings }) => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const { canManageLicense } = useAuth();

	const update = useMutation({
		mutationFn: (patch) => {
			const current = queryClient.getQueryData(mcpKeys.settings) ?? settings;
			return mcpAPI
				.updateSettings({
					enabled: current.enabled,
					patching_write_enabled: current.patching_write_enabled,
					...patch,
				})
				.then((res) => res.data);
		},
		onMutate: async (patch) => {
			await queryClient.cancelQueries({ queryKey: mcpKeys.settings });
			const previous = queryClient.getQueryData(mcpKeys.settings);
			queryClient.setQueryData(mcpKeys.settings, (old) => ({
				...old,
				...patch,
			}));
			return { previous };
		},
		onError: (err, _patch, context) => {
			queryClient.setQueryData(mcpKeys.settings, context?.previous);
			toast.error(apiErrorMessage(err, "Failed to save AI assistant settings"));
		},
		onSettled: () => {
			queryClient.invalidateQueries({ queryKey: mcpKeys.settings });
			queryClient.invalidateQueries({ queryKey: mcpKeys.status });
		},
	});

	const url = status.mcp_url;

	return (
		<div className="flex flex-col gap-6">
			{!status.licensed && (
				<div className="flex gap-3 p-4 rounded-lg border border-warning-200 dark:border-warning-700 bg-warning-50 dark:bg-warning-900/30">
					<AlertTriangle className="h-5 w-5 text-warning-600 dark:text-warning-400 flex-shrink-0 mt-0.5" />
					<div className="text-sm text-warning-800 dark:text-warning-200">
						<p className="font-medium">
							Your licence does not include AI assistant access
						</p>
						<p className="mt-1">
							You can change these settings, but AI assistants cannot connect
							until your licence includes this feature.
						</p>
						{canManageLicense?.() && (
							<Link
								to="/settings/licence"
								className="inline-block mt-2 font-medium underline hover:no-underline"
							>
								View licence
							</Link>
						)}
					</div>
				</div>
			)}

			{settings.enabled && <UnreachableNotice />}

			<section className="flex flex-col gap-4">
				<div className="flex items-center gap-3">
					<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
						Access
					</h3>
					<StatusBadge status={status} settings={settings} />
				</div>
				<Toggle
					checked={settings.enabled}
					onChange={(enabled) => update.mutate({ enabled })}
					label="Allow AI assistants"
					description="Lets users connect AI assistants to PatchMon through MCP. Turning this off stops every connection working; it does not delete them."
				/>
				<Toggle
					checked={settings.patching_write_enabled}
					onChange={(value) => update.mutate({ patching_write_enabled: value })}
					label="Allow patching from AI assistants"
					description="Lets connected assistants start patch runs for users who already have permission to patch. When off, assistants can only read."
				/>
			</section>

			{url && (
				<section className="flex flex-col gap-3">
					<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
						Connect an assistant
					</h3>
					<p className="text-sm text-secondary-500 dark:text-secondary-400">
						Paste this URL into Claude, Claude Code or another MCP client. Each
						user signs in to PatchMon and approves the assistant the first time
						it connects.
					</p>
					<CopyField value={url} label="MCP URL" />
					<p className="text-sm text-secondary-500 dark:text-secondary-400">
						For Claude Code, run:
					</p>
					<CopyField
						value={`claude mcp add --transport http patchmon ${url}`}
						label="Claude Code command"
					/>
				</section>
			)}
		</div>
	);
};

export default McpOverview;

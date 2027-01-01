import { useQuery } from "@tanstack/react-query";
import {
	AlertTriangle,
	AppWindow,
	History,
	Plus,
	RefreshCw,
	SlidersHorizontal,
	Unplug,
} from "lucide-react";
import { useState } from "react";
import { useSearchParams } from "react-router-dom";
import PageHeader, {
	HeaderIconButton,
	HeaderTabs,
} from "../../components/layout/PageHeader";
import ClientSetupModal from "../../components/mcp/ClientSetupModal";
import McpActivity from "../../components/mcp/McpActivity";
import McpClients from "../../components/mcp/McpClients";
import McpOverview from "../../components/mcp/McpOverview";
import RegisterClientModal from "../../components/mcp/RegisterClientModal";
import { useSettings } from "../../contexts/SettingsContext";
import { useInWorkspace } from "../../ee/msp/workspaces/useInWorkspace";
import { useTabParam } from "../../hooks/useTabParam";
import {
	mcpActivityQuery,
	mcpSettingsQuery,
	mcpStatusQuery,
} from "../../queries/pageQueries";
import { failedToLoad } from "../../utils/loadErrors";
import { guessApp } from "../../utils/mcpClientSetup";

const TABS = [
	{ id: "overview", label: "Overview", icon: SlidersHorizontal },
	{ id: "clients", label: "Clients", icon: AppWindow },
	{ id: "activity", label: "Activity", icon: History },
];

const tabFrom = (value) =>
	TABS.some((t) => t.id === value) ? value : "overview";

const NotConfigured = () => {
	const { settings } = useSettings();
	const inWorkspace = useInWorkspace();
	return (
		<div className="text-center py-12">
			<Unplug className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
			<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-2">
				AI assistant access is not set up on this server
			</h3>
			<p className="text-secondary-600 dark:text-white max-w-xl mx-auto">
				{inWorkspace
					? "Ask your provider to switch it on."
					: settings?.admin_mode
						? "Contact support to have it switched on."
						: "Set MCP_ENABLED and the related MCP_* environment variables on the server, then restart it."}
			</p>
		</div>
	);
};

const McpSettings = () => {
	const [searchParams] = useSearchParams();
	const [activeTab, setActiveTab] = useState(() =>
		tabFrom(searchParams.get("tab")),
	);
	const [registering, setRegistering] = useState(false);
	const [setup, setSetup] = useState(null);
	useTabParam(activeTab);

	const status = useQuery(mcpStatusQuery);
	const configured = status.data?.configured === true;
	const settings = useQuery({ ...mcpSettingsQuery, enabled: configured });
	const activity = useQuery({
		...mcpActivityQuery,
		enabled: configured && activeTab === "activity",
	});

	const header = configured ? (
		<PageHeader
			tabs={
				<HeaderTabs
					tabs={TABS}
					active={activeTab}
					onChange={setActiveTab}
					label="AI assistant sections"
				/>
			}
			actions={
				activeTab === "clients" ? (
					<button
						type="button"
						onClick={() => setRegistering(true)}
						aria-label="Register client"
						className="btn-primary flex items-center gap-2"
					>
						<Plus className="h-4 w-4" />
						<span className="hidden sm:inline">Register client</span>
					</button>
				) : activeTab === "activity" ? (
					<HeaderIconButton
						icon={RefreshCw}
						label="Refresh AI assistant activity"
						onClick={() => activity.refetch()}
						disabled={activity.isFetching}
						spinning={activity.isFetching}
					/>
				) : null
			}
		/>
	) : null;

	let body;
	if (status.isPending || (configured && settings.isPending)) {
		body = (
			<div className="flex items-center justify-center h-64">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	} else if (failedToLoad(status, settings)) {
		const retry = () =>
			failedToLoad(status) ? status.refetch() : settings.refetch();
		body = (
			<div className="bg-danger-50 dark:bg-danger-900/30 border border-danger-200 dark:border-danger-700 rounded-md p-4 flex">
				<AlertTriangle className="h-5 w-5 text-danger-400 flex-shrink-0" />
				<div className="ml-3">
					<p className="text-sm font-medium text-danger-800 dark:text-danger-200">
						Unable to load AI assistant settings
					</p>
					<button
						type="button"
						onClick={retry}
						className="mt-2 btn-danger text-xs min-h-[44px] md:min-h-0"
					>
						Try again
					</button>
				</div>
			</div>
		);
	} else if (!configured) {
		body = <NotConfigured />;
	} else if (activeTab === "clients") {
		body = (
			<McpClients
				onRegister={() => setRegistering(true)}
				onSetup={(client) => setSetup({ client, appId: guessApp(client) })}
			/>
		);
	} else if (activeTab === "activity") {
		body = <McpActivity />;
	} else {
		body = <McpOverview status={status.data} settings={settings.data} />;
	}

	return (
		<>
			{header}
			{body}
			{registering && (
				<RegisterClientModal
					onClose={() => setRegistering(false)}
					onRegistered={(client, appId) => {
						setRegistering(false);
						setSetup({ client, appId });
					}}
				/>
			)}
			{setup && (
				<ClientSetupModal
					client={setup.client}
					initialApp={setup.appId}
					mcpUrl={status.data.mcp_url}
					onClose={() => setSetup(null)}
				/>
			)}
		</>
	);
};

export default McpSettings;

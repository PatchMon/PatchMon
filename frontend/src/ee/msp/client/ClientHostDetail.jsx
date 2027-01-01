import { useQuery } from "@tanstack/react-query";
import { ArrowLeft, Clock, Package, RefreshCw, Shield } from "lucide-react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import ErrorPanel from "../../../components/ErrorPanel";
import CountUp from "../../../components/glass/CountUp";
import HostStatusPills from "../../../components/HostStatusPills";
import HostNextActivity from "../../../components/host/HostNextActivity";
import PageHeader, {
	HeaderIconButton,
	HeaderTabs,
} from "../../../components/layout/PageHeader";
import PageStats from "../../../components/layout/PageStats";
import StatPill from "../../../components/ui/StatPill";
import { useAuth } from "../../../contexts/AuthContext";
import { useSettings } from "../../../contexts/SettingsContext";
import { usePageRefresh } from "../../../hooks/usePageRefresh";
import { useTick } from "../../../hooks/useTick";
import { dashboardAPI, formatLiveUptime } from "../../../utils/api";
import { vulnKeys } from "../../vulnerabilities/vulnApi";
import { HostVulnerabilitiesTab, LoadingBlock } from "../vulnParts";
import ClientHostActions from "./ClientHostActions";
import ClientHostOverview from "./ClientHostOverview";
import ClientHostPackages from "./ClientHostPackages";
import ClientHostRuns from "./ClientHostRuns";
import ClientReadOnlyNotice from "./ClientReadOnlyNotice";
import { CLIENT_STATUS_TEXT } from "./clientHosts";

const CONNECTION_REFRESH_MS = 10 * 1000;

const ClientHostDetail = () => {
	const { hostId } = useParams();
	const [params, setParams] = useSearchParams();
	const { canViewPackages, hasModule } = useAuth();
	const { settings } = useSettings();
	const now = useTick(60000);

	const {
		data: host,
		isLoading,
		error,
		refetch,
	} = useQuery({
		queryKey: ["host", hostId, "client"],
		queryFn: () =>
			dashboardAPI.getHostDetail(hostId, { limit: 1 }).then((res) => res.data),
	});
	const apiId = host?.api_id;
	const { data: connection } = useQuery({
		queryKey: ["host", hostId, "connection", apiId],
		queryFn: () =>
			dashboardAPI.getWsStatusByApiId(apiId).then((res) => res.data?.data),
		enabled: Boolean(apiId),
		refetchInterval: CONNECTION_REFRESH_MS,
	});
	const { refresh, isRefreshing } = usePageRefresh([
		["host", hostId],
		["patching-runs", hostId],
		vulnKeys.host(hostId),
	]);

	const packagesOpen = canViewPackages();
	const tabs = [
		{ id: "host", label: "Overview" },
		packagesOpen && { id: "packages", label: "Packages" },
		{ id: "patching", label: "Patch history" },
		hasModule("pmvas") && { id: "vulnerabilities", label: "Vulnerabilities" },
	].filter(Boolean);
	const requested = params.get("tab");
	const activeTab = tabs.some((tab) => tab.id === requested)
		? requested
		: "host";
	const selectTab = (tab) => setParams({ tab }, { replace: true });

	const back = (
		<Link
			to="/hosts"
			aria-label="Back to hosts"
			className="inline-flex min-h-[44px] min-w-[44px] self-start items-center justify-center text-secondary-500 hover:text-secondary-700 dark:text-white dark:hover:text-secondary-200 md:min-h-0 md:min-w-0"
		>
			<ArrowLeft className="h-5 w-5" />
		</Link>
	);

	if (isLoading) return <LoadingBlock />;

	if (!host || [403, 404].includes(error?.response?.status)) {
		return (
			<div className="flex flex-col gap-4">
				{back}
				{error && error.response?.status !== 404 ? (
					<ErrorPanel
						title="Could not load this host"
						error={error}
						onRetry={refetch}
					/>
				) : (
					<div className="card p-8 text-center text-secondary-600 dark:text-secondary-300">
						This host could not be found.
					</div>
				)}
			</div>
		);
	}

	const name = host.friendly_name || host.hostname;
	const stats = host.stats ?? {};
	const uptime =
		formatLiveUptime(host.boot_time, now) || host.system_uptime || null;
	const interval = Number.parseInt(settings?.update_interval, 10);
	const packagesHref = (filter = "") =>
		packagesOpen ? `/packages?host=${hostId}${filter}` : undefined;

	return (
		<div className="flex flex-col gap-4 sm:gap-6">
			<PageHeader
				title={name}
				tabs={
					<HeaderTabs
						tabs={tabs}
						active={activeTab}
						onChange={selectTab}
						label="Host sections"
					/>
				}
				actions={
					<>
						<ClientHostActions
							host={host}
							connected={connection?.connected ?? host.ws_status?.connected}
						/>
						<HeaderIconButton
							icon={RefreshCw}
							label="Refresh host data"
							onClick={() => refresh()}
							disabled={isRefreshing}
							spinning={isRefreshing}
						/>
					</>
				}
			/>

			<PageStats count={3}>
				<StatPill
					icon={Package}
					iconClass="text-primary-600"
					label="Total installed"
					short="Installed"
					value={<CountUp value={stats.total_packages ?? 0} />}
					to={packagesHref()}
				/>
				<StatPill
					icon={Clock}
					iconClass="text-warning-600"
					label="Outdated packages"
					short="Outdated"
					value={<CountUp value={stats.outdated_packages ?? 0} />}
					to={packagesHref("&filter=outdated")}
				/>
				<StatPill
					icon={Shield}
					iconClass="text-danger-600"
					label="Security updates"
					short="Security"
					value={<CountUp value={stats.security_updates ?? 0} />}
					to={packagesHref("&filter=security")}
				/>
			</PageStats>

			<div className="flex flex-wrap items-center gap-x-3 gap-y-2">
				{back}
				<h1 className="text-lg font-semibold text-secondary-900 dark:text-white">
					{name}
				</h1>
				<HostStatusPills
					host={{
						...host,
						updatesCount: stats.outdated_packages || 0,
						securityUpdatesCount: stats.security_updates || 0,
						totalPackagesCount: stats.total_packages,
					}}
					wsStatus={connection ?? host.ws_status ?? null}
					updateIntervalMinutes={interval > 0 ? interval : undefined}
					statusText={CLIENT_STATUS_TEXT}
				/>
				<div className="basis-full min-w-0 empty:hidden">
					<HostNextActivity hostId={hostId} />
				</div>
			</div>

			<ClientReadOnlyNotice host={host} />

			{activeTab === "host" && (
				<ClientHostOverview host={host} uptime={uptime} />
			)}
			{activeTab === "packages" && (
				<ClientHostPackages packages={host.host_packages} />
			)}
			{activeTab === "patching" && <ClientHostRuns hostId={hostId} />}
			{activeTab === "vulnerabilities" && (
				<HostVulnerabilitiesTab hostId={hostId} hostName={host.hostname} />
			)}
		</div>
	);
};

export default ClientHostDetail;

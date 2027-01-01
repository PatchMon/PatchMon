import { lazy, Suspense } from "react";
import { Navigate, Outlet, Route, Routes, useLocation } from "react-router-dom";
import AccountSetupRequired from "./components/AccountSetupRequired";
import SettingsTabRedirect from "./components/compliance/SettingsTabRedirect";
import DashboardTabs from "./components/dashboard/DashboardTabs";
import OverviewRedirect from "./components/dashboard/OverviewRedirect";
import { DASHBOARD_PERMISSIONS } from "./components/dashboard/useDashboardTabs";
import ErrorBoundary from "./components/ErrorBoundary";
import FirstTimeWizard from "./components/FirstTimeWizard";
import Layout from "./components/Layout";
import LogoProvider from "./components/LogoProvider";
import PageTransition from "./components/PageTransition";
import ProtectedRoute from "./components/ProtectedRoute";
import SettingsLayout from "./components/SettingsLayout";
import SetupCheckError from "./components/SetupCheckError";
import { isAuthPhase } from "./constants/authPhases";
import { AuthProvider, useAuth } from "./contexts/AuthContext";
import { ColorThemeProvider } from "./contexts/ColorThemeContext";
import { ConfirmProvider } from "./contexts/ConfirmContext";
import { SettingsProvider, useSettings } from "./contexts/SettingsContext";
import { ThemeProvider } from "./contexts/ThemeContext";
import { ToastProvider } from "./contexts/ToastContext";
import { UpdateNotificationProvider } from "./contexts/UpdateNotificationContext";
import ClientAccessUnavailable from "./ee/msp/client/ClientAccessUnavailable";
import { FLEET_PAGE_PERMISSIONS } from "./ee/msp/fleet/fleetAccess";
import { useClientAccess } from "./ee/msp/useClientAccess";
import { useClientMode } from "./ee/msp/useClientMode";
import MainOnly from "./ee/msp/workspaces/MainOnly";
import MovedWorkspaces from "./ee/msp/workspaces/MovedWorkspaces";
import { useSessionHeartbeat } from "./hooks/useSessionHeartbeat";
import Automation from "./pages/Automation";
import Compliance from "./pages/Compliance";
import ConnectSso from "./pages/ConnectSso";
// Eager load main nav pages for instant navigation (no loading flash)
import Docker from "./pages/Docker";
import Hosts from "./pages/Hosts";
import Login from "./pages/Login";
import Packages from "./pages/Packages";
import Patching from "./pages/Patching";
import PortalSignIn from "./pages/PortalSignIn";
import Reporting from "./pages/Reporting";
import Repositories from "./pages/Repositories";
import SettingsUsers from "./pages/settings/SettingsUsers";
import {
	isPortalSignInPath,
	PORTAL_SIGNIN_PATH,
} from "./utils/portalAssertion";
import { pageLoaders } from "./utils/routePrefetch";
import {
	BILLING_PAGE_PERMISSIONS,
	licencePagePermissions,
	SUPPORT_PAGE_PERMISSIONS,
} from "./utils/serverPageAccess";

// Lazy load detail/settings pages (less frequently navigated)
const HostDetail = lazy(pageLoaders.HostDetail);
const PackageDetail = lazy(pageLoaders.PackageDetail);
const PatchingRunDetail = lazy(pageLoaders.PatchingRunDetail);
const Licences = lazy(pageLoaders.Licences);
const Profile = lazy(pageLoaders.Profile);
const RepositoryDetail = lazy(pageLoaders.RepositoryDetail);
const ComplianceHostDetail = lazy(pageLoaders.ComplianceHostDetail);
const ComplianceRuleDetail = lazy(pageLoaders.ComplianceRuleDetail);
const DockerContainerDetail = lazy(pageLoaders.DockerContainerDetail);
const DockerImageDetail = lazy(pageLoaders.DockerImageDetail);
const DockerHostDetail = lazy(pageLoaders.DockerHostDetail);
const DockerVolumeDetail = lazy(pageLoaders.DockerVolumeDetail);
const DockerNetworkDetail = lazy(pageLoaders.DockerNetworkDetail);
const SettingsHomeRedirect = lazy(pageLoaders.SettingsHomeRedirect);
const Integrations = lazy(pageLoaders.Integrations);
const SettingsAgentConfig = lazy(pageLoaders.SettingsAgentConfig);
const SettingsHostGroups = lazy(pageLoaders.SettingsHostGroups);
const SettingsServerConfig = lazy(pageLoaders.SettingsServerConfig);
const SettingsMetrics = lazy(pageLoaders.SettingsMetrics);
const EnvironmentSettings = lazy(pageLoaders.EnvironmentSettings);
const AiSettings = lazy(pageLoaders.AiSettings);
const McpSettings = lazy(pageLoaders.McpSettings);
const DiscordSettings = lazy(pageLoaders.DiscordSettings);
const OidcSettings = lazy(pageLoaders.OidcSettings);
const SettingsLicence = lazy(pageLoaders.SettingsLicence);
const SettingsBilling = lazy(pageLoaders.SettingsBilling);
const SettingsSupport = lazy(pageLoaders.SettingsSupport);
const Vulnerabilities = lazy(pageLoaders.Vulnerabilities);
const Policies = lazy(pageLoaders.Policies);
const PolicyEditor = lazy(pageLoaders.PolicyEditor);
const Calendar = lazy(pageLoaders.Calendar);
const SettingsCalendar = lazy(pageLoaders.SettingsCalendar);
const Fleet = lazy(pageLoaders.Fleet);
const MspWorkspaces = lazy(pageLoaders.MspWorkspaces);
const MspClientRoutes = lazy(pageLoaders.MspClientRoutes);

const SIGN_IN_PATH = /^\/login(\/|$)/;

const LicenceRoute = ({ children }) => {
	const { settings } = useSettings();
	return (
		<ProtectedRoute
			requireAnyPermissions={licencePagePermissions(settings?.admin_mode)}
		>
			{children}
		</ProtectedRoute>
	);
};

// Full-screen loading fallback (for initial app load / auth check)
const LoadingFallback = () => (
	<div className="min-h-screen bg-gradient-to-br from-primary-50 to-secondary-50 dark:from-secondary-900 dark:to-secondary-800 flex items-center justify-center">
		<div className="text-center">
			<div className="animate-spin rounded-full h-12 w-12 border-b-2 border-primary-600 mx-auto mb-4"></div>
			<p className="text-secondary-600 dark:text-white">Loading...</p>
		</div>
	</div>
);

// Minimal in-content loading fallback (keeps sidebar visible during page transitions)
const PageLoadingFallback = () => (
	<div className="page-fallback-delayed flex items-center justify-center py-24 min-h-[60vh]">
		<div className="animate-spin rounded-full h-8 w-8 border-b-2 border-primary-600" />
	</div>
);

export function AppRoutes() {
	const {
		needsFirstTimeSetup,
		setupCheckError,
		authPhase,
		isAuthenticated,
		firstTimeWizardActive,
	} = useAuth();
	const isAuth = isAuthenticated(); // Call the function to get boolean value
	const { pathname } = useLocation();
	// Pages draw their dates again once the organisation's time zone is known.
	useSettings();
	const clientMode = useClientMode();
	const clientAccess = useClientAccess();

	// Mounted above the route tree so every authenticated screen beats, including
	// the ones under SettingsLayout rather than Layout.
	useSessionHeartbeat(isAuth && !clientAccess.refused);

	if (clientAccess.refused) {
		return (
			<ClientAccessUnavailable
				waiting={clientAccess.waiting}
				onSignedOut={clientAccess.clear}
			/>
		);
	}

	// Show loading while checking setup or initialising
	if (
		isAuthPhase.initialising(authPhase) ||
		isAuthPhase.checkingSetup(authPhase)
	) {
		return (
			<div className="min-h-screen bg-gradient-to-br from-primary-50 to-secondary-50 dark:from-secondary-900 dark:to-secondary-800 flex items-center justify-center">
				<div className="text-center">
					<div className="animate-spin rounded-full h-12 w-12 border-b-2 border-primary-600 mx-auto mb-4"></div>
					<p className="text-secondary-600 dark:text-white">
						Checking system status...
					</p>
				</div>
			</div>
		);
	}

	if (isAuthPhase.accountSetupRequired(authPhase)) {
		return <AccountSetupRequired />;
	}

	// Backend/DB unreachable or rate limited - show error, not first-time setup
	if (setupCheckError) {
		return <SetupCheckError />;
	}

	// Show first-time setup when no admin users exist, or when wizard is in progress (e.g. MFA setup)
	// A hand-off from the client portal must reach its page even before setup is done.
	if (
		(needsFirstTimeSetup && !isAuth && !isPortalSignInPath(pathname)) ||
		firstTimeWizardActive
	) {
		return <FirstTimeWizard />;
	}

	if (clientMode && isAuth && !SIGN_IN_PATH.test(pathname)) {
		return (
			<Suspense fallback={<LoadingFallback />}>
				<MspClientRoutes />
			</Suspense>
		);
	}

	return (
		<Suspense fallback={<LoadingFallback />}>
			<Routes>
				<Route path="/login" element={<Login />} />
				<Route path="/login/connect-sso" element={<ConnectSso />} />
				<Route path={PORTAL_SIGNIN_PATH} element={<PortalSignIn />} />
				<Route
					element={
						<ProtectedRoute>
							<Layout>
								<PageTransition>
									<Suspense fallback={<PageLoadingFallback />}>
										<Outlet />
									</Suspense>
								</PageTransition>
							</Layout>
						</ProtectedRoute>
					}
				>
					<Route
						path="/"
						element={
							<ProtectedRoute requireAnyPermissions={DASHBOARD_PERMISSIONS}>
								<DashboardTabs />
							</ProtectedRoute>
						}
					/>
					<Route path="/licences" element={<Licences />} />
					<Route
						path="/fleet"
						element={
							<ProtectedRoute requireAnyPermissions={FLEET_PAGE_PERMISSIONS}>
								<MainOnly>
									<Fleet />
								</MainOnly>
							</ProtectedRoute>
						}
					/>
					<Route
						path="/fleet/workspaces/*"
						element={
							<ProtectedRoute requirePermission="can_view_users">
								<ProtectedRoute requirePermission="can_view_hosts">
									<MainOnly>
										<MspWorkspaces />
									</MainOnly>
								</ProtectedRoute>
							</ProtectedRoute>
						}
					/>
					<Route
						path="/calendar"
						element={
							<ProtectedRoute requirePermission="can_view_calendar">
								<Calendar />
							</ProtectedRoute>
						}
					/>
					<Route
						path="/hosts"
						element={
							<ProtectedRoute requirePermission="can_view_hosts">
								<Hosts />
							</ProtectedRoute>
						}
					/>
					<Route
						path="/hosts/:hostId"
						element={
							<ProtectedRoute requirePermission="can_view_hosts">
								<HostDetail />
							</ProtectedRoute>
						}
					/>
					<Route
						path="/packages"
						element={
							<ProtectedRoute requirePermission="can_view_packages">
								<Packages />
							</ProtectedRoute>
						}
					/>
					<Route
						path="/reporting"
						element={
							<ProtectedRoute requirePermission="can_view_reports">
								<OverviewRedirect tab="alerts">
									<Reporting />
								</OverviewRedirect>
							</ProtectedRoute>
						}
					/>
					<Route
						path="/repositories"
						element={
							<ProtectedRoute requirePermission="can_view_hosts">
								<Repositories />
							</ProtectedRoute>
						}
					/>
					<Route
						path="/repositories/:repositoryId"
						element={
							<ProtectedRoute requirePermission="can_view_hosts">
								<RepositoryDetail />
							</ProtectedRoute>
						}
					/>
					<Route
						path="/automation"
						element={
							<ProtectedRoute requirePermission="can_view_dashboard">
								<MainOnly>
									<Automation />
								</MainOnly>
							</ProtectedRoute>
						}
					/>
					<Route
						path="/patching"
						element={
							<ProtectedRoute requirePermission="can_view_hosts">
								<OverviewRedirect tab="patching">
									<Patching />
								</OverviewRedirect>
							</ProtectedRoute>
						}
					/>
					<Route
						path="/patching/runs/:id"
						element={
							<ProtectedRoute requirePermission="can_view_hosts">
								<PatchingRunDetail />
							</ProtectedRoute>
						}
					/>
					<Route
						path="/compliance"
						element={
							<ProtectedRoute requirePermission="can_view_reports">
								<OverviewRedirect tab="compliance">
									<SettingsTabRedirect>
										<Compliance />
									</SettingsTabRedirect>
								</OverviewRedirect>
							</ProtectedRoute>
						}
					/>
					<Route
						path="/compliance/hosts/:id"
						element={
							<ProtectedRoute requirePermission="can_view_reports">
								<ComplianceHostDetail />
							</ProtectedRoute>
						}
					/>
					<Route
						path="/compliance/rules/:id"
						element={
							<ProtectedRoute requirePermission="can_view_reports">
								<ComplianceRuleDetail />
							</ProtectedRoute>
						}
					/>
					<Route
						path="/policies"
						element={
							<ProtectedRoute requirePermission="can_view_hosts">
								<Policies />
							</ProtectedRoute>
						}
					/>
					<Route
						path="/policies/:id"
						element={
							<ProtectedRoute requirePermission="can_view_hosts">
								<PolicyEditor />
							</ProtectedRoute>
						}
					/>
					<Route
						path="/vulnerabilities"
						element={
							<ProtectedRoute requirePermission="can_view_hosts">
								<OverviewRedirect tab="vulnerabilities">
									<Vulnerabilities />
								</OverviewRedirect>
							</ProtectedRoute>
						}
					/>
					<Route
						path="/docker"
						element={
							<ProtectedRoute requirePermission="can_view_hosts">
								<Docker />
							</ProtectedRoute>
						}
					/>
					<Route
						path="/docker/containers/:id"
						element={
							<ProtectedRoute requirePermission="can_view_hosts">
								<DockerContainerDetail />
							</ProtectedRoute>
						}
					/>
					<Route
						path="/docker/images/:id"
						element={
							<ProtectedRoute requirePermission="can_view_hosts">
								<DockerImageDetail />
							</ProtectedRoute>
						}
					/>
					<Route
						path="/docker/hosts/:id"
						element={
							<ProtectedRoute requirePermission="can_view_hosts">
								<DockerHostDetail />
							</ProtectedRoute>
						}
					/>
					<Route
						path="/docker/volumes/:id"
						element={
							<ProtectedRoute requirePermission="can_view_hosts">
								<DockerVolumeDetail />
							</ProtectedRoute>
						}
					/>
					<Route
						path="/docker/networks/:id"
						element={
							<ProtectedRoute requirePermission="can_view_hosts">
								<DockerNetworkDetail />
							</ProtectedRoute>
						}
					/>
					<Route
						path="/users"
						element={
							<ProtectedRoute requirePermission="can_view_users">
								<SettingsUsers />
							</ProtectedRoute>
						}
					/>
					<Route
						path="/billing"
						element={<Navigate to="/settings/billing" replace />}
					/>
					<Route
						path="/permissions"
						element={
							<ProtectedRoute requirePermission="can_manage_settings">
								<SettingsUsers />
							</ProtectedRoute>
						}
					/>
					{/* Settings routes share SettingsLayout so sidebar stays mounted */}
					<Route
						path="/settings"
						element={
							<ProtectedRoute>
								<SettingsLayout>
									<Suspense fallback={<PageLoadingFallback />}>
										<Outlet />
									</Suspense>
								</SettingsLayout>
							</ProtectedRoute>
						}
					>
						<Route
							index
							element={
								<Suspense fallback={<PageLoadingFallback />}>
									<SettingsHomeRedirect />
								</Suspense>
							}
						/>
						<Route
							path="users"
							element={
								<ProtectedRoute requirePermission="can_view_users">
									<SettingsUsers />
								</ProtectedRoute>
							}
						/>
						<Route path="clients" element={<Navigate to="/fleet" replace />} />
						<Route path="clients/workspaces/*" element={<MovedWorkspaces />} />
						<Route
							path="roles"
							element={
								<ProtectedRoute requirePermission="can_manage_settings">
									<SettingsUsers />
								</ProtectedRoute>
							}
						/>
						<Route
							path="profile"
							element={
								<ProtectedRoute>
									<Profile />
								</ProtectedRoute>
							}
						/>
						<Route
							path="host-groups"
							element={
								<ProtectedRoute requirePermission="can_manage_hosts">
									<SettingsHostGroups />
								</ProtectedRoute>
							}
						/>
						<Route
							path="agent-config"
							element={
								<ProtectedRoute requirePermission="can_manage_settings">
									<SettingsAgentConfig />
								</ProtectedRoute>
							}
						/>
						<Route
							path="agent-config/management"
							element={
								<ProtectedRoute requirePermission="can_manage_settings">
									<SettingsAgentConfig />
								</ProtectedRoute>
							}
						/>
						<Route
							path="server-config"
							element={
								<ProtectedRoute requirePermission="can_manage_settings">
									<SettingsServerConfig />
								</ProtectedRoute>
							}
						/>
						<Route
							path="server-config/version"
							element={
								<ProtectedRoute requirePermission="can_manage_settings">
									<SettingsServerConfig />
								</ProtectedRoute>
							}
						/>
						<Route
							path="integrations"
							element={
								<ProtectedRoute requirePermission="can_manage_settings">
									<Integrations />
								</ProtectedRoute>
							}
						/>
						<Route
							path="calendar"
							element={
								<ProtectedRoute
									requireAnyPermissions={[
										"can_manage_settings",
										"can_manage_users",
									]}
								>
									<SettingsCalendar />
								</ProtectedRoute>
							}
						/>
						<Route
							path="server-url"
							element={
								<ProtectedRoute requirePermission="can_manage_settings">
									<SettingsServerConfig />
								</ProtectedRoute>
							}
						/>
						<Route
							path="environment"
							element={
								<ProtectedRoute requirePermission="can_manage_settings">
									<EnvironmentSettings />
								</ProtectedRoute>
							}
						/>
						<Route
							path="server-version"
							element={
								<ProtectedRoute requirePermission="can_manage_settings">
									<SettingsServerConfig />
								</ProtectedRoute>
							}
						/>
						<Route
							path="branding"
							element={
								<ProtectedRoute requirePermission="can_manage_settings">
									<SettingsServerConfig />
								</ProtectedRoute>
							}
						/>
						<Route
							path="agent-version"
							element={
								<ProtectedRoute requirePermission="can_manage_settings">
									<SettingsAgentConfig />
								</ProtectedRoute>
							}
						/>
						<Route
							path="metrics"
							element={
								<ProtectedRoute requirePermission="can_manage_settings">
									<MainOnly>
										<SettingsMetrics />
									</MainOnly>
								</ProtectedRoute>
							}
						/>
						<Route
							path="ai-terminal"
							element={
								<ProtectedRoute requirePermission="can_manage_settings">
									<AiSettings />
								</ProtectedRoute>
							}
						/>
						<Route
							path="mcp"
							element={
								<ProtectedRoute requirePermission="can_manage_settings">
									<McpSettings />
								</ProtectedRoute>
							}
						/>
						<Route
							path="licence"
							element={
								<LicenceRoute>
									<SettingsLicence />
								</LicenceRoute>
							}
						/>
						<Route
							path="billing"
							element={
								<ProtectedRoute
									requireAnyPermissions={BILLING_PAGE_PERMISSIONS}
								>
									<MainOnly>
										<SettingsBilling />
									</MainOnly>
								</ProtectedRoute>
							}
						/>
						<Route
							path="support"
							element={
								<ProtectedRoute
									requireAnyPermissions={SUPPORT_PAGE_PERMISSIONS}
								>
									<MainOnly>
										<SettingsSupport />
									</MainOnly>
								</ProtectedRoute>
							}
						/>
						<Route
							path="discord-auth"
							element={
								<ProtectedRoute requirePermission="can_manage_settings">
									<DiscordSettings />
								</ProtectedRoute>
							}
						/>
						<Route
							path="oidc-auth"
							element={
								<ProtectedRoute requirePermission="can_manage_settings">
									<OidcSettings />
								</ProtectedRoute>
							}
						/>
					</Route>
					<Route path="/options" element={<OptionsRedirect />} />
					<Route
						path="/packages/:packageId"
						element={
							<ProtectedRoute requirePermission="can_view_packages">
								<PackageDetail />
							</ProtectedRoute>
						}
					/>
				</Route>
			</Routes>
		</Suspense>
	);
}

const OptionsRedirect = () => {
	const { search } = useLocation();
	return <Navigate to={`/settings/host-groups${search}`} replace />;
};

function App() {
	return (
		<ErrorBoundary>
			<AuthProvider>
				<ThemeProvider>
					<SettingsProvider>
						<ColorThemeProvider>
							<ToastProvider>
								<ConfirmProvider>
									<UpdateNotificationProvider>
										<LogoProvider>
											<AppRoutes />
										</LogoProvider>
									</UpdateNotificationProvider>
								</ConfirmProvider>
							</ToastProvider>
						</ColorThemeProvider>
					</SettingsProvider>
				</ThemeProvider>
			</AuthProvider>
		</ErrorBoundary>
	);
}

export default App;

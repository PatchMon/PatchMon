import { useQuery } from "@tanstack/react-query";
import { lazy, Suspense } from "react";
import { Navigate, Outlet, Route, Routes } from "react-router-dom";
import Layout from "../../../components/Layout";
import PageTransition from "../../../components/PageTransition";
import ProtectedRoute from "../../../components/ProtectedRoute";
import { useAuth } from "../../../contexts/AuthContext";
import Dashboard from "../../../pages/Dashboard";
import Hosts from "../../../pages/Hosts";
import Packages from "../../../pages/Packages";
import Patching from "../../../pages/Patching";
import { pageLoaders } from "../../../utils/routePrefetch";
import { mspMeQuery } from "../mspApi";
import { LoadingBlock } from "../vulnParts";
import ClientHostDetail from "./ClientHostDetail";
import ClientRunDetail from "./ClientRunDetail";
import ClientVulnerabilities from "./ClientVulnerabilities";
import { CLIENT_PROFILE_PATH, clientHomePath } from "./clientNavigation";

const PackageDetail = lazy(pageLoaders.PackageDetail);
const Profile = lazy(pageLoaders.Profile);

const ClientLayout = () => (
	<ProtectedRoute>
		<Layout>
			<PageTransition>
				<Suspense fallback={<LoadingBlock />}>
					<Outlet />
				</Suspense>
			</PageTransition>
		</Layout>
	</ProtectedRoute>
);

const ClientRoutes = () => {
	const context = useAuth();
	const { data, isPending } = useQuery(mspMeQuery(context.user?.id));
	// The auth context can be one render behind this query, and a page that looks closed for one render redirects.
	const auth = {
		...context,
		hasModule: (key) => data?.modules?.[key] === true,
	};
	const hosts = auth.canViewHosts();
	const packages = auth.canViewPackages();

	if (isPending) return <LoadingBlock className="min-h-screen" />;

	return (
		<Routes>
			<Route element={<ClientLayout />}>
				{auth.canViewDashboard() && <Route path="/" element={<Dashboard />} />}
				{hosts && (
					<>
						<Route path="/hosts" element={<Hosts />} />
						<Route path="/hosts/:hostId" element={<ClientHostDetail />} />
						<Route path="/patching" element={<Patching />} />
						<Route path="/patching/runs/:id" element={<ClientRunDetail />} />
					</>
				)}
				{packages && (
					<>
						<Route path="/packages" element={<Packages />} />
						<Route path="/packages/:packageId" element={<PackageDetail />} />
					</>
				)}
				{hosts && auth.hasModule("pmvas") && (
					<Route path="/vulnerabilities" element={<ClientVulnerabilities />} />
				)}
				<Route path={CLIENT_PROFILE_PATH} element={<Profile />} />
				<Route
					path="*"
					element={<Navigate to={clientHomePath(auth)} replace />}
				/>
			</Route>
		</Routes>
	);
};

export default ClientRoutes;

import { useQuery } from "@tanstack/react-query";
import { Plus, Shield, Users } from "lucide-react";
import { useEffect, useState } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import PageHeader, { HeaderTabs } from "../../components/layout/PageHeader";
import RolesTab from "../../components/settings/RolesTab";
import UsersTab from "../../components/settings/UsersTab";
import { useClientsAccess } from "../../ee/msp/useClientsAccess";

const SettingsUsers = () => {
	const location = useLocation();
	const navigate = useNavigate();
	const [activeTab, setActiveTab] = useState(() => {
		// Set initial tab based on current route
		if (location.pathname === "/settings/roles") return "roles";
		return "users";
	});

	// Fetch OIDC config to determine if OIDC is enabled
	const { data: oidcConfig } = useQuery({
		queryKey: ["oidcConfig"],
		queryFn: async () => {
			const response = await fetch("/api/v1/auth/oidc/config");
			if (response.ok) {
				return response.json();
			}
			return { enabled: false };
		},
	});

	const isOIDCEnabled = oidcConfig?.enabled || false;
	// Only sync_roles should hide the admin-side Add User / Add Role entry points.
	// disable_local_auth and auto_create_users govern login/callback behavior only:
	// admins still need to pre-create users (especially when auto_create_users is off)
	// so SSO can link on first login.
	const isOIDCSyncRoles = isOIDCEnabled && (oidcConfig?.syncRoles || false);
	const { canManage: canAddExternal } = useClientsAccess();
	const mayAdd = !isOIDCSyncRoles || (activeTab === "users" && canAddExternal);

	const tabs = [
		{ id: "users", name: "Users", icon: Users, href: "/settings/users" },
		{ id: "roles", name: "Roles", icon: Shield, href: "/settings/roles" },
	];

	// Update active tab when route changes
	useEffect(() => {
		if (location.pathname === "/settings/roles") {
			setActiveTab("roles");
		} else if (location.pathname === "/settings/users") {
			setActiveTab("users");
		}
	}, [location.pathname]);

	const renderTabContent = () => {
		switch (activeTab) {
			case "users":
				return <UsersTab />;
			case "roles":
				return <RolesTab />;
			default:
				return <UsersTab />;
		}
	};

	const handleTabChange = (id) => {
		const tab = tabs.find((t) => t.id === id);
		setActiveTab(id);
		if (tab) navigate(tab.href);
	};

	return (
		<>
			<PageHeader
				tabs={
					<HeaderTabs
						tabs={tabs.map((t) => ({ id: t.id, label: t.name, icon: t.icon }))}
						active={activeTab}
						onChange={handleTabChange}
						label="User management sections"
					/>
				}
				actions={
					!mayAdd ? null : activeTab === "users" ? (
						<button
							type="button"
							onClick={() =>
								window.dispatchEvent(new Event("openAddUserModal"))
							}
							className="btn-primary flex items-center gap-2"
						>
							<Plus className="h-4 w-4" />
							Add User
						</button>
					) : (
						<button
							type="button"
							onClick={() =>
								window.dispatchEvent(new Event("openAddRoleModal"))
							}
							className="btn-primary flex items-center gap-2"
						>
							<Plus className="h-4 w-4" />
							Add Role
						</button>
					)
				}
			/>
			{renderTabContent()}
		</>
	);
};

export default SettingsUsers;

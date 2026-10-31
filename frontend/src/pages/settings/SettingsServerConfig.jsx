import { Code, Image, Server } from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import PageHeader, { HeaderTabs } from "../../components/layout/PageHeader";
import BrandingTab from "../../components/settings/BrandingTab";
import ProtocolUrlTab from "../../components/settings/ProtocolUrlTab";
import VersionUpdateTab from "../../components/settings/VersionUpdateTab";
import { useSettings } from "../../contexts/SettingsContext";

const SettingsServerConfig = () => {
	const location = useLocation();
	const navigate = useNavigate();
	const { settings: publicSettings } = useSettings();
	const isAdminMode = publicSettings?.admin_mode;

	const allTabs = useMemo(() => {
		const tabs = [];
		if (!isAdminMode) {
			tabs.push({
				id: "protocol",
				name: "Server URL",
				icon: Server,
				href: "/settings/server-url",
			});
		}
		tabs.push({
			id: "branding",
			name: "Branding",
			icon: Image,
			href: "/settings/branding",
		});
		if (!isAdminMode) {
			tabs.push({
				id: "version",
				name: "Server Version",
				icon: Code,
				href: "/settings/server-version",
			});
		}
		return tabs;
	}, [isAdminMode]);

	// Determine initial tab from route, falling back to first available tab.
	const resolveTab = useCallback(
		(pathname) => {
			if (!isAdminMode) {
				if (
					pathname === "/settings/server-version" ||
					pathname === "/settings/server-config/version"
				)
					return "version";
				if (
					pathname === "/settings/server-url" ||
					pathname === "/settings/server-config"
				)
					return "protocol";
			}
			if (pathname === "/settings/branding") return "branding";
			return allTabs[0]?.id ?? "branding";
		},
		[isAdminMode, allTabs],
	);

	const [activeTab, setActiveTab] = useState(() =>
		resolveTab(location.pathname),
	);

	// Update active tab when route changes
	useEffect(() => {
		setActiveTab(resolveTab(location.pathname));
	}, [location.pathname, resolveTab]);

	const renderTabContent = () => {
		switch (activeTab) {
			case "protocol":
				return <ProtocolUrlTab />;
			case "branding":
				return <BrandingTab />;
			case "version":
				return <VersionUpdateTab />;
			default:
				return <BrandingTab />;
		}
	};

	const handleTabChange = (id) => {
		const tab = allTabs.find((t) => t.id === id);
		setActiveTab(id);
		if (tab) navigate(tab.href);
	};

	return (
		<>
			<PageHeader
				tabs={
					allTabs.length > 1 ? (
						<HeaderTabs
							tabs={allTabs.map((t) => ({
								id: t.id,
								label: t.name,
								icon: t.icon,
							}))}
							active={activeTab}
							onChange={handleTabChange}
							label="Server sections"
						/>
					) : null
				}
			/>
			{renderTabContent()}
		</>
	);
};

export default SettingsServerConfig;

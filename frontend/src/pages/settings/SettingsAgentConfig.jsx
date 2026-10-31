import { Code, Settings } from "lucide-react";
import { useEffect, useState } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import PageHeader, { HeaderTabs } from "../../components/layout/PageHeader";
import AgentManagementTab from "../../components/settings/AgentManagementTab";
import AgentUpdatesTab from "../../components/settings/AgentUpdatesTab";

const SettingsAgentConfig = () => {
	const location = useLocation();
	const navigate = useNavigate();
	const [activeTab, setActiveTab] = useState(() => {
		// Set initial tab based on current route
		if (location.pathname === "/settings/agent-version") return "management";
		return "updates";
	});

	// Update active tab when route changes
	useEffect(() => {
		if (location.pathname === "/settings/agent-version") {
			setActiveTab("management");
		} else if (location.pathname === "/settings/agent-config") {
			setActiveTab("updates");
		}
	}, [location.pathname]);

	const tabs = [
		{
			id: "updates",
			name: "Agent Updates",
			icon: Settings,
			href: "/settings/agent-config",
		},
		{
			id: "management",
			name: "Agent Version",
			icon: Code,
			href: "/settings/agent-version",
		},
	];

	const renderTabContent = () => {
		switch (activeTab) {
			case "updates":
				return <AgentUpdatesTab />;
			case "management":
				return <AgentManagementTab />;
			default:
				return <AgentUpdatesTab />;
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
						label="Agent sections"
					/>
				}
			/>
			{renderTabContent()}
		</>
	);
};

export default SettingsAgentConfig;

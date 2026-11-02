import { GitBranch, Package, Server } from "lucide-react";
import { useNavigate } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { HeaderTabs } from "./PageHeader";

const INVENTORY_TABS = [
	{
		id: "hosts",
		label: "Hosts",
		icon: Server,
		path: "/hosts",
		permission: "hosts",
	},
	{
		id: "repositories",
		label: "Repos",
		icon: GitBranch,
		path: "/repositories",
		permission: "hosts",
	},
	{
		id: "packages",
		label: "Packages",
		icon: Package,
		path: "/packages",
		permission: "packages",
	},
];

const InventoryTabs = ({ active }) => {
	const navigate = useNavigate();
	const { canViewHosts, canViewPackages } = useAuth();
	const allowed = {
		hosts: canViewHosts(),
		packages: canViewPackages(),
	};
	const visible = INVENTORY_TABS.filter((tab) => allowed[tab.permission]);

	if (visible.length < 2) return null;

	return (
		<HeaderTabs
			label="Inventory sections"
			tabs={visible}
			active={active}
			onChange={(id) => {
				const tab = visible.find((t) => t.id === id);
				if (tab) navigate(tab.path);
			}}
		/>
	);
};

export default InventoryTabs;

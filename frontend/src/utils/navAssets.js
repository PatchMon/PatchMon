import {
	Boxes,
	Container,
	GitBranch,
	HardDrive,
	Layers,
	Network,
	Package,
	Server,
} from "lucide-react";

export const buildAssetNavItems = ({
	canViewHosts,
	canViewPackages,
	canViewReports,
	canManageHosts,
	hasModule,
	getRequiredTier,
}) => {
	const items = [];

	const inventoryChildren = [];
	if (canViewHosts()) {
		inventoryChildren.push({
			name: "Hosts",
			href: "/hosts",
			icon: Server,
			hostsBadge: true,
		});
		inventoryChildren.push({
			name: "Repos",
			href: "/repositories",
			icon: GitBranch,
		});
	}
	if (canViewPackages()) {
		inventoryChildren.push({
			name: "Packages",
			href: "/packages",
			icon: Package,
		});
	}
	if (inventoryChildren.length === 1) {
		items.push(inventoryChildren[0]);
	} else if (inventoryChildren.length > 1) {
		items.push({
			name: "Inventory",
			href: inventoryChildren[0].href,
			icon: Boxes,
			hostsBadge: canViewHosts(),
			addHost: canViewHosts() && canManageHosts(),
			matchPaths: inventoryChildren.map((child) => child.href),
			children: inventoryChildren,
		});
	}

	if (canViewReports()) {
		const dockerLocked = !hasModule("docker");
		items.push({
			name: "Docker",
			href: "/docker",
			icon: Container,
			lockedModule: dockerLocked ? "docker" : null,
			lockedTier: dockerLocked ? getRequiredTier("docker") : null,
			children: [
				{ name: "Stacks", href: "/docker?tab=stacks", icon: Layers },
				{
					name: "Containers",
					href: "/docker?tab=containers",
					icon: Container,
				},
				{ name: "Images", href: "/docker?tab=images", icon: Package },
				{ name: "Volumes", href: "/docker?tab=volumes", icon: HardDrive },
				{ name: "Networks", href: "/docker?tab=networks", icon: Network },
				{ name: "Hosts", href: "/docker?tab=hosts", icon: Server },
			],
		});
	}

	return items;
};

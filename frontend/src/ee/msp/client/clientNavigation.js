import {
	LayoutDashboard,
	Package,
	Server,
	ShieldAlert,
	Wrench,
} from "lucide-react";

export const CLIENT_PROFILE_PATH = "/settings/profile";

const present = (items) => items.filter(Boolean);

export const clientNavigation = ({
	canViewDashboard,
	canViewHosts,
	canViewPackages,
	hasModule,
}) => {
	const assets = present([
		canViewHosts() && {
			name: "Hosts",
			href: "/hosts",
			icon: Server,
			hostsBadge: true,
		},
		canViewPackages() && { name: "Packages", href: "/packages", icon: Package },
	]);
	const operations = present([
		canViewHosts() && { name: "Patching", href: "/patching", icon: Wrench },
		canViewHosts() &&
			hasModule("pmvas") && {
				name: "Vulnerabilities",
				href: "/vulnerabilities",
				icon: ShieldAlert,
			},
	]);
	return present([
		canViewDashboard() && {
			name: "Dashboard",
			href: "/",
			icon: LayoutDashboard,
		},
		assets.length > 0 && { section: "ASSETS", items: assets },
		operations.length > 0 && { section: "OPERATIONS", items: operations },
	]);
};

export const clientHomePath = (auth) =>
	clientNavigation(auth).flatMap((entry) => entry.items ?? [entry])[0]?.href ??
	CLIENT_PROFILE_PATH;

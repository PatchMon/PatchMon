export const isPathActive = (pathname, path) =>
	pathname === path || (path !== "/" && pathname.startsWith(`${path}/`));

export const isNavItemActive = (pathname, item) =>
	item.matchPaths
		? item.matchPaths.some((path) => isPathActive(pathname, path))
		: isPathActive(pathname, item.href);

export const isNavChildActive = (location, parent, child) => {
	const [childPath, childQuery = ""] = child.href.split("?");
	const childTab = new URLSearchParams(childQuery).get("tab");
	if (!childTab) {
		return (
			location.pathname === childPath ||
			location.pathname.startsWith(`${childPath}/`)
		);
	}
	if (location.pathname !== childPath) return false;
	const currentTab = new URLSearchParams(location.search).get("tab");
	if (currentTab) return currentTab === childTab;
	return location.pathname === parent.href && parent.children?.[0] === child;
};

export const findActiveExpandable = (navigation, pathname) => {
	for (const item of navigation) {
		for (const sub of item.items ?? []) {
			if (sub.children && isNavItemActive(pathname, sub)) return sub.name;
		}
	}
	return null;
};

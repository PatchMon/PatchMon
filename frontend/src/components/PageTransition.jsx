import { useLocation } from "react-router-dom";

const INVENTORY_SEGMENTS = new Set(["hosts", "packages", "repositories"]);

export const getSectionKey = (pathname) => {
	const first = pathname.split("/").filter(Boolean)[0];
	if (!first) return "home";
	return INVENTORY_SEGMENTS.has(first) ? "inventory" : first;
};

const PageTransition = ({ children }) => {
	const location = useLocation();
	const sectionKey = getSectionKey(location.pathname);

	return (
		<div key={sectionKey} className="page-transition-enter">
			{children}
		</div>
	);
};

export default PageTransition;

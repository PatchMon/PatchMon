import { useLocation } from "react-router-dom";

const PageTransition = ({ children }) => {
	const location = useLocation();
	const sectionKey = location.pathname.split("/").filter(Boolean)[0] ?? "home";

	return (
		<div key={sectionKey} className="page-transition-enter">
			{children}
		</div>
	);
};

export default PageTransition;

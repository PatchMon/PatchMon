import { Navigate, useSearchParams } from "react-router-dom";

const SettingsTabRedirect = ({ children }) => {
	const [searchParams] = useSearchParams();
	return searchParams.get("tab") === "settings" ? (
		<Navigate to="/policies/policy-default#policy-integrations" replace />
	) : (
		children
	);
};

export default SettingsTabRedirect;

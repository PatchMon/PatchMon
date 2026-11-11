import { useEffect, useState } from "react";
import { useAuth } from "../contexts/AuthContext";
import UpgradeRequired from "../pages/UpgradeRequired";
import { LICENSE_MODULE_REQUIRED_EVENT } from "../utils/license";

const ModuleGate = ({ module: moduleKey, children }) => {
	const { hasModule } = useAuth();
	const [refused, setRefused] = useState(false);

	useEffect(() => {
		setRefused(false);
		const onRequired = (event) => {
			const detail = event.detail;
			if (
				detail?.code === "module_not_available" &&
				detail.module === moduleKey &&
				detail.state !== "read_only"
			) {
				setRefused(true);
			}
		};
		window.addEventListener(LICENSE_MODULE_REQUIRED_EVENT, onRequired);
		return () =>
			window.removeEventListener(LICENSE_MODULE_REQUIRED_EVENT, onRequired);
	}, [moduleKey]);

	if (!refused && hasModule(moduleKey)) {
		return children;
	}

	return <UpgradeRequired module={moduleKey} />;
};

export default ModuleGate;

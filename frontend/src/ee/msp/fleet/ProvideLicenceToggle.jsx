import Toggle from "../../../components/ui/Toggle";
import { canProvide, familyNoticeText } from "./providedText";

const ProvideLicenceToggle = ({ checked, onChange, family }) => {
	if (!family) return null;
	const possible = canProvide(family);
	return (
		<Toggle
			checked={possible && checked}
			onChange={onChange}
			disabled={!possible}
			label="Provide the licence"
			description={
				possible
					? "The licence goes on your account and its hosts go on your bill. For businesses and other organisations only, not home users."
					: familyNoticeText(family)
			}
		/>
	);
};

export default ProvideLicenceToggle;

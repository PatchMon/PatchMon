import Toggle from "../../../components/ui/Toggle";

export const MAY_ACT_LABEL = "May patch and reboot";
export const MAY_ACT_TEXT =
	"Only for hosts of this client, and only what the role allows.";

const MayActField = ({ checked, onChange }) => (
	<Toggle
		checked={checked}
		onChange={onChange}
		label={MAY_ACT_LABEL}
		description={MAY_ACT_TEXT}
	/>
);

export default MayActField;

import Toggle from "../../../components/ui/Toggle";

const ConfirmsItselfToggle = ({ checked, onChange, withLicence }) => (
	<Toggle
		checked={checked}
		onChange={onChange}
		label="Code confirms itself"
		description={`For rollouts. Whoever uses the code first is accepted as this client without a check, including the address behind Open${withLicence ? ", and gets a licence on your bill" : ""}. The code lasts 24 hours instead of 7 days.`}
	/>
);

export default ConfirmsItselfToggle;

import Toggle from "../../../components/ui/Toggle";

const ConfirmsItselfToggle = ({ checked, onChange }) => (
	<Toggle
		checked={checked}
		onChange={onChange}
		label="Code confirms itself"
		description="For rollouts. The first server to use the code joins as this client without you checking it, so anyone who gets hold of the code can join. The code lasts 24 hours instead of 7 days."
	/>
);

export default ConfirmsItselfToggle;

import { stateOf } from "./workspaceText";

const StateBadge = ({ workspace }) => {
	const { label, tone } = stateOf(workspace);
	return <span className={`${tone} whitespace-nowrap`}>{label}</span>;
};

export default StateBadge;

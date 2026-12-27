import { MAY_ACT_LABEL } from "./MayActField";
import MayActSwitch from "./MayActSwitch";
import { INTERNAL, WAITING } from "./userAccess";

const AccessCell = ({ user, access, canManage }) => {
	if (access.kind === INTERNAL) {
		return <span className="badge-secondary">Internal</span>;
	}
	if (access.kind === WAITING) {
		return <span className="badge-warning">Waiting for access</span>;
	}
	const { clientId, clientName, role, mayAct } = access;
	return (
		<div className="flex flex-col items-start gap-1.5">
			<span className="flex flex-wrap items-center gap-2">
				<span className="badge-primary">External</span>
				<span className="[overflow-wrap:anywhere]">{clientName}</span>
			</span>
			{canManage && clientId ? (
				<MayActSwitch
					user={{ ...user, clientRole: role, mayAct }}
					clientId={clientId}
				/>
			) : (
				mayAct && <span className="badge-secondary">{MAY_ACT_LABEL}</span>
			)}
		</div>
	);
};

export default AccessCell;

import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { useWorkspaces } from "../workspaces/useWorkspaces";
import { WORKSPACES_PATH } from "../workspaces/workspaceText";
import AddClientForm from "./AddClientForm";
import ClientModal from "./ClientModal";
import ClientPlaceForm from "./ClientPlaceForm";
import JoinCodeDialog from "./JoinCodeDialog";
import SharedWorkspaceForm from "./SharedWorkspaceForm";

const AddClientDialog = ({
	homeUsable,
	family,
	canAddServer,
	canAddShared,
	onClose,
}) => {
	const [step, setStep] = useState(canAddServer ? "place" : "shared");
	const [place, setPlace] = useState(null);
	const [issued, setIssued] = useState(null);
	const navigate = useNavigate();
	const { canManage, server } = useWorkspaces();

	if (step === "code") {
		return <JoinCodeDialog issued={issued} onClose={onClose} />;
	}
	if (step === "own_server") {
		return (
			<AddClientForm
				family={family}
				onClose={onClose}
				onBack={() => setStep("place")}
				onIssued={(answer) => {
					setIssued(answer);
					setStep("code");
				}}
			/>
		);
	}
	if (step === "shared" && canAddShared) {
		return (
			<ClientModal
				onClose={onClose}
				onOtherServer={
					canAddServer ? () => setStep("shared_elsewhere") : undefined
				}
			/>
		);
	}
	if (step === "shared" || step === "shared_elsewhere") {
		return (
			<SharedWorkspaceForm
				homeUsable={homeUsable}
				onAddInstall={() => setStep("own_server")}
				onBack={() => setStep(step === "shared_elsewhere" ? "shared" : "place")}
				onClose={onClose}
			/>
		);
	}
	return (
		<ClientPlaceForm
			place={place}
			homeUsable={homeUsable}
			onChoose={setPlace}
			workspaces={canManage && server.state !== "off"}
			onContinue={() =>
				place === "own_workspace"
					? navigate(`${WORKSPACES_PATH}/new`)
					: setStep(place)
			}
			onClose={onClose}
		/>
	);
};

export default AddClientDialog;

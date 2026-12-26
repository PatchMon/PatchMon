import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { useWorkspaces } from "../workspaces/useWorkspaces";
import { WORKSPACES_PATH } from "../workspaces/workspaceText";
import AddClientForm from "./AddClientForm";
import ClientPlaceForm from "./ClientPlaceForm";
import JoinCodeDialog from "./JoinCodeDialog";
import SharedWorkspaceForm from "./SharedWorkspaceForm";

const AddClientDialog = ({ homeUsable, family, onClose }) => {
	const [step, setStep] = useState("place");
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
	if (step === "shared") {
		return (
			<SharedWorkspaceForm
				homeUsable={homeUsable}
				onAddInstall={() => setStep("own_server")}
				onBack={() => setStep("place")}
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

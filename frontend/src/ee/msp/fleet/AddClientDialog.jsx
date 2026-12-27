import { useState } from "react";
import { Navigate } from "react-router-dom";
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
	own,
	onClose,
}) => {
	const places = {
		...((canAddShared || canAddServer) && { shared: null }),
		...(own.offered && {
			own_workspace: own.canAdd ? null : own.server.message,
		}),
		...(canAddServer && {
			own_server: homeUsable
				? null
				: "Not possible until this server's URL is put right.",
		}),
	};
	const keys = Object.keys(places);
	const [step, setStep] = useState(keys.length === 1 ? keys[0] : "place");
	const [place, setPlace] = useState(null);
	const [issued, setIssued] = useState(null);

	if (step === "own_workspace") {
		return <Navigate to={`${WORKSPACES_PATH}/new`} />;
	}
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
			places={places}
			onChoose={setPlace}
			onContinue={() => setStep(place)}
			onClose={onClose}
		/>
	);
};

export default AddClientDialog;

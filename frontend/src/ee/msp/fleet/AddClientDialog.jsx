import { useState } from "react";
import AddClientForm from "./AddClientForm";
import JoinCodeDialog from "./JoinCodeDialog";

const AddClientDialog = ({ onClose }) => {
	const [step, setStep] = useState("details");
	const [issued, setIssued] = useState(null);

	if (step === "code") {
		return <JoinCodeDialog issued={issued} onClose={onClose} />;
	}
	return (
		<AddClientForm
			onClose={onClose}
			onIssued={(answer) => {
				setIssued(answer);
				setStep("code");
			}}
		/>
	);
};

export default AddClientDialog;

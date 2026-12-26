import { RefreshCw } from "lucide-react";

const FormButtons = ({ onClose, saving, label, disabled = false }) => (
	<>
		<button type="button" onClick={onClose} className="btn-outline">
			Cancel
		</button>
		<button
			type="submit"
			disabled={saving || disabled}
			className="btn-primary gap-2 disabled:cursor-not-allowed disabled:opacity-50"
		>
			{saving && <RefreshCw className="h-4 w-4 animate-spin" />}
			{saving ? "Saving..." : label}
		</button>
	</>
);

export default FormButtons;

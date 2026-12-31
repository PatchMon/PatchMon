import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Plus, X } from "lucide-react";
import { useId, useRef, useState } from "react";
import { useToast } from "../../contexts/ToastContext";
import { apiErrorMessage, mcpAPI, mcpKeys } from "../../utils/mcpApi";
import {
	MCP_APPS,
	parseRedirectUris,
	presetForm,
	validateClient,
} from "../../utils/mcpClientSetup";
import { FORM_INPUT_CLASS } from "../FormInput";
import ModalPortal from "../ui/ModalPortal";
import { useDialogFocus } from "../ui/useDialogFocus";

const LABEL =
	"block text-sm font-medium text-secondary-700 dark:text-white mb-1";
const HELP = "mt-1 text-xs text-secondary-500 dark:text-secondary-400";

const SELECT =
	"w-full min-h-[44px] md:min-h-0 px-3 py-2 border border-secondary-300 dark:border-secondary-600 rounded-md bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white text-sm focus:ring-2 focus:ring-primary-500 focus:border-primary-500";

const RegisterClientModal = ({ onClose, onRegistered }) => {
	const titleId = useId();
	const appField = useId();
	const idField = useId();
	const nameField = useId();
	const urisField = useId();
	const errorId = useId();
	const panelRef = useRef(null);
	const queryClient = useQueryClient();
	const toast = useToast();
	const [form, setForm] = useState(() => presetForm(MCP_APPS[0].id));
	const [appId, setAppId] = useState(MCP_APPS[0].id);
	const [error, setError] = useState("");

	useDialogFocus(panelRef, { isOpen: true, onClose });

	const create = useMutation({
		mutationFn: (body) => mcpAPI.createClient(body).then((res) => res.data),
		onSuccess: (client) => {
			toast.success(`Registered ${client?.name || form.name.trim()}`);
			queryClient.invalidateQueries({ queryKey: mcpKeys.clients });
			onRegistered(client, appId);
		},
		onError: (err) => {
			setError(
				err?.response?.status === 409
					? "A client with this ID already exists."
					: apiErrorMessage(err, "Failed to register the client."),
			);
		},
	});

	const set = (field) => (e) =>
		setForm((f) => ({ ...f, [field]: e.target.value }));

	const chooseApp = (e) => {
		setAppId(e.target.value);
		setForm(presetForm(e.target.value));
		setError("");
	};

	const handleSubmit = (e) => {
		e.preventDefault();
		const redirectUris = parseRedirectUris(form.uris);
		const problem = validateClient({
			id: form.id,
			name: form.name,
			redirectUris,
		});
		if (problem) {
			setError(problem);
			return;
		}
		setError("");
		create.mutate({
			id: form.id.trim(),
			name: form.name.trim(),
			redirect_uris: redirectUris,
		});
	};

	return (
		<ModalPortal>
			<div className="fixed inset-0 bg-black/50 flex items-center justify-center p-4 z-[120]">
				<button
					type="button"
					onClick={onClose}
					className="fixed inset-0 cursor-default"
					aria-label="Close"
				/>
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-lg w-full relative z-10 max-h-[85vh] flex flex-col"
				>
					<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex-shrink-0 flex items-center justify-between">
						<h3
							id={titleId}
							className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2"
						>
							<Plus className="h-5 w-5 text-primary-600" />
							Register client
						</h3>
						<button
							type="button"
							onClick={onClose}
							className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 dark:hover:text-secondary-200 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center"
							aria-label="Close"
						>
							<X className="h-5 w-5" />
						</button>
					</div>
					<form
						onSubmit={handleSubmit}
						noValidate
						className="flex flex-col min-h-0"
					>
						<div className="px-6 py-4 flex flex-col gap-4 overflow-y-auto">
							<p className="text-sm text-secondary-500 dark:text-secondary-400">
								Applications that publish a metadata document at an address this
								server trusts are added the first time they connect, if the
								server can reach that address. Register an application here if
								it cannot, or if the application needs a fixed client ID.
							</p>
							<div>
								<label htmlFor={appField} className={LABEL}>
									Application
								</label>
								<select
									id={appField}
									value={appId}
									onChange={chooseApp}
									className={SELECT}
								>
									{MCP_APPS.map((app) => (
										<option key={app.id} value={app.id}>
											{app.label}
										</option>
									))}
								</select>
								<p className={HELP}>
									Fills in the fields below. You can change them.
								</p>
							</div>
							<div>
								<label htmlFor={idField} className={LABEL}>
									Client ID <span className="text-danger-500 ml-0.5">*</span>
								</label>
								<input
									id={idField}
									value={form.id}
									onChange={set("id")}
									autoComplete="off"
									className={`${FORM_INPUT_CLASS} font-mono`}
									aria-describedby={error ? errorId : undefined}
								/>
							</div>
							<div>
								<label htmlFor={nameField} className={LABEL}>
									Name <span className="text-danger-500 ml-0.5">*</span>
								</label>
								<input
									id={nameField}
									value={form.name}
									onChange={set("name")}
									autoComplete="off"
									className={FORM_INPUT_CLASS}
								/>
								<p className={HELP}>Shown to users when they approve access.</p>
							</div>
							<div>
								<label htmlFor={urisField} className={LABEL}>
									Redirect URIs{" "}
									<span className="text-danger-500 ml-0.5">*</span>
								</label>
								<textarea
									id={urisField}
									value={form.uris}
									onChange={set("uris")}
									rows={3}
									className={`${FORM_INPUT_CLASS} font-mono text-sm`}
								/>
								<p className={HELP}>
									One per line. Use https://, or http:// on localhost, 127.0.0.1
									or [::1].
								</p>
							</div>
							{error && (
								<p
									id={errorId}
									role="alert"
									className="text-sm text-danger-600 dark:text-danger-400"
								>
									{error}
								</p>
							)}
						</div>
						<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex-shrink-0 flex flex-col-reverse sm:flex-row sm:justify-end gap-3">
							<button
								type="button"
								onClick={onClose}
								className="btn-outline min-h-[44px] md:min-h-0"
							>
								Cancel
							</button>
							<button
								type="submit"
								disabled={create.isPending}
								className="btn-primary min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
							>
								{create.isPending ? "Registering..." : "Register client"}
							</button>
						</div>
					</form>
				</div>
			</div>
		</ModalPortal>
	);
};

export default RegisterClientModal;

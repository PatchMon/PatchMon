import { Trash2 } from "lucide-react";
import { useId, useRef, useState } from "react";
import {
	Field,
	fieldProps,
	ModalShell,
} from "../../../components/settings/UsersTab";
import FormError from "../manage/FormError";
import { mspErrorText } from "../manage/useMspSave";
import { useWorkspaceAction } from "./useWorkspaceAction";
import { workspacesAPI } from "./workspacesApi";

const DeleteWorkspaceModal = ({ workspace, onClose }) => {
	const id = useId();
	const inputRef = useRef(null);
	const [typed, setTyped] = useState("");
	const neverOpen = workspace.active_at === null;
	const matches = typed.trim() === workspace.name.trim();
	const remove = useWorkspaceAction({
		run: () => workspacesAPI.remove(workspace.id, typed),
		done: `${workspace.name} deleted`,
		onDone: onClose,
	});

	const submit = (event) => {
		event.preventDefault();
		if (matches && !remove.isPending) remove.mutate();
	};

	return (
		<ModalShell
			title={`Delete ${workspace.name}`}
			icon={Trash2}
			initialFocusRef={inputRef}
			onClose={onClose}
			onSubmit={submit}
			footer={
				<>
					<button type="button" onClick={onClose} className="btn-outline">
						Cancel
					</button>
					<button
						type="submit"
						disabled={!matches || remove.isPending}
						className="btn-danger disabled:cursor-not-allowed disabled:opacity-50"
					>
						{remove.isPending ? "Deleting..." : "Delete workspace"}
					</button>
				</>
			}
		>
			<p className="text-sm text-secondary-700 dark:text-secondary-200">
				{neverOpen
					? "This removes what the creation has made so far and frees the address."
					: "This deletes the database of this workspace, with all its hosts, users, settings and history. It cannot be undone. The address stays reserved, because its agents may still call it."}
			</p>
			<Field id={id} label={`Type ${workspace.name} to confirm`} required>
				<input
					ref={inputRef}
					{...fieldProps(id)}
					type="text"
					autoComplete="off"
					value={typed}
					onChange={(event) => setTyped(event.target.value)}
				/>
			</Field>
			<FormError>
				{remove.error &&
					mspErrorText(remove.error, "Could not delete the workspace")}
			</FormError>
		</ModalShell>
	);
};

export default DeleteWorkspaceModal;

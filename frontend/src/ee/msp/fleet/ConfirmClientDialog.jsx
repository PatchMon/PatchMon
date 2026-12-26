import { useQueryClient } from "@tanstack/react-query";
import { ShieldCheck } from "lucide-react";
import { useState } from "react";
import { useToast } from "../../../contexts/ToastContext";
import FleetDialog, { CancelButton, SubmitButton } from "./FleetDialog";
import FleetNotice from "./FleetNotice";
import { fleetAPI, fleetClientsQuery } from "./fleetApi";
import { canConfirm, clientErrorText, errorCode } from "./fleetText";
import { useFleetSave } from "./useFleetSave";

const GONE = ["nothing_to_confirm", "client_not_found"];

const Seen = ({ label, children }) => (
	<div>
		<dt className="text-sm text-secondary-500 dark:text-secondary-400">
			{label}
		</dt>
		<dd className="text-base font-medium text-secondary-900 [overflow-wrap:anywhere] dark:text-white">
			{children}
		</dd>
	</div>
);

const ConfirmClientDialog = ({ client: opened, onClose }) => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const [client, setClient] = useState(opened);
	const [notice, setNotice] = useState(null);
	const { member } = client;
	const moved = client.status === "address_changed";

	const showNewValues = async () => {
		let list;
		try {
			list = await queryClient.fetchQuery({
				...fleetClientsQuery,
				staleTime: 0,
			});
		} catch {
			setNotice(
				"This client changed while you were looking, and the new values could not be loaded. Close this and try again.",
			);
			return;
		}
		const fresh = list.clients.find((entry) => entry.id === client.id);
		if (!canConfirm(fresh)) {
			toast.warning(`${client.name} changed and is not waiting for you now.`);
			onClose();
			return;
		}
		setClient(fresh);
		setNotice(
			"This client changed while you were looking. These are the new values. Check them before you confirm.",
		);
	};

	const save = useFleetSave(
		async (seen) => {
			try {
				await fleetAPI.confirm(client.id, seen);
				return true;
			} catch (error) {
				if (errorCode(error) !== "member_changed") throw error;
				await showNewValues();
				return false;
			}
		},
		{
			onSuccess: (confirmed) => {
				if (!confirmed) return;
				toast.success(`${client.name} confirmed`);
				onClose();
			},
			onError: (error) => {
				const text = clientErrorText(error, "Could not confirm the client.");
				if (!GONE.includes(errorCode(error))) {
					setNotice(text);
					return;
				}
				toast.warning(text);
				onClose();
			},
		},
	);

	const close = () => {
		if (!save.isPending) onClose();
	};
	const submit = () => {
		if (save.isPending) return;
		save.mutate({
			membership_id: member.membership_id,
			address: member.new_address ?? null,
		});
	};

	return (
		<FleetDialog
			title={
				moved ? `New address for ${client.name}` : `Confirm ${client.name}`
			}
			icon={ShieldCheck}
			onClose={close}
			onSubmit={submit}
			footer={
				<>
					<CancelButton onClick={close} />
					<SubmitButton pending={save.isPending}>
						{moved ? "Confirm new address" : "Confirm client"}
					</SubmitButton>
				</>
			}
		>
			{notice && (
				<FleetNotice role="alert" tone="danger">
					{notice}
				</FleetNotice>
			)}
			<p className="text-sm text-secondary-700 dark:text-secondary-200">
				Is this the client's PatchMon? Check the address and the IP with them if
				you are not sure.
			</p>
			<dl className="flex flex-col gap-3" data-testid="confirm-values">
				{moved && <Seen label="Address now">{member.address ?? "None"}</Seen>}
				<Seen label={moved ? "New address" : "Address"}>
					{member.new_address ?? "None given, so there is no Open button"}
				</Seen>
				<Seen label="IP address of its last report">{member.ip}</Seen>
				<Seen label="Hosts">{member.summary?.hosts?.total ?? "-"}</Seen>
			</dl>
			{!moved && client.provide_licence && (
				<p className="text-sm text-secondary-700 dark:text-secondary-200">
					Confirming also asks for its licence. That goes on your account, and
					its hosts go on your bill.
				</p>
			)}
			{member.same_server && (
				<FleetNotice>
					The same server is already in your fleet as another client.
				</FleetNotice>
			)}
		</FleetDialog>
	);
};

export default ConfirmClientDialog;

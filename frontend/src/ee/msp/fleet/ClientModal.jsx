import { useQuery } from "@tanstack/react-query";
import { Building2, CheckSquare, Square } from "lucide-react";
import { useId, useRef, useState } from "react";
import {
	Field,
	fieldProps,
	ModalShell,
} from "../../../components/settings/UsersTab";
import Toggle from "../../../components/ui/Toggle";
import { useAuth } from "../../../contexts/AuthContext";
import { hostGroupsQuery } from "../../../queries/pageQueries";
import FormButtons from "../manage/FormButtons";
import FormError from "../manage/FormError";
import { mspErrorText, useMspSave } from "../manage/useMspSave";
import { mspAPI, mspClientsQuery } from "../mspApi";
import FirstClientWarning from "./FirstClientWarning";
import { OUTSIDE_WINDOW_LABEL } from "./sharedClients";

const SEARCH_FROM = 9;

const ClientModal = ({ client, onClose, onOtherServer }) => {
	const nameId = useId();
	const { canViewUsers, canManagePolicies } = useAuth();
	const mayLiftWindow = canManagePolicies();
	const nameRef = useRef(null);
	const [name, setName] = useState(client?.name ?? "");
	const [groupIds, setGroupIds] = useState(
		() => client?.host_groups?.map((group) => group.id) ?? [],
	);
	const [outsideWindow, setOutsideWindow] = useState(
		client?.act_outside_window === true,
	);
	const [search, setSearch] = useState("");
	const [submitted, setSubmitted] = useState(false);
	const groupsQ = useQuery(hostGroupsQuery);
	const { data } = useQuery(mspClientsQuery);
	const save = useMspSave({
		save: (body) =>
			client ? mspAPI.updateClient(client.id, body) : mspAPI.createClient(body),
		done: client ? "Client saved" : "Client created",
		onSaved: onClose,
	});

	const groups = groupsQ.data ?? [];
	const ownerOf = (groupId) =>
		data?.clients?.find(
			(other) =>
				other.id !== client?.id &&
				other.host_groups?.some((group) => group.id === groupId),
		)?.name;
	const term = search.trim().toLowerCase();
	const visible = groups.filter((group) =>
		group.name.toLowerCase().includes(term),
	);
	const nameError = submitted && !name.trim() ? "Enter a name" : "";

	const toggle = (groupId) =>
		setGroupIds((current) =>
			current.includes(groupId)
				? current.filter((id) => id !== groupId)
				: [...current, groupId],
		);

	const submit = (event) => {
		event.preventDefault();
		setSubmitted(true);
		if (!name.trim() || save.isPending) return;
		save.mutate({
			name: name.trim(),
			host_group_ids: groupIds,
			act_outside_window: outsideWindow,
		});
	};

	return (
		<ModalShell
			title={client ? `Edit ${client.name}` : "Add client"}
			icon={Building2}
			initialFocusRef={nameRef}
			onClose={onClose}
			onSubmit={submit}
			footer={
				<FormButtons
					onClose={onClose}
					saving={save.isPending}
					label={client ? "Save client" : "Create client"}
				/>
			}
		>
			<Field id={nameId} label="Name" required error={nameError}>
				<input
					ref={nameRef}
					{...fieldProps(nameId, nameError)}
					type="text"
					autoComplete="off"
					value={name}
					onChange={(e) => setName(e.target.value)}
				/>
			</Field>

			{!client && (
				<p className="text-sm text-secondary-600 dark:text-secondary-300">
					The client gets a place in the shared workspace on this server.
					{onOtherServer && (
						<button
							type="button"
							onClick={onOtherServer}
							className="ml-1 min-h-[44px] font-medium text-primary-600 underline dark:text-primary-400 md:min-h-0"
						>
							Add it on another server instead
						</button>
					)}
				</p>
			)}

			<fieldset>
				<legend className="label mb-1">Host groups</legend>
				<p className="mb-2 text-xs text-secondary-500 dark:text-secondary-400">
					Users of this client see the hosts in these groups and nothing else. A
					group belongs to one client.
				</p>
				{groups.length >= SEARCH_FROM && (
					<input
						type="search"
						value={search}
						onChange={(e) => setSearch(e.target.value)}
						placeholder="Search host groups"
						aria-label="Search host groups"
						className="input mb-2"
					/>
				)}
				{groupsQ.error && !groupsQ.data ? (
					<FormError>
						{mspErrorText(groupsQ.error, "Could not load the host groups")}
					</FormError>
				) : groups.length === 0 ? (
					<p className="text-sm text-secondary-500 dark:text-secondary-400">
						{groupsQ.isPending
							? "Loading host groups..."
							: "There are no host groups yet. Create one in Settings > Host Groups."}
					</p>
				) : (
					<ul className="max-h-56 divide-y divide-secondary-200 overflow-y-auto rounded-md border border-secondary-200 dark:divide-secondary-600 dark:border-secondary-600">
						{visible.map((group) => {
							const owner = ownerOf(group.id);
							return (
								<li key={group.id}>
									<button
										type="button"
										aria-pressed={groupIds.includes(group.id)}
										disabled={Boolean(owner)}
										onClick={() => toggle(group.id)}
										className="flex min-h-[44px] w-full items-center gap-3 px-3 py-2 text-left text-sm text-secondary-900 hover:bg-secondary-50 disabled:cursor-not-allowed disabled:text-secondary-400 dark:text-white dark:hover:bg-secondary-700 dark:disabled:text-secondary-500 md:min-h-0"
									>
										{groupIds.includes(group.id) ? (
											<CheckSquare className="h-4 w-4 flex-shrink-0 text-primary-600" />
										) : (
											<Square className="h-4 w-4 flex-shrink-0 text-secondary-400" />
										)}
										<span className="min-w-0 flex-1 truncate">
											{group.name}
										</span>
										{owner && (
											<span className="text-xs">Belongs to {owner}</span>
										)}
									</button>
								</li>
							);
						})}
						{visible.length === 0 && (
							<li className="px-3 py-2 text-sm text-secondary-500 dark:text-secondary-400">
								No host groups match your search
							</li>
						)}
					</ul>
				)}
			</fieldset>

			<Toggle
				checked={outsideWindow}
				onChange={setOutsideWindow}
				disabled={!mayLiftWindow}
				label={OUTSIDE_WINDOW_LABEL}
				description={`Off: while the window of a host's policy is closed, this client's users can only check what a patch would change.${mayLiftWindow ? "" : " Your role needs Manage Policies to change this."}`}
			/>

			{!client && data?.clients?.length === 0 && (
				<FirstClientWarning canOpenUsers={canViewUsers()} />
			)}

			<FormError>
				{save.error && mspErrorText(save.error, "Could not save the client")}
			</FormError>
		</ModalShell>
	);
};

export default ClientModal;

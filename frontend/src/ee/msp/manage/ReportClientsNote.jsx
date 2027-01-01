import { useQuery } from "@tanstack/react-query";
import { failedToLoad } from "../../../utils/loadErrors";
import { mspClientsQuery } from "../mspApi";
import { useClientsAccess } from "../useClientsAccess";

const sameGroups = (a = [], b = []) =>
	[...new Set(a)].sort().join() === [...new Set(b)].sort().join();

const useNote = (chosenIds, hostGroups, groupsLoaded, saved) => {
	const groupIds = chosenIds.filter((id) =>
		hostGroups.some((group) => group.id === id),
	);
	const { canView, hadClients } = useClientsAccess();
	const query = useQuery({ ...mspClientsQuery, enabled: canView });
	const clients = query.data?.clients ?? [];
	const clientOf = (groupId) =>
		clients.find((client) =>
			client.host_groups?.some((group) => group.id === groupId),
		)?.id;
	if (
		saved?.client_id &&
		groupsLoaded &&
		query.isSuccess &&
		sameGroups(chosenIds, saved.host_group_ids) &&
		(groupIds.length === 0 ||
			groupIds.some((groupId) => clientOf(groupId) !== saved.client_id))
	)
		return "The host groups of this report no longer belong to the client it was saved for, so it is not sent. Choose other host groups, or create a new report.";
	if (canView && query.isSuccess && clients.length === 0) return null;
	if (!canView && !hadClients) return null;
	if (canView && query.isPending && !failedToLoad(query)) return null;
	if (chosenIds.length > 0 && groupIds.length === 0) return null;
	if (chosenIds.length === 0)
		return "No host group is chosen, so this report contains the hosts of every client. Send it to your own staff only.";
	if (clients.length === 0)
		return "PatchMon could not check which clients these host groups belong to. Check that they all belong to one client before you send this report to a client.";
	const chosen = new Set(groupIds.map(clientOf));
	const internal = chosen.delete(undefined);
	if (
		saved?.client_id &&
		chosen.size === 1 &&
		!internal &&
		!chosen.has(saved.client_id)
	)
		return "This report was saved for another client. Check its destinations before you save it.";
	if (chosen.size > 1)
		return "This report contains hosts of more than one client. Send it to your own staff only.";
	if (chosen.size === 1 && internal)
		return "Some of these host groups do not belong to the client, so this report can contain hosts the client may not see. Send it to your own staff only.";
	return null;
};

const ReportClientsNote = ({ groupIds, hostGroups, groupsLoaded, saved }) => {
	const note = useNote(groupIds, hostGroups, groupsLoaded, saved);
	return note ? (
		<p
			role="status"
			className="rounded-md border border-warning-200 bg-warning-50 p-3 text-sm font-medium text-warning-800 dark:border-warning-800 dark:bg-warning-900/20 dark:text-warning-200"
		>
			{note}
		</p>
	) : null;
};

export default ReportClientsNote;
